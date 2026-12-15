package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// OS deployment (docs/osdeploy.md). Windows sources and boot media are big
// and can be made again, so they live in DataDir/osdeploy, which backups
// skip; driver packages are uploaded by hand and live in
// DataDir/osdeploy-drivers, which backups keep.

const (
	maxOSDISO       = 16 << 30  // a Windows ISO
	maxOSDChunk     = 256 << 20 // one upload request
	maxOSDDriver    = 4 << 30
	osdUploadMaxAge = 48 * time.Hour
)

// osdState is the module's runtime state.
type osdState struct {
	jobMu    sync.Mutex // one import or build at a time
	uploadMu sync.Mutex
	tools    osdeploy.Tools
	once     sync.Once
	hellos   *auth.Limiter // hellos per address
	// The shipped client's hash, by modification time (guarded by uploadMu).
	clientSHA string
	clientMod time.Time
	mig       osdMigState // profile migrations
}

func (s *Server) osdTools() osdeploy.Tools {
	s.osd.once.Do(func() {
		if s.osd.tools.Wimlib == "" {
			s.osd.tools = osdeploy.DefaultTools()
		}
	})
	return s.osd.tools
}

func (s *Server) osdDir(parts ...string) string {
	return filepath.Join(append([]string{s.cfg.DataDir, "osdeploy"}, parts...)...)
}

func (s *Server) osdDriversDir() string { return filepath.Join(s.cfg.DataDir, "osdeploy-drivers") }

// osdClientPath is the WinPE client shipped with the server package.
func (s *Server) osdClientPath() string {
	return filepath.Join(filepath.Dir(s.cfg.AgentDir), "osd", "fleetwarden-pe.exe")
}

func (s *Server) osdeployRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermOSDManage, 0, h) }
	deploy := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermOSDDeploy, 0, h) }

	s.osdClientRoutes(mux)
	mux.Handle("GET /api/v1/osdeploy/status", view(s.handleOSDStatus))
	// Windows sources
	mux.Handle("GET /api/v1/osdeploy/sources", view(s.handleListOSDSources))
	mux.Handle("POST /api/v1/osdeploy/uploads", manage(s.handleStartOSDUpload))
	mux.Handle("PUT /api/v1/osdeploy/uploads/{id}", manage(s.handleOSDUploadChunk))
	mux.Handle("POST /api/v1/osdeploy/uploads/{id}/finish", manage(s.handleFinishOSDUpload))
	mux.Handle("DELETE /api/v1/osdeploy/uploads/{id}", manage(s.handleDeleteOSDUpload))
	mux.Handle("GET /api/v1/osdeploy/import-files", manage(s.handleOSDImportFiles))
	mux.Handle("POST /api/v1/osdeploy/sources/import", manage(s.handleImportOSDSource))
	mux.Handle("PATCH /api/v1/osdeploy/sources/{id}", manage(s.handleRenameOSDSource))
	mux.Handle("DELETE /api/v1/osdeploy/sources/{id}", manage(s.handleDeleteOSDSource))
	// drivers
	mux.Handle("GET /api/v1/osdeploy/drivers", view(s.handleListOSDDrivers))
	mux.Handle("POST /api/v1/osdeploy/drivers/file", manage(s.handleOSDDriverFile))
	mux.Handle("POST /api/v1/osdeploy/drivers", manage(s.handleCreateOSDDriver))
	mux.Handle("PUT /api/v1/osdeploy/drivers/{id}", manage(s.handleUpdateOSDDriver))
	mux.Handle("DELETE /api/v1/osdeploy/drivers/{id}", manage(s.handleDeleteOSDDriver))
	// profiles
	mux.Handle("GET /api/v1/osdeploy/profiles", view(s.handleListOSDProfiles))
	mux.Handle("POST /api/v1/osdeploy/profiles", manage(s.handleSaveOSDProfile))
	mux.Handle("PUT /api/v1/osdeploy/profiles/{id}", manage(s.handleSaveOSDProfile))
	mux.Handle("DELETE /api/v1/osdeploy/profiles/{id}", manage(s.handleDeleteOSDProfile))
	// boot media
	mux.Handle("GET /api/v1/osdeploy/media", view(s.handleListOSDMedia))
	mux.Handle("POST /api/v1/osdeploy/media", manage(s.handleCreateOSDMedia))
	mux.Handle("PUT /api/v1/osdeploy/media/{id}", manage(s.handleUpdateOSDMedia))
	mux.Handle("POST /api/v1/osdeploy/media/{id}/rebuild", manage(s.handleRebuildOSDMedia))
	mux.Handle("POST /api/v1/osdeploy/media/{id}/revoke", manage(s.handleRevokeOSDMedia))
	mux.Handle("DELETE /api/v1/osdeploy/media/{id}", manage(s.handleDeleteOSDMedia))
	mux.Handle("GET /api/v1/osdeploy/media/{id}/download", deploy(s.handleDownloadOSDMedia))
	// registrations
	mux.Handle("GET /api/v1/osdeploy/registrations", view(s.handleListOSDRegistrations))
	mux.Handle("POST /api/v1/osdeploy/registrations", deploy(s.handleSaveOSDRegistration))
	mux.Handle("PUT /api/v1/osdeploy/registrations/{id}", deploy(s.handleSaveOSDRegistration))
	mux.Handle("DELETE /api/v1/osdeploy/registrations/{id}", deploy(s.handleDeleteOSDRegistration))
	mux.Handle("POST /api/v1/osdeploy/registrations/import", deploy(s.handleImportOSDRegistrations))
	// deployments
	mux.Handle("GET /api/v1/osdeploy/deployments", view(s.handleListOSDDeployments))
	mux.Handle("GET /api/v1/osdeploy/deployments/{id}", view(s.handleGetOSDDeployment))
	mux.Handle("POST /api/v1/osdeploy/deployments/{id}/approve", deploy(s.handleApproveOSDDeployment))
	mux.Handle("POST /api/v1/osdeploy/deployments/{id}/reject", deploy(s.handleRejectOSDDeployment))
	mux.Handle("POST /api/v1/osdeploy/deployments/{id}/cancel", deploy(s.handleCancelOSDDeployment))
	mux.Handle("POST /api/v1/osdeploy/deployments/{id}/register", deploy(s.handleRegisterFromOSDDeployment))
	mux.Handle("GET /api/v1/osdeploy/deployments/{id}/password", s.authed(auth.PermSecurityKeys, 0, s.handleOSDPassword))
	mux.Handle("DELETE /api/v1/osdeploy/deployments/{id}", deploy(s.handleDeleteOSDDeployment))
	s.osdMigrationRoutes(mux, view, deploy)
}

// ---- status ----

type osdStatus struct {
	MissingTools    []string `json:"missingTools"`
	ClientAvailable bool     `json:"clientAvailable"`
	ServerURL       string   `json:"serverUrl"`
	ImportDir       string   `json:"importDir"`
	Waiting         int      `json:"waiting"`
	Active          int      `json:"active"`
}

func (s *Server) handleOSDStatus(w http.ResponseWriter, r *http.Request) {
	st := osdStatus{MissingTools: s.osdTools().Missing(), ServerURL: s.baseURL(r), ImportDir: s.osdDir("import")}
	if st.MissingTools == nil {
		st.MissingTools = []string{}
	}
	sort.Strings(st.MissingTools)
	_, err := os.Stat(s.osdClientPath())
	st.ClientAvailable = err == nil
	deps, err := s.st.ListOSDDeployments(r.Context(), store.OSDDeploymentQuery{Active: true, Scope: s.scope(r)})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, d := range deps {
		st.Active++
		if d.State == osdproto.StatePending || d.State == osdproto.StateWizard {
			st.Waiting++
		}
	}
	writeJSON(w, http.StatusOK, st)
}

// ---- sources ----

func (s *Server) handleListOSDSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListOSDSources(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type osdUploadMeta struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	User    string    `json:"user"`
	Started time.Time `json:"started"`
}

var uploadIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *Server) osdUploadPath(id string) (string, bool) {
	if !uploadIDRe.MatchString(id) {
		return "", false
	}
	return s.osdDir("uploads", id), true
}

// handleStartOSDUpload begins a resumable upload of a Windows ISO. The web
// interface sends it in chunks, so a reverse proxy's body limit or a broken
// connection does not lose gigabytes.
func (s *Server) handleStartOSDUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if !decode(w, r, &req) {
		return
	}
	req.Name = safeFileName(req.Name)
	if !strings.EqualFold(filepath.Ext(req.Name), ".iso") {
		apiError(w, http.StatusBadRequest, "not_an_iso")
		return
	}
	if req.Size <= 0 || req.Size > maxOSDISO {
		apiError(w, http.StatusRequestEntityTooLarge, "iso_too_large")
		return
	}
	if err := os.MkdirAll(s.osdDir("uploads"), 0o750); err != nil {
		s.internalError(w, r, err)
		return
	}
	id := randomHex(16)
	path, _ := s.osdUploadPath(id)
	u, _ := currentUser(r)
	meta, _ := json.Marshal(osdUploadMeta{Name: req.Name, Size: req.Size, User: u.Username, Started: s.now()})
	if err := os.WriteFile(path+".json", meta, 0o640); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := os.WriteFile(path+".part", nil, 0o640); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "chunkSize": 64 << 20})
}

func (s *Server) loadOSDUpload(w http.ResponseWriter, r *http.Request) (string, osdUploadMeta, bool) {
	path, ok := s.osdUploadPath(r.PathValue("id"))
	var meta osdUploadMeta
	if ok {
		raw, err := os.ReadFile(path + ".json")
		ok = err == nil && json.Unmarshal(raw, &meta) == nil
	}
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
	}
	return path, meta, ok
}

// handleOSDUploadChunk appends a chunk at ?offset=; a chunk for an offset
// already received is answered with the current size so the client resumes.
func (s *Server) handleOSDUploadChunk(w http.ResponseWriter, r *http.Request) {
	path, meta, ok := s.loadOSDUpload(w, r)
	if !ok {
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		apiError(w, http.StatusBadRequest, "bad_offset")
		return
	}
	s.osd.uploadMu.Lock()
	defer s.osd.uploadMu.Unlock()
	f, err := os.OpenFile(path+".part", os.O_WRONLY, 0)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if offset != fi.Size() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "offset_mismatch", "received": fi.Size()})
		return
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		s.internalError(w, r, err)
		return
	}
	limit := min(int64(maxOSDChunk), meta.Size-offset)
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		// Keep what arrived whole; the client resumes from the size it is told.
		_ = f.Truncate(offset + n)
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			apiError(w, http.StatusRequestEntityTooLarge, "chunk_too_large")
			return
		}
		apiError(w, http.StatusBadRequest, "upload_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": offset + n})
}

func (s *Server) handleDeleteOSDUpload(w http.ResponseWriter, r *http.Request) {
	path, _, ok := s.loadOSDUpload(w, r)
	if !ok {
		return
	}
	os.Remove(path + ".part")
	os.Remove(path + ".json")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFinishOSDUpload(w http.ResponseWriter, r *http.Request) {
	path, meta, ok := s.loadOSDUpload(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	fi, err := os.Stat(path + ".part")
	if err != nil || fi.Size() != meta.Size {
		apiError(w, http.StatusBadRequest, "upload_incomplete")
		return
	}
	name := cleanText(req.Name, 120)
	if name == "" {
		name = strings.TrimSuffix(meta.Name, filepath.Ext(meta.Name))
	}
	src, err := s.startOSDImport(r, name, meta.Name, path+".part", true)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	os.Remove(path + ".json")
	writeJSON(w, http.StatusAccepted, src)
}

// handleOSDImportFiles lists the ISOs copied to the import folder on the
// server (scp, a USB disk), for ISOs too big to upload through a browser.
func (s *Server) handleOSDImportFiles(w http.ResponseWriter, r *http.Request) {
	type file struct {
		Name     string    `json:"name"`
		Size     int64     `json:"size"`
		Modified time.Time `json:"modified"`
	}
	out := []file{}
	ents, _ := os.ReadDir(s.osdDir("import"))
	for _, e := range ents {
		if e.Type().IsRegular() && strings.EqualFold(filepath.Ext(e.Name()), ".iso") {
			if fi, err := e.Info(); err == nil {
				out = append(out, file{Name: e.Name(), Size: fi.Size(), Modified: fi.ModTime()})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dir": s.osdDir("import"), "files": out})
}

func (s *Server) handleImportOSDSource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		File string `json:"file"`
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	file := filepath.Base(req.File)
	path := s.osdDir("import", file)
	fi, err := os.Lstat(path)
	if file != req.File || !strings.EqualFold(filepath.Ext(file), ".iso") || err != nil || !fi.Mode().IsRegular() {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	name := cleanText(req.Name, 120)
	if name == "" {
		name = strings.TrimSuffix(file, filepath.Ext(file))
	}
	src, err := s.startOSDImport(r, name, file, path, false)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, src)
}

// startOSDImport creates the source and unpacks the ISO in the background.
func (s *Server) startOSDImport(r *http.Request, name, fileName, iso string, removeISO bool) (store.OSDSource, error) {
	u, _ := currentUser(r)
	src, err := s.st.CreateOSDSource(r.Context(), name, fileName, u.Username)
	if err != nil {
		return src, err
	}
	s.audit(r, "osdeploy.source_import", name, true, map[string]any{"id": src.ID, "file": fileName})
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.osd.jobMu.Lock()
		defer s.osd.jobMu.Unlock()
		ctx := s.bgCtx
		dir := s.osdDir("sources", strconv.FormatInt(src.ID, 10))
		res, err := s.osdTools().ImportISO(ctx, iso, dir)
		if removeISO {
			os.Remove(iso)
		}
		src.State = "ready"
		if err != nil {
			src.State, src.Error = "failed", lastLine(err.Error())
			os.RemoveAll(dir)
			s.log.Warn("os deployment: import a Windows ISO", "source", src.ID, "err", err)
		} else {
			src.ImageFile, src.ImageSize, src.ImageSHA256 = res.ImageFile, res.ImageSize, res.SHA256
			src.Editions, src.Arch, src.Build = res.Editions, res.Arch, res.Build
		}
		if err := s.st.FinishOSDSource(context.WithoutCancel(ctx), src); err != nil {
			s.log.Warn("os deployment: store the import", "err", err)
		}
	}()
	return src, nil
}

func (s *Server) handleRenameOSDSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var req struct {
		Name string `json:"name"`
	}
	if !ok || !decode(w, r, &req) {
		if !ok {
			apiError(w, http.StatusNotFound, "not_found")
		}
		return
	}
	name := cleanText(req.Name, 120)
	if name == "" {
		apiError(w, http.StatusBadRequest, "name_required")
		return
	}
	if err := s.st.RenameOSDSource(r.Context(), id, name); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteOSDSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	src, err := s.st.OSDSourceByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if src.State == "importing" {
		apiError(w, http.StatusConflict, "source_busy")
		return
	}
	if err := s.st.DeleteOSDSource(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrConflict) {
			apiError(w, http.StatusConflict, "source_in_use")
			return
		}
		s.storeError(w, r, err)
		return
	}
	os.RemoveAll(s.osdDir("sources", strconv.FormatInt(id, 10)))
	s.audit(r, "osdeploy.source_delete", src.Name, true, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

// storeError answers 404 for a missing row, 409 for a conflict, else 500.
func (s *Server) storeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		apiError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, store.ErrConflict):
		apiError(w, http.StatusConflict, "conflict")
	default:
		s.internalError(w, r, err)
	}
}

// ---- drivers ----

func (s *Server) handleListOSDDrivers(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListOSDDrivers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleOSDDriverFile stores a .zip or .cab with .inf drivers under its SHA-256.
func (s *Server) handleOSDDriverFile(w http.ResponseWriter, r *http.Request) {
	name := safeFileName(r.Header.Get("X-File-Name"))
	ext := strings.ToLower(filepath.Ext(name))
	if name == "" || (ext != ".zip" && ext != ".cab") {
		apiError(w, http.StatusBadRequest, "unsupported_driver_file")
		return
	}
	if r.ContentLength > maxOSDDriver {
		apiError(w, http.StatusRequestEntityTooLarge, "driver_too_large")
		return
	}
	dir := s.osdDriversDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		s.internalError(w, r, err)
		return
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), http.MaxBytesReader(w, r.Body, maxOSDDriver))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &mbe):
		apiError(w, http.StatusRequestEntityTooLarge, "driver_too_large")
		return
	case err != nil:
		apiError(w, http.StatusBadRequest, "upload_failed")
		return
	case n == 0:
		apiError(w, http.StatusBadRequest, "unsupported_driver_file")
		return
	}
	if ext == ".zip" && !zipHasINF(tmp.Name()) {
		apiError(w, http.StatusBadRequest, "no_inf_in_zip")
		return
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := os.Rename(tmp.Name(), filepath.Join(dir, sum)); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, uploadResult{SHA256: sum, Size: n, Name: name})
}

type osdDriverReq struct {
	SHA256       string `json:"sha256"`
	FileName     string `json:"fileName"`
	Name         string `json:"name"`
	Usage        string `json:"usage"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Notes        string `json:"notes"`
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (req osdDriverReq) driver() (store.OSDDriver, string) {
	d := store.OSDDriver{Name: cleanText(req.Name, 200), Usage: req.Usage, Manufacturer: cleanText(req.Manufacturer, 120),
		Model: cleanText(req.Model, 120), Notes: cleanText(req.Notes, 2000)}
	switch {
	case d.Name == "":
		return d, "name_required"
	case d.Usage != "pe" && d.Usage != "os":
		return d, "invalid_usage"
	}
	return d, ""
}

func (s *Server) handleCreateOSDDriver(w http.ResponseWriter, r *http.Request) {
	var req osdDriverReq
	if !decode(w, r, &req) {
		return
	}
	d, bad := req.driver()
	if bad != "" {
		apiError(w, http.StatusBadRequest, bad)
		return
	}
	d.FileName = safeFileName(req.FileName)
	ext := strings.ToLower(filepath.Ext(d.FileName))
	fi, err := os.Stat(filepath.Join(s.osdDriversDir(), req.SHA256))
	if !shaRe.MatchString(req.SHA256) || err != nil || (ext != ".zip" && ext != ".cab") {
		apiError(w, http.StatusBadRequest, "upload_missing")
		return
	}
	d.SHA256, d.Size = req.SHA256, fi.Size()
	d, err = s.st.CreateOSDDriver(r.Context(), d)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.driver_add", d.Name, true, map[string]any{"id": d.ID, "usage": d.Usage, "sha256": d.SHA256})
	writeJSON(w, http.StatusCreated, d)
}

func (s *Server) handleUpdateOSDDriver(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	var req osdDriverReq
	if !decode(w, r, &req) {
		return
	}
	d, bad := req.driver()
	if bad != "" {
		apiError(w, http.StatusBadRequest, bad)
		return
	}
	d.ID = id
	d, err := s.st.UpdateOSDDriver(r.Context(), d)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.driver_update", d.Name, true, map[string]any{"id": id})
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleDeleteOSDDriver(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	d, err := s.st.OSDDriverByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if err := s.st.DeleteOSDDriver(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	if keep, err := s.st.OSDDriverFiles(r.Context()); err == nil && !keep[d.SHA256] {
		os.Remove(filepath.Join(s.osdDriversDir(), d.SHA256))
	}
	s.audit(r, "osdeploy.driver_delete", d.Name, true, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

// ---- profiles ----

func (s *Server) handleListOSDProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListOSDProfiles(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type osdProfileReq struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	SourceID          int64    `json:"sourceId"`
	ImageIndex        int      `json:"imageIndex"`
	GroupID           *int64   `json:"groupId"`
	HostnameTemplate  string   `json:"hostnameTemplate"`
	UILanguage        string   `json:"uiLanguage"`
	UserLocale        string   `json:"userLocale"`
	InputLocale       string   `json:"inputLocale"`
	TimeZone          string   `json:"timeZone"`
	JoinType          string   `json:"joinType"`
	Workgroup         string   `json:"workgroup"`
	Domain            string   `json:"domain"`
	DomainOU          string   `json:"domainOu"`
	DomainUser        string   `json:"domainUser"`
	AdminUser         string   `json:"adminUser"`
	AdminPasswordMode string   `json:"adminPasswordMode"`
	Organization      string   `json:"organization"`
	DriverIDs         []int64  `json:"driverIds"`
	InWizard          bool     `json:"inWizard"`
	ServerFeatures    []string `json:"serverFeatures"`
	// Secrets: null keeps the stored value, "" clears it.
	DomainPassword *string `json:"domainPassword"`
	AdminPassword  *string `json:"adminPassword"`
	ProductKey     *string `json:"productKey"`
	// AutopilotHandover (Intune part 3): null keeps the stored value.
	AutopilotHandover *bool `json:"autopilotHandover"`
}

func (s *Server) handleSaveOSDProfile(w http.ResponseWriter, r *http.Request) {
	var cur store.OSDProfile
	if r.PathValue("id") != "" {
		id, ok := pathID(r)
		if !ok {
			apiError(w, http.StatusNotFound, "not_found")
			return
		}
		var err error
		if cur, err = s.st.OSDProfileByID(r.Context(), id); err != nil {
			s.storeError(w, r, err)
			return
		}
	}
	var req osdProfileReq
	if !decode(w, r, &req) {
		return
	}
	p := store.OSDProfile{ID: cur.ID, Name: cleanText(req.Name, 120), Description: cleanText(req.Description, 1000),
		SourceID: req.SourceID, ImageIndex: req.ImageIndex, GroupID: req.GroupID, HostnameTemplate: cleanText(req.HostnameTemplate, 60),
		UILanguage: strings.TrimSpace(req.UILanguage), UserLocale: strings.TrimSpace(req.UserLocale), InputLocale: strings.TrimSpace(req.InputLocale),
		TimeZone: strings.TrimSpace(req.TimeZone), JoinType: req.JoinType, Workgroup: strings.TrimSpace(req.Workgroup),
		Domain: strings.TrimSpace(req.Domain), DomainOU: cleanText(req.DomainOU, 500), DomainUser: cleanText(req.DomainUser, 200),
		AdminUser: strings.TrimSpace(req.AdminUser), AdminPasswordMode: req.AdminPasswordMode, Organization: cleanText(req.Organization, 120),
		DriverIDs: req.DriverIDs, InWizard: req.InWizard, ServerFeatures: []string{},
		DomainPasswordEnc: cur.DomainPasswordEnc, AdminPasswordEnc: cur.AdminPasswordEnc, ProductKeyEnc: cur.ProductKeyEnc}
	for _, f := range req.ServerFeatures {
		if f = strings.TrimSpace(f); f != "" {
			if !agentproto.ValidFeatureName(f) {
				apiError(w, http.StatusBadRequest, "invalid_feature")
				return
			}
			if !slices.ContainsFunc(p.ServerFeatures, func(x string) bool { return strings.EqualFold(x, f) }) {
				p.ServerFeatures = append(p.ServerFeatures, f)
			}
		}
	}
	if len(p.ServerFeatures) > agentproto.MaxActionFeatures {
		apiError(w, http.StatusBadRequest, "invalid_feature")
		return
	}
	seal := func(v *string, dst *string, check func(string) bool) bool {
		if v == nil {
			return true
		}
		val := strings.TrimSpace(*v)
		if val == "" {
			*dst = ""
			return true
		}
		if check != nil && !check(val) {
			return false
		}
		enc, err := s.box.Seal(val)
		if err != nil {
			return false
		}
		*dst = enc
		return true
	}
	if !seal(req.DomainPassword, &p.DomainPasswordEnc, nil) || !seal(req.AdminPassword, &p.AdminPasswordEnc, nil) {
		apiError(w, http.StatusBadRequest, "invalid_password")
		return
	}
	if req.ProductKey != nil {
		v := strings.ToUpper(strings.TrimSpace(*req.ProductKey))
		req.ProductKey = &v
	}
	if !seal(req.ProductKey, &p.ProductKeyEnc, osdeploy.ValidProductKey) {
		apiError(w, http.StatusBadRequest, "invalid_product_key")
		return
	}
	if code := s.validateOSDProfile(r.Context(), r, &p); code != "" {
		apiError(w, http.StatusBadRequest, code)
		return
	}
	handover := cur.AutopilotHandover
	if req.AutopilotHandover != nil {
		handover = *req.AutopilotHandover
	}
	if handover && p.JoinType == "domain" {
		// Autopilot joins the PC to Entra in OOBE.
		apiError(w, http.StatusBadRequest, "invalid_join_type")
		return
	}
	saved, err := s.st.SaveOSDProfile(r.Context(), p)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			apiError(w, http.StatusConflict, "name_taken")
			return
		}
		s.storeError(w, r, err)
		return
	}
	if handover != saved.AutopilotHandover {
		if err := s.st.SetOSDProfileAutopilotHandover(r.Context(), saved.ID, handover); err != nil {
			s.storeError(w, r, err)
			return
		}
		saved.AutopilotHandover = handover
	}
	action := "osdeploy.profile_update"
	if cur.ID == 0 {
		action = "osdeploy.profile_create"
	}
	s.audit(r, action, saved.Name, true, map[string]any{"id": saved.ID, "join": saved.JoinType, "domain": saved.Domain,
		"autopilotHandover": saved.AutopilotHandover})
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) validateOSDProfile(ctx context.Context, r *http.Request, p *store.OSDProfile) string {
	if p.Name == "" {
		return "name_required"
	}
	src, err := s.st.OSDSourceByID(ctx, p.SourceID)
	if err != nil || src.State != "ready" {
		return "invalid_source"
	}
	found := false
	for _, e := range src.Editions {
		found = found || e.Index == p.ImageIndex
	}
	if !found {
		return "invalid_edition"
	}
	if p.GroupID != nil {
		g, err := s.st.GroupByID(ctx, *p.GroupID)
		if err != nil || !s.scope(r).Allows(*p.GroupID) {
			return "invalid_group"
		}
		if g.Dynamic { // deployed devices enroll into it: a static group
			return "group_is_dynamic"
		}
	}
	if p.HostnameTemplate != "" && osdeploy.ExpandHostname(p.HostnameTemplate, osdproto.Hardware{Serial: "ABC123", MACs: []string{"00:11:22:33:44:55"}, Model: "X"}) == "" {
		return "invalid_hostname_template"
	}
	if p.UILanguage == "" {
		p.UILanguage = "en-US"
	}
	if p.UserLocale == "" {
		p.UserLocale = p.UILanguage
	}
	if p.InputLocale == "" {
		p.InputLocale = "0409:00020409"
	}
	if p.TimeZone == "" {
		p.TimeZone = "W. Europe Standard Time"
	}
	if p.AdminUser == "" {
		p.AdminUser = "fwadmin"
	}
	switch {
	case !osdeploy.ValidLocale(p.UILanguage) || !osdeploy.ValidLocale(p.UserLocale):
		return "invalid_locale"
	case !osdeploy.ValidInputLocale(p.InputLocale):
		return "invalid_keyboard"
	case !osdeploy.ValidTimeZone(p.TimeZone):
		return "invalid_time_zone"
	case !osdeploy.ValidLocalUser(p.AdminUser):
		return "invalid_admin_user"
	case p.AdminPasswordMode != "random" && p.AdminPasswordMode != "fixed":
		return "invalid_password_mode"
	case p.AdminPasswordMode == "fixed" && p.AdminPasswordEnc == "":
		return "admin_password_required"
	}
	switch p.JoinType {
	case "workgroup":
		if p.Workgroup == "" {
			p.Workgroup = "WORKGROUP"
		}
		if !osdeploy.ValidDomain(p.Workgroup) {
			return "invalid_workgroup"
		}
		p.Domain, p.DomainOU, p.DomainUser, p.DomainPasswordEnc = "", "", "", ""
	case "domain":
		if !osdeploy.ValidDomain(p.Domain) {
			return "invalid_domain"
		}
		if p.DomainUser == "" || p.DomainPasswordEnc == "" {
			return "domain_credentials_required"
		}
	default:
		return "invalid_join_type"
	}
	if p.DriverIDs == nil {
		p.DriverIDs = []int64{}
	}
	if len(p.DriverIDs) > 0 {
		ds, err := s.st.OSDDriversByIDs(ctx, p.DriverIDs)
		if err != nil || len(ds) != len(uniqueIDs(p.DriverIDs)) {
			return "invalid_driver"
		}
		p.DriverIDs = uniqueIDs(p.DriverIDs)
	}
	return ""
}

func uniqueIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) handleDeleteOSDProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	p, err := s.st.OSDProfileByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if err := s.st.DeleteOSDProfile(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.profile_delete", p.Name, true, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

// ---- boot media ----

func (s *Server) handleListOSDMedia(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListOSDMedia(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type osdMediaReq struct {
	Name        string `json:"name"`
	SourceID    int64  `json:"sourceId"`
	ServerURL   string `json:"serverUrl"`
	AutoApprove bool   `json:"autoApprove"`
	Wizard      bool   `json:"wizard"`
	// TrustRegistrations: registered machines start without approval. A
	// pointer so an older client that omits it keeps the default (true).
	TrustRegistrations *bool   `json:"trustRegistrations"`
	AllowShell         bool    `json:"allowShell"`
	CAPEM              string  `json:"caPem"`
	DriverIDs          []int64 `json:"driverIds"`
	ExpiresInDays      int     `json:"expiresInDays"` // 0: never
}

const osdKeyPrefix = "fwb_"

func (s *Server) handleCreateOSDMedia(w http.ResponseWriter, r *http.Request) {
	var req osdMediaReq
	if !decode(w, r, &req) {
		return
	}
	m := store.OSDMedia{Name: cleanText(req.Name, 120), AutoApprove: req.AutoApprove, Wizard: req.Wizard,
		CAPEM: strings.TrimSpace(req.CAPEM), DriverIDs: uniqueIDs(req.DriverIDs), TrustRegs: req.TrustRegistrations == nil || *req.TrustRegistrations,
		AllowShell: req.AllowShell}
	// A boot key reaches every profile, so only users without a group
	// restriction make media.
	if !s.scope(r).All {
		apiError(w, http.StatusForbidden, "forbidden")
		return
	}
	if m.Name == "" {
		apiError(w, http.StatusBadRequest, "name_required")
		return
	}
	src, err := s.st.OSDSourceByID(r.Context(), req.SourceID)
	if err != nil || src.State != "ready" {
		apiError(w, http.StatusBadRequest, "invalid_source")
		return
	}
	m.SourceID = &src.ID
	m.ServerURL = strings.TrimRight(strings.TrimSpace(req.ServerURL), "/")
	if m.ServerURL == "" {
		m.ServerURL = s.baseURL(r)
	}
	if u, err := url.Parse(m.ServerURL); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || !safeArg.MatchString(m.ServerURL) ||
		strings.ContainsAny(m.ServerURL, "&%") || u.RawQuery != "" || u.Fragment != "" {
		apiError(w, http.StatusBadRequest, "invalid_server_url")
		return
	}
	if code := s.checkOSDMediaDrivers(r.Context(), m.DriverIDs); code != "" {
		apiError(w, http.StatusBadRequest, code)
		return
	}
	if m.CAPEM != "" && !validPEMCerts(m.CAPEM) {
		apiError(w, http.StatusBadRequest, "invalid_ca")
		return
	}
	if req.ExpiresInDays > 0 {
		exp := s.now().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		m.ExpiresAt = &exp
	}
	key := osdKeyPrefix + newToken()
	m.KeyPrefix = key[:len(osdKeyPrefix)+6]
	if m.KeyEnc, err = s.box.Seal(key); err != nil {
		s.internalError(w, r, err)
		return
	}
	u, _ := currentUser(r)
	m.CreatedBy = u.Username
	m, err = s.st.CreateOSDMedia(r.Context(), m, key)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.media_create", m.Name, true, map[string]any{"id": m.ID, "autoApprove": m.AutoApprove, "server": m.ServerURL})
	s.buildOSDMediaSoon(m.ID)
	writeJSON(w, http.StatusAccepted, m)
}

func (s *Server) checkOSDMediaDrivers(ctx context.Context, ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	ds, err := s.st.OSDDriversByIDs(ctx, ids)
	if err != nil || len(ds) != len(ids) {
		return "invalid_driver"
	}
	for _, d := range ds {
		if d.Usage != "pe" {
			return "invalid_driver"
		}
	}
	return ""
}

func (s *Server) handleUpdateOSDMedia(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	cur, err := s.st.OSDMediaByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	var req osdMediaReq
	if !decode(w, r, &req) {
		return
	}
	name := cleanText(req.Name, 120)
	if name == "" {
		apiError(w, http.StatusBadRequest, "name_required")
		return
	}
	exp := cur.ExpiresAt
	if req.ExpiresInDays > 0 {
		e := s.now().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		exp = &e
	} else if req.ExpiresInDays < 0 {
		exp = nil
	}
	trust := cur.TrustRegs
	if req.TrustRegistrations != nil {
		trust = *req.TrustRegistrations
	}
	if err := s.st.UpdateOSDMedia(r.Context(), id, name, req.AutoApprove, req.Wizard, trust, exp); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.media_update", name, true, map[string]any{"id": id, "autoApprove": req.AutoApprove, "wizard": req.Wizard})
	m, _ := s.st.OSDMediaByID(r.Context(), id)
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleRebuildOSDMedia(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	m, err := s.st.OSDMediaByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if m.RevokedAt != nil {
		apiError(w, http.StatusConflict, "media_revoked")
		return
	}
	if err := s.st.SetOSDMediaBuilding(r.Context(), id); err != nil {
		apiError(w, http.StatusConflict, "media_busy")
		return
	}
	s.audit(r, "osdeploy.media_rebuild", m.Name, true, map[string]any{"id": id})
	s.buildOSDMediaSoon(id)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleRevokeOSDMedia(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	m, err := s.st.OSDMediaByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if err := s.st.RevokeOSDMedia(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.removeOSDMediaFiles(id)
	s.audit(r, "osdeploy.media_revoke", m.Name, true, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteOSDMedia(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	m, err := s.st.OSDMediaByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if m.State == "building" {
		apiError(w, http.StatusConflict, "media_busy")
		return
	}
	if err := s.st.DeleteOSDMedia(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.removeOSDMediaFiles(id)
	s.audit(r, "osdeploy.media_delete", m.Name, true, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) osdMediaFile(id int64, format string) string {
	return s.osdDir("media", fmt.Sprintf("%d.%s", id, format))
}

func (s *Server) removeOSDMediaFiles(id int64) {
	os.Remove(s.osdMediaFile(id, "iso"))
	os.Remove(s.osdMediaFile(id, "zip"))
}

func (s *Server) handleDownloadOSDMedia(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if !s.scope(r).All {
		apiError(w, http.StatusForbidden, "forbidden")
		return
	}
	format := r.URL.Query().Get("format")
	if format != "zip" {
		format = "iso"
	}
	m, err := s.st.OSDMediaByID(r.Context(), id)
	if err != nil || m.State != "ready" || !m.Usable(s.now()) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	f, err := os.Open(s.osdMediaFile(id, format))
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.media_download", m.Name, true, map[string]any{"id": id, "format": format})
	name := "fleetwarden-boot-" + strings.Trim(nonFileChars.ReplaceAllString(strings.ToLower(m.Name), "-"), "-") + "." + format
	ctype := "application/x-iso9660-image"
	if format == "zip" {
		ctype = "application/zip"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

var nonFileChars = regexp.MustCompile(`[^a-z0-9]+`)

// buildOSDMediaSoon builds a medium in the background.
func (s *Server) buildOSDMediaSoon(id int64) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.osd.jobMu.Lock()
		defer s.osd.jobMu.Unlock()
		ctx := context.WithoutCancel(s.bgCtx)
		size, sum, err := s.buildOSDMedia(s.bgCtx, id)
		state, msg := "ready", ""
		if err != nil {
			state, msg = "failed", lastLine(err.Error())
			s.log.Warn("os deployment: build a boot medium", "media", id, "err", err)
		}
		if err := s.st.FinishOSDMedia(ctx, id, state, msg, size, sum); err != nil {
			s.log.Warn("os deployment: store the build", "err", err)
		}
	}()
}

func (s *Server) buildOSDMedia(ctx context.Context, id int64) (int64, string, error) {
	m, err := s.st.OSDMediaByID(ctx, id)
	if err != nil {
		return 0, "", err
	}
	if m.SourceID == nil {
		return 0, "", errors.New("the Windows source of this medium was deleted")
	}
	if missing := s.osdTools().Missing(); len(missing) > 0 {
		return 0, "", fmt.Errorf("install these packages on the server: %s", strings.Join(missing, ", "))
	}
	key, err := s.box.Open(m.KeyEnc)
	if err != nil {
		return 0, "", err
	}
	b := s.loadBranding(ctx)
	cfg, _ := json.MarshalIndent(osdproto.Config{Server: m.ServerURL, BootKey: key, MediaID: m.ID, Name: m.Name, CAPEM: m.CAPEM,
		Accent: b.PrimaryColor, ProductName: b.ProductName, AllowShell: m.AllowShell}, "", "  ")
	drivers, err := s.st.OSDDriversByIDs(ctx, m.DriverIDs)
	if err != nil {
		return 0, "", err
	}
	in := osdeploy.MediaInput{
		SourceDir: s.osdDir("sources", strconv.FormatInt(*m.SourceID, 10)),
		Client:    s.osdClientPath(),
		Config:    cfg,
		WorkDir:   s.osdDir("work", strconv.FormatInt(id, 10)),
		ISO:       s.osdMediaFile(id, "iso") + ".tmp",
		ZIP:       s.osdMediaFile(id, "zip") + ".tmp",
	}
	for _, d := range drivers {
		in.Drivers = append(in.Drivers, osdeploy.DriverPackage{ID: d.ID, FileName: d.FileName, Path: filepath.Join(s.osdDriversDir(), d.SHA256)})
	}
	os.RemoveAll(in.WorkDir)
	if err := os.MkdirAll(s.osdDir("media"), 0o750); err != nil {
		return 0, "", err
	}
	defer os.Remove(in.ISO)
	defer os.Remove(in.ZIP)
	if err := s.osdTools().BuildMedia(ctx, in); err != nil {
		return 0, "", err
	}
	sum, err := osdeploy.FileSHA256(in.ISO)
	if err != nil {
		return 0, "", err
	}
	fi, err := os.Stat(in.ISO)
	if err != nil {
		return 0, "", err
	}
	if err := os.Rename(in.ISO, s.osdMediaFile(id, "iso")); err != nil {
		return 0, "", err
	}
	if err := os.Rename(in.ZIP, s.osdMediaFile(id, "zip")); err != nil {
		return 0, "", err
	}
	return fi.Size(), sum, nil
}

// ---- registrations ----

func (s *Server) handleListOSDRegistrations(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListOSDRegistrations(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type osdRegReq struct {
	MAC       string  `json:"mac"`
	Serial    string  `json:"serial"`
	UUID      string  `json:"uuid"`
	Hostname  string  `json:"hostname"`
	ProfileID int64   `json:"profileId"`
	GroupID   *int64  `json:"groupId"`
	DriverIDs []int64 `json:"driverIds"`
	Notes     string  `json:"notes"`
	Once      bool    `json:"once"`
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// registration checks a request; profile is its profile.
func (s *Server) osdRegistration(ctx context.Context, r *http.Request, req osdRegReq) (store.OSDRegistration, string) {
	reg := store.OSDRegistration{Serial: cleanText(osdproto.NormalizeSerial(req.Serial), 100), Hostname: strings.ToUpper(strings.TrimSpace(req.Hostname)),
		ProfileID: req.ProfileID, GroupID: req.GroupID, DriverIDs: uniqueIDs(req.DriverIDs), Notes: cleanText(req.Notes, 1000), Once: req.Once}
	if strings.TrimSpace(req.MAC) != "" {
		if reg.MAC = osdproto.NormalizeMAC(req.MAC); reg.MAC == "" {
			return reg, "invalid_mac"
		}
	}
	if strings.TrimSpace(req.UUID) != "" {
		if reg.UUID = osdproto.NormalizeUUID(req.UUID); !uuidRe.MatchString(reg.UUID) {
			return reg, "invalid_uuid"
		}
	}
	if reg.MAC == "" && reg.Serial == "" && reg.UUID == "" {
		return reg, "identifier_required"
	}
	if !osdproto.ValidHostname(reg.Hostname) {
		return reg, "invalid_hostname"
	}
	p, err := s.st.OSDProfileByID(ctx, reg.ProfileID)
	sc := s.scope(r)
	// The profile carries secrets (domain join, administrator password), so
	// a technician may only use profiles of the groups they manage.
	if err != nil || (!sc.All && (p.GroupID == nil || !sc.Allows(*p.GroupID))) {
		return reg, "invalid_profile"
	}
	group := p.GroupID
	if reg.GroupID != nil {
		g, err := s.st.GroupByID(ctx, *reg.GroupID)
		if err != nil {
			return reg, "invalid_group"
		}
		if g.Dynamic {
			return reg, "group_is_dynamic"
		}
		group = reg.GroupID
	}
	if group == nil && !sc.All {
		return reg, "group_required"
	}
	if group != nil && !sc.Allows(*group) {
		return reg, "invalid_group"
	}
	if len(reg.DriverIDs) > 0 {
		ds, err := s.st.OSDDriversByIDs(ctx, reg.DriverIDs)
		if err != nil || len(ds) != len(reg.DriverIDs) {
			return reg, "invalid_driver"
		}
	}
	return reg, ""
}

// osdRegInScope checks that a user may change a registration.
func (s *Server) osdRegInScope(r *http.Request, reg store.OSDRegistration) bool {
	sc := s.scope(r)
	if sc.All {
		return true
	}
	if reg.GroupID != nil {
		return sc.Allows(*reg.GroupID)
	}
	p, err := s.st.OSDProfileByID(r.Context(), reg.ProfileID)
	return err == nil && p.GroupID != nil && sc.Allows(*p.GroupID)
}

func (s *Server) handleSaveOSDRegistration(w http.ResponseWriter, r *http.Request) {
	var id int64
	if r.PathValue("id") != "" {
		var ok bool
		if id, ok = pathID(r); !ok {
			apiError(w, http.StatusNotFound, "not_found")
			return
		}
		cur, err := s.st.OSDRegistrationByID(r.Context(), id)
		if err != nil || !s.osdRegInScope(r, cur) {
			apiError(w, http.StatusNotFound, "not_found")
			return
		}
	}
	var req osdRegReq
	if !decode(w, r, &req) {
		return
	}
	reg, code := s.osdRegistration(r.Context(), r, req)
	if code != "" {
		apiError(w, http.StatusBadRequest, code)
		return
	}
	reg.ID = id
	u, _ := currentUser(r)
	reg.CreatedBy = u.Username
	saved, err := s.st.SaveOSDRegistration(r.Context(), reg)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			apiError(w, http.StatusConflict, "already_registered")
			return
		}
		s.storeError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.registration_save", saved.Hostname, true, map[string]any{"id": saved.ID, "mac": saved.MAC, "serial": saved.Serial, "profile": saved.ProfileName})
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteOSDRegistration(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	reg, err := s.st.OSDRegistrationByID(r.Context(), id)
	if err != nil || !s.osdRegInScope(r, reg) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.st.DeleteOSDRegistration(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.registration_delete", reg.Hostname, true, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

// handleImportOSDRegistrations reads a CSV with the columns hostname, mac,
// serial, uuid, profile and group (header row required; profile and group by
// name). It answers the rows it could not import.
func (s *Server) handleImportOSDRegistrations(w http.ResponseWriter, r *http.Request) {
	rd := csv.NewReader(io.LimitReader(r.Body, 2<<20))
	rd.FieldsPerRecord = -1
	rd.TrimLeadingSpace = true
	rows, err := rd.ReadAll()
	if err != nil || len(rows) < 2 {
		apiError(w, http.StatusBadRequest, "invalid_csv")
		return
	}
	if len(rows) > 5001 {
		apiError(w, http.StatusBadRequest, "too_many_rows")
		return
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))] = i
	}
	if _, ok := col["hostname"]; !ok {
		apiError(w, http.StatusBadRequest, "invalid_csv")
		return
	}
	get := func(row []string, name string) string {
		if i, ok := col[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	profiles, err := s.st.ListOSDProfiles(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	groups, err := s.st.ListGroups(r.Context(), store.Scope{All: true})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type rowErr struct {
		Row   int    `json:"row"`
		Error string `json:"error"`
	}
	errs := []rowErr{}
	imported := 0
	u, _ := currentUser(r)
	for i, row := range rows[1:] {
		req := osdRegReq{Hostname: get(row, "hostname"), MAC: get(row, "mac"), Serial: get(row, "serial"), UUID: get(row, "uuid"), Notes: get(row, "notes")}
		pname := get(row, "profile")
		for _, p := range profiles {
			if strings.EqualFold(p.Name, pname) {
				req.ProfileID = p.ID
			}
		}
		if gname := get(row, "group"); gname != "" {
			for _, g := range groups {
				if strings.EqualFold(g.Name, gname) {
					id := g.ID
					req.GroupID = &id
				}
			}
			if req.GroupID == nil {
				errs = append(errs, rowErr{Row: i + 2, Error: "invalid_group"})
				continue
			}
		}
		reg, code := s.osdRegistration(r.Context(), r, req)
		if code == "" {
			reg.CreatedBy = u.Username
			if _, err := s.st.SaveOSDRegistration(r.Context(), reg); err != nil {
				code = "already_registered"
				if !errors.Is(err, store.ErrConflict) {
					code = "error"
				}
			}
		}
		if code != "" {
			errs = append(errs, rowErr{Row: i + 2, Error: code})
			continue
		}
		imported++
	}
	s.audit(r, "osdeploy.registration_import", "", true, map[string]any{"imported": imported, "failed": len(errs)})
	writeJSON(w, http.StatusOK, map[string]any{"imported": imported, "errors": errs})
}

// ---- deployments ----

func (s *Server) handleListOSDDeployments(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListOSDDeployments(r.Context(), store.OSDDeploymentQuery{Active: r.URL.Query().Get("active") == "1", Scope: s.scope(r)})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// osdDeploymentInScope loads a deployment the user may see.
func (s *Server) osdDeploymentInScope(w http.ResponseWriter, r *http.Request) (store.OSDDeployment, bool) {
	d, err := s.st.OSDDeploymentByID(r.Context(), r.PathValue("id"))
	if err != nil || (d.GroupID != nil && !s.scope(r).Allows(*d.GroupID)) {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return d, false
		}
		apiError(w, http.StatusNotFound, "not_found")
		return d, false
	}
	return d, true
}

func (s *Server) handleGetOSDDeployment(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.osdDeploymentInScope(w, r); ok {
		writeJSON(w, http.StatusOK, d)
	}
}

type osdApproveReq struct {
	Hostname  string `json:"hostname"`
	ProfileID int64  `json:"profileId"`
	GroupID   *int64 `json:"groupId"`
	Disk      *int   `json:"disk"`
}

// handleApproveOSDDeployment lets a technician pick (or confirm) what the
// machine gets and starts the install.
func (s *Server) handleApproveOSDDeployment(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdDeploymentInScope(w, r)
	if !ok {
		return
	}
	if d.State != osdproto.StateWizard && d.State != osdproto.StatePending {
		apiError(w, http.StatusConflict, "not_waiting")
		return
	}
	var mig *store.OSDMigration
	if d.RegistrationID != nil {
		if m, err := s.st.OpenOSDMigrationForRegistration(r.Context(), *d.RegistrationID); err == nil {
			if m.State != store.MigCaptured {
				apiError(w, http.StatusConflict, "migration_pending")
				return
			}
			mig = &m
		}
	}
	var req osdApproveReq
	if !decode(w, r, &req) {
		return
	}
	hostname := strings.ToUpper(strings.TrimSpace(req.Hostname))
	if !osdproto.ValidHostname(hostname) {
		apiError(w, http.StatusBadRequest, "invalid_hostname")
		return
	}
	p, err := s.st.OSDProfileByID(r.Context(), req.ProfileID)
	if sc := s.scope(r); err != nil || (!sc.All && (p.GroupID == nil || !sc.Allows(*p.GroupID))) {
		apiError(w, http.StatusBadRequest, "invalid_profile")
		return
	}
	group := p.GroupID
	if req.GroupID != nil {
		group = req.GroupID
	}
	if group == nil {
		apiError(w, http.StatusBadRequest, "group_required")
		return
	}
	if g, err := s.st.GroupByID(r.Context(), *group); err != nil || !s.scope(r).Allows(*group) {
		apiError(w, http.StatusBadRequest, "invalid_group")
		return
	} else if g.Dynamic {
		apiError(w, http.StatusBadRequest, "group_is_dynamic")
		return
	}
	d.Disk = -1
	if req.Disk != nil {
		if !diskKnown(d.Hardware, *req.Disk) {
			apiError(w, http.StatusBadRequest, "invalid_disk")
			return
		}
		d.Disk = *req.Disk
	}
	u, _ := currentUser(r)
	d.Hostname, d.ProfileID, d.ProfileName, d.GroupID = hostname, &p.ID, p.Name, group
	d.State, d.Message, d.ApprovedBy = osdproto.StateApproved, "", u.Username
	if err := s.st.SetOSDChoice(r.Context(), d, []string{osdproto.StateWizard, osdproto.StatePending}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusConflict, "not_waiting")
			return
		}
		s.internalError(w, r, err)
		return
	}
	if mig != nil {
		_ = s.st.LinkOSDMigrationDeployment(r.Context(), mig.ID, d.ID)
	}
	s.audit(r, "osdeploy.approve", hostname, true, map[string]any{"deployment": d.ID, "profile": p.Name, "group": *group, "serial": d.Serial})
	d, _ = s.st.OSDDeploymentByID(r.Context(), d.ID)
	writeJSON(w, http.StatusOK, d)
}

func diskKnown(hw osdproto.Hardware, n int) bool {
	if n == -1 {
		return true
	}
	for _, d := range hw.Disks {
		if d.Number == n {
			return true
		}
	}
	return false
}

func (s *Server) handleRejectOSDDeployment(w http.ResponseWriter, r *http.Request) {
	s.endOSDDeployment(w, r, osdproto.StateRejected, []string{osdproto.StateWizard, osdproto.StatePending}, "osdeploy.reject")
}

func (s *Server) handleCancelOSDDeployment(w http.ResponseWriter, r *http.Request) {
	s.endOSDDeployment(w, r, osdproto.StateCanceled, []string{osdproto.StateWizard, osdproto.StatePending, osdproto.StateApproved,
		osdproto.StateInstalling, osdproto.StateRebooting}, "osdeploy.cancel")
}

func (s *Server) endOSDDeployment(w http.ResponseWriter, r *http.Request, state string, from []string, action string) {
	d, ok := s.osdDeploymentInScope(w, r)
	if !ok {
		return
	}
	u, _ := currentUser(r)
	if err := s.st.SetOSDState(r.Context(), d.ID, state, "by "+u.Username, from); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusConflict, "not_active")
			return
		}
		s.internalError(w, r, err)
		return
	}
	if d.TokenID != nil {
		_ = s.st.RevokeToken(r.Context(), *d.TokenID)
	}
	s.audit(r, action, d.Hostname, true, map[string]any{"deployment": d.ID, "serial": d.Serial})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteOSDDeployment(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdDeploymentInScope(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteOSDDeployment(r.Context(), d.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusConflict, "still_active")
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRegisterFromOSDDeployment turns a machine that booted into a
// registration, so the next boot installs unattended.
func (s *Server) handleRegisterFromOSDDeployment(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdDeploymentInScope(w, r)
	if !ok {
		return
	}
	var req osdRegReq
	if !decode(w, r, &req) {
		return
	}
	req.MAC, req.Serial, req.UUID = d.MAC, d.Serial, d.UUID
	reg, code := s.osdRegistration(r.Context(), r, req)
	if code != "" {
		apiError(w, http.StatusBadRequest, code)
		return
	}
	u, _ := currentUser(r)
	reg.CreatedBy = u.Username
	saved, err := s.st.SaveOSDRegistration(r.Context(), reg)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			apiError(w, http.StatusConflict, "already_registered")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.registration_save", saved.Hostname, true, map[string]any{"id": saved.ID, "fromDeployment": d.ID})
	writeJSON(w, http.StatusOK, saved)
}

// handleOSDPassword shows the local administrator password of an installed
// machine (random per machine). Like BitLocker keys, it needs security.keys.
func (s *Server) handleOSDPassword(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdDeploymentInScope(w, r)
	if !ok {
		return
	}
	if d.AdminPasswordEnc == "" {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	pw, err := s.box.Open(d.AdminPasswordEnc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "osdeploy.password_show", d.Hostname, true, map[string]any{"deployment": d.ID})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"user": d.AdminUser, "password": pw})
}

// ---- housekeeping ----

// osdHousekeeping ends stale deployments and removes abandoned uploads.
func (s *Server) osdHousekeeping(ctx context.Context) {
	if n, err := s.st.ExpireOSDDeployments(ctx, s.now()); err != nil {
		s.log.Warn("os deployment: expire deployments", "err", err)
	} else if n > 0 {
		s.log.Info("os deployment: deployments timed out", "count", n)
	}
	ents, _ := os.ReadDir(s.osdDir("uploads"))
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && s.now().Sub(fi.ModTime()) > osdUploadMaxAge {
			os.Remove(s.osdDir("uploads", e.Name()))
		}
	}
	s.osdMigrationHousekeeping(ctx)
}

// validPEMCerts reports whether v holds one or more PEM certificates and nothing else.
func validPEMCerts(v string) bool {
	rest := []byte(v)
	n := 0
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			return false
		}
		if _, err := x509.ParseCertificate(b.Bytes); err != nil {
			return false
		}
		n++
	}
	return n > 0 && len(strings.TrimSpace(string(rest))) == 0 && len(v) < 64<<10
}

func randIntn(n int) int {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return int(v % uint64(n))
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
