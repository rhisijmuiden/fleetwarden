package server

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/osdeploy"
	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// Profile migration for OS deployment (docs/dev/osd-migration-contract.md).
// The source agent streams the profile to the server in chunks; each chunk
// is kept as its own file in DataDir/osdeploy/migrations/<id>/ (outside the
// backups), encrypted with AES-256-GCM under a random key per migration that
// is stored sealed with the server key. The target agent reads it back.

const (
	osdMigWaitMsg     = "waiting for the profile backup"
	osdMigReadyMsg    = "the profile backup is ready; approve to install"
	osdMigCanceledMsg = "the profile migration was canceled; approve to install without it"

	osdMigKeepCaptured = 30 * 24 * time.Hour // data of a capture nobody restored
	osdMigKeepRestored = 7 * 24 * time.Hour  // data after a restore
	osdMigStall        = 2 * time.Hour       // capturing without progress
	osdMigAskTimeout   = 30 * time.Second
)

// osdMigState is the runtime state of profile migrations.
type osdMigState struct {
	mu    sync.Mutex
	locks map[int64]*sync.Mutex // one writer per migration's data
	asks  map[string]pendingProfiles
}

type pendingProfiles struct {
	deviceID string
	ch       chan agentproto.MigrationProfileList
}

func (s *Server) osdMigLock(id int64) *sync.Mutex {
	s.osd.mig.mu.Lock()
	defer s.osd.mig.mu.Unlock()
	if s.osd.mig.locks == nil {
		s.osd.mig.locks = map[int64]*sync.Mutex{}
	}
	l, ok := s.osd.mig.locks[id]
	if !ok {
		l = &sync.Mutex{}
		s.osd.mig.locks[id] = l
	}
	return l
}

func (s *Server) osdMigrationRoutes(mux *http.ServeMux, view, deploy func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/v1/osdeploy/devices/{id}/profiles", view(s.handleOSDDeviceProfiles))
	mux.Handle("GET /api/v1/osdeploy/migrations", view(s.handleListOSDMigrations))
	mux.Handle("GET /api/v1/osdeploy/migrations/{id}", view(s.handleGetOSDMigration))
	mux.Handle("POST /api/v1/osdeploy/migrations", deploy(s.handleCreateOSDMigration))
	mux.Handle("POST /api/v1/osdeploy/migrations/{id}/capture", deploy(s.handleCaptureOSDMigration))
	mux.Handle("POST /api/v1/osdeploy/migrations/{id}/restore", deploy(s.handleRestoreOSDMigration))
	mux.Handle("POST /api/v1/osdeploy/migrations/{id}/cancel", deploy(s.handleCancelOSDMigration))
	mux.Handle("DELETE /api/v1/osdeploy/migrations/{id}", deploy(s.handleDeleteOSDMigration))
	mux.Handle("GET /api/v1/osdeploy/migrations/{id}/password", s.authed(auth.PermSecurityKeys, 0, s.handleOSDMigrationPassword))
	mux.HandleFunc("POST "+agentproto.PathMigration+"{id}/data", s.handleAgentMigrationPost)
	mux.HandleFunc("GET "+agentproto.PathMigration+"{id}/data", s.handleAgentMigrationGet)
}

// ---- encrypted chunk store ----

func (s *Server) osdMigDir(id int64) string { return s.osdDir("migrations", strconv.FormatInt(id, 10)) }

func osdChunkName(off int64) string { return fmt.Sprintf("%016x.chunk", off) }

// osdMigAEAD opens the migration's data key.
func (s *Server) osdMigAEAD(m store.OSDMigration) (cipher.AEAD, error) {
	plain, err := s.box.Open(m.DataKeyEnc)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(plain)
	if err != nil || len(key) != 32 {
		return nil, errors.New("migration data key is invalid")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// osdChunkAAD binds a chunk to its migration and place in the stream.
func osdChunkAAD(id, off int64) []byte { return []byte(fmt.Sprintf("fw-migration:%d:%d", id, off)) }

func (s *Server) writeOSDChunk(m store.OSDMigration, off int64, data []byte) error {
	aead, err := s.osdMigAEAD(m)
	if err != nil {
		return err
	}
	dir := s.osdMigDir(m.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	out := aead.Seal(nonce, nonce, data, osdChunkAAD(m.ID, off))
	tmp := filepath.Join(dir, osdChunkName(off)+".tmp")
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, osdChunkName(off)))
}

type osdChunk struct {
	off  int64
	size int64 // plain bytes
}

// osdChunks lists the chunk files of a migration by offset.
func (s *Server) osdChunks(id int64) ([]osdChunk, error) {
	ents, err := os.ReadDir(s.osdMigDir(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := []osdChunk{}
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".chunk")
		if !ok || len(name) != 16 {
			continue
		}
		off, err := strconv.ParseInt(name, 16, 64)
		if err != nil {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, osdChunk{off: off, size: fi.Size() - 12 - 16}) // GCM nonce and tag
	}
	sort.Slice(out, func(i, j int) bool { return out[i].off < out[j].off })
	return out, nil
}

func (s *Server) readOSDChunk(m store.OSDMigration, aead cipher.AEAD, off int64) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(s.osdMigDir(m.ID), osdChunkName(off)))
	if err != nil {
		return nil, err
	}
	n := aead.NonceSize()
	if len(raw) < n {
		return nil, errors.New("chunk too short")
	}
	return aead.Open(nil, raw[:n], raw[n:], osdChunkAAD(m.ID, off))
}

// readOSDPlain returns n plain bytes of the stream from off. The chunks the
// agent posted need not line up with the chunks it reads.
func (s *Server) readOSDPlain(m store.OSDMigration, off, n int64) ([]byte, error) {
	aead, err := s.osdMigAEAD(m)
	if err != nil {
		return nil, err
	}
	chunks, err := s.osdChunks(m.ID)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, n)
	end := off + n
	for _, c := range chunks {
		if c.off+c.size <= off || c.off >= end {
			continue
		}
		plain, err := s.readOSDChunk(m, aead, c.off)
		if err != nil {
			return nil, err
		}
		if max(off, c.off) != off+int64(len(out)) {
			return nil, errors.New("gap in the stream")
		}
		from, to := max(off, c.off)-c.off, min(end, c.off+int64(len(plain)))-c.off
		out = append(out, plain[from:to]...)
	}
	if int64(len(out)) != n {
		return nil, errors.New("the stream is incomplete")
	}
	return out, nil
}

// osdHashState is the running SHA-256 of the plain stream up to Offset,
// kept on disk so a server restart does not lose it.
type osdHashState struct {
	Offset int64  `json:"offset"`
	State  []byte `json:"state"`
}

func (s *Server) osdHashPath(id int64) string { return filepath.Join(s.osdMigDir(id), "hash.json") }

// osdStreamHash returns the hash of the first upto bytes, from the saved
// state when it covers exactly that, otherwise by reading the chunks.
func (s *Server) osdStreamHash(m store.OSDMigration, upto int64) (hash.Hash, error) {
	h := sha256.New()
	if raw, err := os.ReadFile(s.osdHashPath(m.ID)); err == nil {
		var st osdHashState
		if json.Unmarshal(raw, &st) == nil && st.Offset == upto {
			if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(st.State); err == nil {
				return h, nil
			}
		}
	}
	h = sha256.New()
	const step = agentproto.TransferChunk
	for off := int64(0); off < upto; off += step {
		data, err := s.readOSDPlain(m, off, min(step, upto-off))
		if err != nil {
			return nil, err
		}
		h.Write(data)
	}
	return h, nil
}

func (s *Server) saveOSDHash(id, off int64, h hash.Hash) error {
	st, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(osdHashState{Offset: off, State: st})
	tmp := s.osdHashPath(id) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.osdHashPath(id))
}

func (s *Server) purgeOSDMigrationData(id int64) {
	if err := os.RemoveAll(s.osdMigDir(id)); err != nil {
		s.log.Warn("profile migration: remove data", "migration", id, "err", err)
	}
}

// osdMigLimit is the most plain bytes a capture may send.
func osdMigLimit(o agentproto.MigrationOptions) int64 {
	gb := o.LimitGB
	if gb <= 0 {
		gb = agentproto.DefaultMigrationLimitGB
	}
	return min(int64(gb)<<30, agentproto.MaxMigrationSize)
}

// ---- agent side: data ----

// agentMigration checks the signature and returns the device and migration.
// A migration of another device answers 404.
func (s *Server) agentMigration(w http.ResponseWriter, r *http.Request) (store.Device, store.OSDMigration, bool) {
	ip := ClientIP(r)
	if s.agentFails.Blocked(limiterIPKey(ip)) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return store.Device{}, store.OSDMigration{}, false
	}
	devID, ts, sig, err := agentproto.ParseRequestAuth(r.Header.Get(agentproto.HeaderAuth))
	if err != nil {
		s.agentFails.Fail(limiterIPKey(ip))
		http.Error(w, "signature required", http.StatusUnauthorized)
		return store.Device{}, store.OSDMigration{}, false
	}
	dev, err := s.st.DeviceByID(r.Context(), devID)
	if err != nil || !agentproto.VerifyRequest(dev.PublicKey, dev.ID, r.Method, r.URL.Path, ts, sig, s.now(), 5*time.Minute) {
		s.agentFails.Fail(limiterIPKey(ip))
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return store.Device{}, store.OSDMigration{}, false
	}
	id, ok := pathID(r)
	if !ok {
		http.Error(w, "no such migration", http.StatusNotFound)
		return dev, store.OSDMigration{}, false
	}
	m, err := s.st.OSDMigrationByID(r.Context(), id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return dev, m, false
		}
		http.Error(w, "no such migration", http.StatusNotFound)
		return dev, m, false
	}
	return dev, m, true
}

func isDevice(id *string, dev string) bool { return id != nil && *id == dev }

// handleAgentMigrationPost takes a chunk of a capture from the source agent.
// Chunks come in order; offset 0 starts the stream over (the agent
// restarted), and the last chunk again (its answer got lost) is accepted.
func (s *Server) handleAgentMigrationPost(w http.ResponseWriter, r *http.Request) {
	dev, m, ok := s.agentMigration(w, r)
	if !ok {
		return
	}
	if !isDevice(m.SourceDeviceID, dev.ID) {
		http.Error(w, "no such migration", http.StatusNotFound)
		return
	}
	off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || off < 0 {
		http.Error(w, "bad offset", http.StatusBadRequest)
		return
	}
	if r.ContentLength > agentproto.TransferChunk {
		http.Error(w, "chunk too large", http.StatusRequestEntityTooLarge)
		return
	}
	limit := osdMigLimit(m.Options)
	if off+max(r.ContentLength, 0) > limit {
		http.Error(w, "the profile is larger than the limit", http.StatusRequestEntityTooLarge)
		return
	}
	if free, ok := freeBytes(s.cfg.DataDir); ok && free < 2<<30 {
		http.Error(w, "disk full", http.StatusInsufficientStorage)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentproto.TransferChunk))
	if err != nil || len(data) == 0 {
		http.Error(w, "bad chunk", http.StatusBadRequest)
		return
	}
	end := off + int64(len(data))
	if end > limit {
		http.Error(w, "the profile is larger than the limit", http.StatusRequestEntityTooLarge)
		return
	}

	lock := s.osdMigLock(m.ID)
	lock.Lock()
	defer lock.Unlock()
	ctx := r.Context()
	if m, err = s.st.OSDMigrationByID(ctx, m.ID); err != nil {
		http.Error(w, "no such migration", http.StatusNotFound)
		return
	}
	if m.State != store.MigCaptureQueued && m.State != store.MigCapturing {
		http.Error(w, "not capturing", http.StatusConflict)
		return
	}
	have := m.Size
	switch {
	case off == have:
	case off == 0:
		// The agent starts over: drop what came before.
		s.purgeOSDMigrationData(m.ID)
		if err := s.st.SetOSDMigrationReceived(ctx, m.ID, have, 0); err != nil {
			http.Error(w, "not capturing", http.StatusConflict)
			return
		}
		have = 0
	case off < have && end == have:
		// The last chunk again: its answer got lost.
		if _, err := os.Stat(filepath.Join(s.osdMigDir(m.ID), osdChunkName(off))); err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fallthrough
	default:
		w.Header().Set("X-FW-Offset", strconv.FormatInt(have, 10))
		http.Error(w, "offset does not match", http.StatusConflict)
		return
	}
	h, err := s.osdStreamHash(m, off)
	if err != nil {
		s.log.Warn("profile migration: hash", "migration", m.ID, "err", err)
		http.Error(w, "stored data unreadable", http.StatusInternalServerError)
		return
	}
	if err := s.writeOSDChunk(m, off, data); err != nil {
		s.log.Warn("profile migration: write chunk", "migration", m.ID, "err", err)
		http.Error(w, "write failed", http.StatusInternalServerError)
		return
	}
	h.Write(data)
	if err := s.saveOSDHash(m.ID, end, h); err != nil {
		s.log.Warn("profile migration: save hash", "migration", m.ID, "err", err)
		http.Error(w, "write failed", http.StatusInternalServerError)
		return
	}
	if err := s.st.SetOSDMigrationReceived(ctx, m.ID, off, end); err != nil {
		http.Error(w, "not capturing", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAgentMigrationGet serves one chunk of a capture to the target agent.
func (s *Server) handleAgentMigrationGet(w http.ResponseWriter, r *http.Request) {
	dev, m, ok := s.agentMigration(w, r)
	if !ok {
		return
	}
	if !isDevice(m.TargetDeviceID, dev.ID) {
		http.Error(w, "no such migration", http.StatusNotFound)
		return
	}
	switch m.State {
	case store.MigRestoreQueued, store.MigRestoreWaiting, store.MigRestoring:
	default:
		http.Error(w, "not restoring", http.StatusConflict)
		return
	}
	if m.PurgedAt != nil {
		http.Error(w, "the data is gone", http.StatusGone)
		return
	}
	off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || off < 0 || off%agentproto.TransferChunk != 0 || (off >= m.Size && !(off == 0 && m.Size == 0)) {
		http.Error(w, "bad offset", http.StatusBadRequest)
		return
	}
	data, err := s.readOSDPlain(m, off, min(agentproto.TransferChunk, m.Size-off))
	if err != nil {
		s.log.Warn("profile migration: read chunk", "migration", m.ID, "err", err)
		http.Error(w, "stored data unreadable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

// ---- agent side: messages ----

func (s *Server) handleMigrationProfileListMsg(c *agentConn, e *agentproto.Envelope) error {
	var l agentproto.MigrationProfileList
	if err := e.Decode(&l); err != nil {
		return err
	}
	s.osd.mig.mu.Lock()
	p, ok := s.osd.mig.asks[e.ID]
	s.osd.mig.mu.Unlock()
	if !ok || p.deviceID != c.deviceID {
		return nil
	}
	select {
	case p.ch <- l:
	default:
	}
	return nil
}

func cleanSkipped(in map[string]int) map[string]int {
	if in == nil {
		return nil
	}
	out := map[string]int{}
	for k, v := range in {
		if k = cleanText(k, 30); k != "" && v >= 0 && len(out) < 16 {
			out[k] = v
		}
	}
	return out
}

func validAccountType(t string) string {
	switch t {
	case agentproto.AccountLocal, agentproto.AccountDomain, agentproto.AccountEntra:
		return t
	}
	return ""
}

func (s *Server) handleMigrationStatusMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var st agentproto.MigrationStatus
	if err := e.Decode(&st); err != nil {
		return err
	}
	m, err := s.st.OSDMigrationByID(ctx, st.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	p := store.OSDMigrationProgress{Message: cleanText(st.Message, 500), Files: st.Files, FilesDone: st.FilesDone,
		BytesDone: st.BytesDone, Skipped: cleanSkipped(st.Skipped)}
	if agentproto.ValidSID(st.UserSID) {
		p.UserSID, p.UserName, p.AccountType, p.WasAdmin = st.UserSID, cleanText(st.UserName, 256), validAccountType(st.AccountType), st.WasAdmin
	}
	ignore := func(err error) error {
		if errors.Is(err, store.ErrNotFound) {
			return nil // a status for a state the migration left (a re-sent final status)
		}
		return err
	}
	switch st.Phase {
	case agentproto.MigrationPhaseCapture:
		if !isDevice(m.SourceDeviceID, c.deviceID) {
			return nil
		}
		from := []string{store.MigCaptureQueued, store.MigCapturing}
		switch st.State {
		case agentproto.MigrationRunning, agentproto.MigrationWaiting:
			p.State = store.MigCapturing
			return ignore(s.st.SetOSDMigrationProgress(ctx, m.ID, p, from))
		case agentproto.MigrationCompleted:
			p.State = store.MigCapturing
			if err := s.st.SetOSDMigrationProgress(ctx, m.ID, p, from); err != nil {
				return ignore(err)
			}
			s.finishOSDCapture(ctx, m.ID, st)
			return nil
		case agentproto.MigrationFailed, agentproto.MigrationCanceled:
			p.State = store.MigCaptureFailed
			if st.State == agentproto.MigrationCanceled && p.Message == "" {
				p.Message = "canceled on the device"
			}
			if err := s.st.SetOSDMigrationProgress(ctx, m.ID, p, from); err != nil {
				return ignore(err)
			}
			s.purgeOSDMigrationData(m.ID)
			_ = s.st.MarkOSDMigrationPurged(ctx, m.ID, "", "", s.now())
			_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("osdeploy.migration.failed", m.Hostname, false,
				map[string]any{"migration": m.ID, "phase": st.Phase, "message": p.Message}))
			return nil
		}
	case agentproto.MigrationPhaseRestore:
		if !isDevice(m.TargetDeviceID, c.deviceID) {
			return nil
		}
		p.UserSID, p.UserName, p.AccountType = "", "", "" // the capture sets them
		from := []string{store.MigRestoreQueued, store.MigRestoreWaiting, store.MigRestoring}
		switch st.State {
		case agentproto.MigrationRunning:
			p.State = store.MigRestoring
			return ignore(s.st.SetOSDMigrationProgress(ctx, m.ID, p, from))
		case agentproto.MigrationWaiting:
			// The message holds the reason code (agentproto.Wait*) for the web interface.
			p.State = store.MigRestoreWaiting
			if reason := cleanText(st.Reason, 50); reason != "" {
				p.Message = reason
			}
			return ignore(s.st.SetOSDMigrationProgress(ctx, m.ID, p, from))
		case agentproto.MigrationCompleted:
			p.State = store.MigRestoring
			if err := s.st.SetOSDMigrationProgress(ctx, m.ID, p, from); err != nil {
				return ignore(err)
			}
			now := s.now()
			if err := s.st.CompleteOSDMigrationRestore(ctx, m.ID, now, now.Add(osdMigKeepRestored)); err != nil {
				return ignore(err)
			}
			s.log.Info("profile migration restored", "migration", m.ID, "device", c.deviceID)
			_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("osdeploy.migration.restored", m.Hostname, true,
				map[string]any{"migration": m.ID, "device": c.deviceID, "files": st.FilesDone}))
			return nil
		case agentproto.MigrationFailed, agentproto.MigrationCanceled:
			p.State = store.MigRestoreFailed
			if st.State == agentproto.MigrationCanceled && p.Message == "" {
				p.Message = "canceled on the device"
			}
			if err := s.st.SetOSDMigrationProgress(ctx, m.ID, p, from); err != nil {
				return ignore(err)
			}
			_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("osdeploy.migration.failed", m.Hostname, false,
				map[string]any{"migration": m.ID, "phase": st.Phase, "message": p.Message}))
			return nil
		}
	}
	return fmt.Errorf("unknown migration status %q/%q", st.Phase, st.State)
}

// finishOSDCapture checks the stream against the agent's size and hash.
func (s *Server) finishOSDCapture(ctx context.Context, id int64, st agentproto.MigrationStatus) {
	lock := s.osdMigLock(id)
	lock.Lock()
	m, err := s.st.OSDMigrationByID(ctx, id)
	if err != nil {
		lock.Unlock()
		return
	}
	var got string
	h, herr := s.osdStreamHash(m, m.Size)
	if herr == nil {
		got = hex.EncodeToString(h.Sum(nil))
	}
	lock.Unlock()
	ok := herr == nil && m.Size > 0 && strings.EqualFold(got, st.SHA256) && (st.Size == 0 || st.Size == m.Size)
	if !ok {
		msg := "the copy on the server does not match the device's (size or checksum)"
		if herr != nil {
			msg = "the copy on the server could not be read"
			s.log.Warn("profile migration: hash", "migration", id, "err", herr)
		}
		if err := s.st.SetOSDMigrationState(ctx, id, store.MigCaptureFailed, msg, []string{store.MigCaptureQueued, store.MigCapturing}); err == nil {
			s.purgeOSDMigrationData(id)
			_ = s.st.MarkOSDMigrationPurged(ctx, id, "", "", s.now())
			_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("osdeploy.migration.failed", m.Hostname, false,
				map[string]any{"migration": id, "phase": "capture", "message": msg, "size": m.Size, "agentSize": st.Size}))
		}
		return
	}
	now := s.now()
	if err := s.st.CompleteOSDMigrationCapture(ctx, id, strings.ToLower(got), now, now.Add(osdMigKeepCaptured)); err != nil {
		return
	}
	s.log.Info("profile migration captured", "migration", id, "size", m.Size)
	_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("osdeploy.migration.captured", m.Hostname, true,
		map[string]any{"migration": id, "size": m.Size, "user": m.UserName}))
	if m, err = s.st.OSDMigrationByID(ctx, id); err == nil {
		s.osdMigrationCaptured(ctx, m)
	}
}

func osdCaptureMsg(m store.OSDMigration) agentproto.MigrationCapture {
	return agentproto.MigrationCapture{ID: m.ID, UserSID: m.UserSID, Options: m.Options}
}

func (s *Server) sendOSDCapture(m store.OSDMigration) bool {
	if m.SourceDeviceID == nil {
		return false
	}
	return s.hub.send(*m.SourceDeviceID, agentproto.TypeMigrationCapture, osdCaptureMsg(m))
}

func (s *Server) sendOSDRestore(m store.OSDMigration) bool {
	if m.TargetDeviceID == nil {
		return false
	}
	pw := ""
	if m.TempPasswordEnc != "" {
		var err error
		if pw, err = s.box.Open(m.TempPasswordEnc); err != nil {
			s.log.Warn("profile migration: open password", "migration", m.ID, "err", err)
			return false
		}
	}
	return s.hub.send(*m.TargetDeviceID, agentproto.TypeMigrationRestore, agentproto.MigrationRestore{ID: m.ID, UserSID: m.UserSID,
		UserName: m.UserName, AccountType: m.AccountType, WasAdmin: m.WasAdmin, Options: m.Options, Password: pw,
		Size: m.Size, SHA256: m.SHA256})
}

// sendOSDCancel stops whatever an agent does for the migration.
func (s *Server) sendOSDCancel(m store.OSDMigration) {
	switch m.State {
	case store.MigCaptureQueued, store.MigCapturing:
		if m.SourceDeviceID != nil {
			s.hub.send(*m.SourceDeviceID, agentproto.TypeMigrationCancel, agentproto.MigrationCancel{ID: m.ID})
		}
	case store.MigRestoreQueued, store.MigRestoreWaiting, store.MigRestoring:
		if m.TargetDeviceID != nil {
			s.hub.send(*m.TargetDeviceID, agentproto.TypeMigrationCancel, agentproto.MigrationCancel{ID: m.ID})
		}
	}
}

// osdMigrationOnConnect sends a device the captures and restores that wait
// for it.
func (s *Server) osdMigrationOnConnect(ctx context.Context, deviceID string) {
	list, err := s.st.DeviceOSDMigrations(ctx, deviceID)
	if err != nil {
		return
	}
	for _, m := range list {
		if isDevice(m.SourceDeviceID, deviceID) && (m.State == store.MigCaptureQueued || m.State == store.MigCapturing) {
			s.sendOSDCapture(m)
		} else {
			s.sendOSDRestore(m)
		}
	}
}

// ---- deployment hooks ----

// osdMigrationGate holds back a deployment whose registration has a
// migration that is not captured yet. It returns the migration to link the
// deployment to, if any.
func (s *Server) osdMigrationGate(ctx context.Context, d *store.OSDDeployment) *store.OSDMigration {
	if d.RegistrationID == nil {
		return nil
	}
	m, err := s.st.OpenOSDMigrationForRegistration(ctx, *d.RegistrationID)
	if err != nil {
		return nil
	}
	if m.State != store.MigCaptured {
		if d.State == osdproto.StateApproved {
			d.State, d.ApprovedBy = osdproto.StatePending, ""
		}
		if d.Message == "" {
			d.Message = osdMigWaitMsg
		}
	}
	return &m
}

// osdMigrationCaptured approves deployments that waited for the capture,
// like any registered machine, when their medium trusts registrations.
func (s *Server) osdMigrationCaptured(ctx context.Context, m store.OSDMigration) {
	if m.DeploymentID == nil || m.RegistrationID == nil {
		return
	}
	d, err := s.st.OSDDeploymentByID(ctx, *m.DeploymentID)
	if err != nil || d.State != osdproto.StatePending || d.Message != osdMigWaitMsg || d.RegistrationID == nil ||
		*d.RegistrationID != *m.RegistrationID || d.MediaID == nil {
		return
	}
	media, err := s.st.OSDMediaByID(ctx, *d.MediaID)
	reg, rerr := s.st.OSDRegistrationByID(ctx, *m.RegistrationID)
	if err != nil || rerr != nil || !media.TrustRegs || !media.Usable(s.now()) {
		_ = s.st.SetOSDState(ctx, d.ID, osdproto.StatePending, osdMigReadyMsg, []string{osdproto.StatePending})
		return
	}
	if err := s.osdApplyRegistration(ctx, &d, reg); err != nil || d.State != osdproto.StateApproved {
		_ = s.st.SetOSDState(ctx, d.ID, osdproto.StatePending, osdMigReadyMsg, []string{osdproto.StatePending})
		return
	}
	if err := s.st.SetOSDChoice(ctx, d, []string{osdproto.StatePending}); err != nil {
		return
	}
	_ = s.st.UseOSDRegistration(ctx, reg.ID)
	s.log.Info("os deployment approved after the profile backup", "deployment", d.ID, "hostname", d.Hostname)
	_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("osdeploy.approve", d.Hostname, true,
		map[string]any{"deployment": d.ID, "registration": reg.ID, "migration": m.ID}))
}

// osdMigrationReleased tells a deployment that waited for a migration that
// it no longer has to.
func (s *Server) osdMigrationReleased(ctx context.Context, m store.OSDMigration) {
	if m.DeploymentID == nil {
		return
	}
	if d, err := s.st.OSDDeploymentByID(ctx, *m.DeploymentID); err == nil && d.State == osdproto.StatePending && d.Message == osdMigWaitMsg {
		_ = s.st.SetOSDState(ctx, d.ID, osdproto.StatePending, osdMigCanceledMsg, []string{osdproto.StatePending})
	}
}

// osdMigrationEnrolled queues the restore once the new Windows enrolled.
func (s *Server) osdMigrationEnrolled(ctx context.Context, d store.OSDDeployment, deviceID string) {
	m, err := s.st.OSDMigrationByDeployment(ctx, d.ID)
	if err != nil || m.State != store.MigCaptured {
		return
	}
	if err := s.queueOSDRestore(ctx, m, deviceID, []string{store.MigCaptured}); err != nil {
		s.log.Warn("profile migration: queue restore", "migration", m.ID, "err", err)
		return
	}
	s.log.Info("profile migration: restore queued", "migration", m.ID, "device", deviceID)
}

// queueOSDRestore points a captured migration at a device and sends the
// restore when the device is online.
func (s *Server) queueOSDRestore(ctx context.Context, m store.OSDMigration, deviceID string, from []string) error {
	pwEnc := ""
	if m.Options.RecreateLocalAccount && m.AccountType == agentproto.AccountLocal && m.TempPasswordEnc == "" {
		var err error
		if pwEnc, err = s.box.Seal(osdeploy.RandomPassword(16)); err != nil {
			return err
		}
	}
	if err := s.st.QueueOSDMigrationRestore(ctx, m.ID, deviceID, pwEnc, from); err != nil {
		return err
	}
	if m, err := s.st.OSDMigrationByID(ctx, m.ID); err == nil {
		s.sendOSDRestore(m)
	}
	return nil
}

// ---- housekeeping ----

func (s *Server) osdMigrationHousekeeping(ctx context.Context) {
	now := s.now()
	list, err := s.st.OSDMigrationsDue(ctx, now, now.Add(-osdMigStall))
	if err != nil {
		s.log.Warn("profile migration: housekeeping", "err", err)
		return
	}
	for _, m := range list {
		switch {
		case m.State == store.MigCapturing && m.UpdatedAt.Before(now.Add(-osdMigStall)):
			s.sendOSDCancel(m)
			s.purgeOSDMigrationData(m.ID)
			_ = s.st.MarkOSDMigrationPurged(ctx, m.ID, store.MigCaptureFailed, "no progress for 2 hours", now)
			s.osdMigrationReleased(ctx, m)
		case m.State == store.MigRestored:
			s.purgeOSDMigrationData(m.ID)
			_ = s.st.MarkOSDMigrationPurged(ctx, m.ID, "", "", now)
		default:
			s.sendOSDCancel(m)
			s.purgeOSDMigrationData(m.ID)
			_ = s.st.MarkOSDMigrationPurged(ctx, m.ID, store.MigExpired, "the backup was kept 30 days and removed", now)
		}
	}
}

// ---- web API ----

// osdMigInScope reports whether a user may see a migration: through the
// group of its source or target device or of its registration.
func (s *Server) osdMigInScope(r *http.Request, m store.OSDMigration) bool {
	sc := s.scope(r)
	if sc.All {
		return true
	}
	for _, g := range []*int64{m.SourceGroupID, m.TargetGroupID, m.RegGroupID} {
		if g != nil && sc.Allows(*g) {
			return true
		}
	}
	return false
}

func (s *Server) osdMigrationFor(w http.ResponseWriter, r *http.Request) (store.OSDMigration, bool) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return store.OSDMigration{}, false
	}
	m, err := s.st.OSDMigrationByID(r.Context(), id)
	if err != nil || !s.osdMigInScope(r, m) {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return m, false
		}
		apiError(w, http.StatusNotFound, "not_found")
		return m, false
	}
	return m, true
}

func (s *Server) handleListOSDMigrations(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListOSDMigrations(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"migrations": list})
}

func (s *Server) handleGetOSDMigration(w http.ResponseWriter, r *http.Request) {
	if m, ok := s.osdMigrationFor(w, r); ok {
		writeJSON(w, http.StatusOK, m)
	}
}

func (s *Server) handleOSDDeviceProfiles(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	if dev.Platform != "windows" {
		apiError(w, http.StatusBadRequest, "invalid_device")
		return
	}
	id := newUUID()
	ch := make(chan agentproto.MigrationProfileList, 1)
	s.osd.mig.mu.Lock()
	if s.osd.mig.asks == nil {
		s.osd.mig.asks = map[string]pendingProfiles{}
	}
	s.osd.mig.asks[id] = pendingProfiles{deviceID: dev.ID, ch: ch}
	s.osd.mig.mu.Unlock()
	defer func() {
		s.osd.mig.mu.Lock()
		delete(s.osd.mig.asks, id)
		s.osd.mig.mu.Unlock()
	}()
	if !s.hub.sendID(dev.ID, agentproto.TypeMigrationProfiles, id, struct{}{}) {
		apiError(w, http.StatusBadGateway, "agent_offline")
		return
	}
	t := time.NewTimer(osdMigAskTimeout)
	defer t.Stop()
	var l agentproto.MigrationProfileList
	select {
	case l = <-ch:
	case <-t.C:
		apiError(w, http.StatusGatewayTimeout, "agent_timeout")
		return
	case <-r.Context().Done():
		return
	}
	if l.Error != "" {
		apiErrorDetail(w, http.StatusBadGateway, "agent_error", cleanText(l.Error, 500))
		return
	}
	out := []agentproto.MigrationProfile{}
	for _, p := range l.Profiles {
		if len(out) >= agentproto.MaxMigrationProfiles || !agentproto.ValidSID(p.SID) {
			continue
		}
		p.UserName, p.Path, p.AccountType = cleanText(p.UserName, 256), cleanText(p.Path, 260), validAccountType(p.AccountType)
		p.LastUsed = validTime(derefTime(p.LastUsed))
		p.SizeBytes = max(p.SizeBytes, 0)
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": out})
}

func derefTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

type osdMigrationReq struct {
	DeviceID  string                       `json:"deviceId"`
	UserSID   string                       `json:"userSid"`
	ProfileID int64                        `json:"profileId"`
	Hostname  string                       `json:"hostname"`
	GroupID   *int64                       `json:"groupId"`
	Options   *agentproto.MigrationOptions `json:"options"`
}

// cleanMigrationOptions checks options; nil gives the defaults.
func cleanMigrationOptions(o *agentproto.MigrationOptions) (agentproto.MigrationOptions, bool) {
	if o == nil {
		return agentproto.DefaultMigrationOptions(), true
	}
	out := *o
	if out.LimitGB == 0 {
		out.LimitGB = agentproto.DefaultMigrationLimitGB
	}
	if out.LimitGB < 0 || int64(out.LimitGB) > agentproto.MaxMigrationSize>>30 || len(out.Excludes) > agentproto.MaxMigrationExcludes {
		return out, false
	}
	ex := []string{}
	for _, p := range out.Excludes {
		p = strings.TrimSpace(p)
		if !agentproto.ValidExclude(p) {
			return out, false
		}
		ex = append(ex, p)
	}
	out.Excludes = ex
	return out, true
}

// osdDeviceMAC picks the MAC of a physical adapter from a device's
// inventory, for a device without a usable serial number.
func osdDeviceMAC(raw json.RawMessage) string {
	var hw agentproto.Hardware
	if len(raw) == 0 || json.Unmarshal(raw, &hw) != nil {
		return ""
	}
	for _, n := range hw.Network {
		name := strings.ToLower(n.Name)
		// TODO(DevPiet): adapter names are a weak signal; the inventory has no "physical" flag.
		if strings.Contains(name, "virtual") || strings.Contains(name, "vethernet") ||
			strings.Contains(name, "bluetooth") || strings.Contains(name, "vpn") || strings.Contains(name, "loopback") ||
			strings.Contains(name, "miniport") || strings.Contains(name, "tap") {
			continue
		}
		if mac := osdproto.NormalizeMAC(n.MAC); mac != "" {
			return mac
		}
	}
	return ""
}

func (s *Server) handleCreateOSDMigration(w http.ResponseWriter, r *http.Request) {
	var req osdMigrationReq
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	dev, err := s.st.DeviceByID(ctx, req.DeviceID)
	if err != nil || !s.scope(r).Allows(dev.GroupID) || dev.Platform != "windows" {
		apiError(w, http.StatusBadRequest, "invalid_device")
		return
	}
	if req.UserSID != "" && !agentproto.ValidSID(req.UserSID) {
		apiError(w, http.StatusBadRequest, "invalid_options")
		return
	}
	opts, ok := cleanMigrationOptions(req.Options)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_options")
		return
	}
	hostname := strings.ToUpper(strings.TrimSpace(req.Hostname))
	if hostname == "" {
		hostname, _, _ = strings.Cut(strings.ToUpper(dev.Hostname), ".")
	}
	if !osdproto.ValidHostname(hostname) {
		apiError(w, http.StatusBadRequest, "invalid_hostname")
		return
	}
	if _, err := s.st.OpenOSDMigrationForDevice(ctx, dev.ID); err == nil {
		apiError(w, http.StatusConflict, "migration_open")
		return
	}
	// The machine is known by its serial number; only without one by the
	// MAC address (a dock's adapter moves between machines).
	serial := cleanText(osdproto.NormalizeSerial(dev.Serial), 100)
	mac := ""
	if serial == "" {
		mac = osdDeviceMAC(dev.Hardware)
	}
	if serial == "" && mac == "" {
		apiError(w, http.StatusBadRequest, "invalid_device")
		return
	}
	group := req.GroupID
	if group == nil {
		g := dev.GroupID
		group = &g
	}
	regReq := osdRegReq{Serial: serial, MAC: mac, Hostname: hostname, ProfileID: req.ProfileID, GroupID: group, Once: true,
		Notes: "profile migration of " + dev.Hostname}
	var regID int64
	if cur, err := s.st.FindOSDRegistration(ctx, serial, mac); err == nil {
		if !s.osdRegInScope(r, cur) {
			apiError(w, http.StatusConflict, "registration_conflict")
			return
		}
		if _, err := s.st.OpenOSDMigrationForRegistration(ctx, cur.ID); err == nil {
			apiError(w, http.StatusConflict, "migration_open")
			return
		}
		regID = cur.ID
		regReq.Serial, regReq.MAC, regReq.UUID, regReq.DriverIDs, regReq.Notes = cur.Serial, cur.MAC, cur.UUID, cur.DriverIDs, cur.Notes
	} else if !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	reg, code := s.osdRegistration(ctx, r, regReq)
	switch code {
	case "":
	case "identifier_required", "invalid_mac", "invalid_uuid":
		apiError(w, http.StatusBadRequest, "invalid_device")
		return
	case "invalid_driver":
		apiError(w, http.StatusBadRequest, "invalid_profile")
		return
	default:
		apiError(w, http.StatusBadRequest, code)
		return
	}
	u, _ := currentUser(r)
	reg.ID, reg.CreatedBy = regID, u.Username
	// TODO(DevPiet): registration and migration are not saved in one transaction.
	saved, err := s.st.SaveOSDRegistration(ctx, reg)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			apiError(w, http.StatusConflict, "registration_conflict")
			return
		}
		s.storeError(w, r, err)
		return
	}
	if err := s.st.ResetOSDRegistrationUse(ctx, saved.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		s.internalError(w, r, err)
		return
	}
	keyEnc, err := s.box.Seal(hex.EncodeToString(key))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	devID := dev.ID
	m, err := s.st.CreateOSDMigration(ctx, store.OSDMigration{SourceDeviceID: &devID, RegistrationID: &saved.ID, Hostname: hostname,
		Serial: dev.Serial, UserSID: req.UserSID, Options: opts, DataKeyEnc: keyEnc, CreatedBy: u.Username})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			apiError(w, http.StatusConflict, "migration_open")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.sendOSDCapture(m)
	s.audit(r, "osdeploy.migration.create", hostname, true, map[string]any{"migration": m.ID, "device": dev.ID,
		"source": dev.Hostname, "registration": saved.ID, "profile": saved.ProfileName, "user": req.UserSID})
	writeJSON(w, http.StatusCreated, m)
}

// handleCaptureOSDMigration starts a failed or canceled capture again.
func (s *Server) handleCaptureOSDMigration(w http.ResponseWriter, r *http.Request) {
	m, ok := s.osdMigrationFor(w, r)
	if !ok {
		return
	}
	if m.SourceDeviceID == nil {
		apiError(w, http.StatusBadRequest, "invalid_device")
		return
	}
	lock := s.osdMigLock(m.ID)
	lock.Lock()
	s.purgeOSDMigrationData(m.ID)
	err := s.st.RestartOSDMigrationCapture(r.Context(), m.ID, []string{store.MigCaptureFailed, store.MigCanceled})
	lock.Unlock()
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			apiError(w, http.StatusConflict, "not_failed")
		case errors.Is(err, store.ErrConflict):
			apiError(w, http.StatusConflict, "migration_open")
		default:
			s.internalError(w, r, err)
		}
		return
	}
	// TODO(DevPiet): a registration that was used or deleted meanwhile is not made again here.
	m, _ = s.st.OSDMigrationByID(r.Context(), m.ID)
	s.sendOSDCapture(m)
	s.audit(r, "osdeploy.migration.capture", m.Hostname, true, map[string]any{"migration": m.ID})
	writeJSON(w, http.StatusOK, m)
}

// handleRestoreOSDMigration restores a capture to a device by hand.
func (s *Server) handleRestoreOSDMigration(w http.ResponseWriter, r *http.Request) {
	m, ok := s.osdMigrationFor(w, r)
	if !ok {
		return
	}
	var req struct {
		DeviceID string `json:"deviceId"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	target := req.DeviceID
	if target == "" && m.TargetDeviceID != nil {
		target = *m.TargetDeviceID
	}
	dev, err := s.st.DeviceByID(r.Context(), target)
	if target == "" || err != nil || !s.scope(r).Allows(dev.GroupID) || dev.Platform != "windows" {
		apiError(w, http.StatusBadRequest, "invalid_device")
		return
	}
	if m.CapturedAt == nil || m.PurgedAt != nil || m.SHA256 == "" {
		apiError(w, http.StatusConflict, "not_captured")
		return
	}
	from := []string{store.MigCaptured, store.MigRestoreQueued, store.MigRestoreWaiting, store.MigRestoring, store.MigRestored,
		store.MigRestoreFailed}
	if m.TargetDeviceID != nil && *m.TargetDeviceID != dev.ID {
		s.sendOSDCancel(m) // the old target stops
	}
	if err := s.queueOSDRestore(r.Context(), m, dev.ID, from); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusConflict, "not_captured")
			return
		}
		s.internalError(w, r, err)
		return
	}
	m, _ = s.st.OSDMigrationByID(r.Context(), m.ID)
	s.audit(r, "osdeploy.migration.restore", m.Hostname, true, map[string]any{"migration": m.ID, "device": dev.ID, "target": dev.Hostname})
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleCancelOSDMigration(w http.ResponseWriter, r *http.Request) {
	m, ok := s.osdMigrationFor(w, r)
	if !ok {
		return
	}
	from := []string{store.MigCaptureQueued, store.MigCapturing, store.MigCaptured, store.MigCaptureFailed, store.MigRestoreQueued,
		store.MigRestoreWaiting, store.MigRestoring, store.MigRestoreFailed}
	u, _ := currentUser(r)
	lock := s.osdMigLock(m.ID)
	lock.Lock()
	err := s.st.SetOSDMigrationState(r.Context(), m.ID, store.MigCanceled, "by "+u.Username, from)
	if err == nil {
		s.purgeOSDMigrationData(m.ID)
		_ = s.st.MarkOSDMigrationPurged(r.Context(), m.ID, "", "", s.now())
	}
	lock.Unlock()
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusConflict, "not_active")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.sendOSDCancel(m)
	s.osdMigrationReleased(r.Context(), m)
	s.audit(r, "osdeploy.migration.cancel", m.Hostname, true, map[string]any{"migration": m.ID, "state": m.State})
	m, _ = s.st.OSDMigrationByID(r.Context(), m.ID)
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteOSDMigration(w http.ResponseWriter, r *http.Request) {
	m, ok := s.osdMigrationFor(w, r)
	if !ok {
		return
	}
	if m.State == store.MigCapturing || m.State == store.MigRestoring {
		apiError(w, http.StatusConflict, "busy")
		return
	}
	s.sendOSDCancel(m)
	lock := s.osdMigLock(m.ID)
	lock.Lock()
	s.purgeOSDMigrationData(m.ID)
	err := s.st.DeleteOSDMigration(r.Context(), m.ID)
	lock.Unlock()
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	s.osdMigrationReleased(r.Context(), m)
	s.osd.mig.mu.Lock()
	delete(s.osd.mig.locks, m.ID)
	s.osd.mig.mu.Unlock()
	s.audit(r, "osdeploy.migration.delete", m.Hostname, true, map[string]any{"migration": m.ID})
	w.WriteHeader(http.StatusNoContent)
}

// handleOSDMigrationPassword shows the one-time password of a recreated
// local account. Like the admin password, it needs security.keys.
func (s *Server) handleOSDMigrationPassword(w http.ResponseWriter, r *http.Request) {
	m, ok := s.osdMigrationFor(w, r)
	if !ok {
		return
	}
	if m.TempPasswordEnc == "" {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	pw, err := s.box.Open(m.TempPasswordEnc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.migration.password", m.Hostname, true, map[string]any{"migration": m.ID, "user": m.UserName})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"userName": m.UserName, "password": pw})
}
