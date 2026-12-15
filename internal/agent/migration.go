package agent

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Profile migration (OS deployment): the agent on the old Windows copies a
// user profile to the server, the agent on the new Windows puts it back. See
// docs/dev/osd-migration-contract.md and internal/agentproto/migration.go.
//
// Size and SHA-256 that a capture reports are of the bytes it posts: the
// zstd-compressed tar stream exactly as the server receives and serves it.
// The restore checks the same hash over the bytes it downloads.
//
// This file holds the platform-neutral part (job bookkeeping, the walk and
// the tar/zstd stream, upload and download); migration_windows.go has the
// Windows parts (profiles, shadow copy, accounts, CreateProfile, owner).

const (
	migrationStatusEvery = 5 * time.Second
	migrationWaitEvery   = 2 * time.Minute
	// migrationDoneKeep is how many finished jobs the agent remembers to
	// answer a re-sent capture or restore.
	migrationDoneKeep = 50
)

// Windows file attributes the stream carries and the restore uses.
const (
	attrReadOnly          = 0x1
	attrHidden            = 0x2
	attrSystem            = 0x4
	attrArchive           = 0x20
	attrNormal            = 0x80
	attrOffline           = 0x1000
	attrNotContentIndexed = 0x2000
	attrReparsePoint      = 0x400
	attrRecallOnOpen      = 0x40000
	attrRecallOnAccess    = 0x400000
	// attrRestorable are the attributes the restore sets again.
	attrRestorable = attrReadOnly | attrHidden | attrSystem | attrArchive | attrNotContentIndexed
	attrCloud      = attrOffline | attrRecallOnOpen | attrRecallOnAccess
)

// paxAttr is the PAX record with the Windows attributes.
const paxAttr = "FW.attr"

// migrationPlatform is what differs per operating system. Tests replace it.
type migrationPlatform interface {
	Profiles(ctx context.Context) ([]agentproto.MigrationProfile, error)
	// Snapshot makes a shadow copy of the volume with the profile and
	// returns the profile folder inside it and a function that removes it.
	Snapshot(ctx context.Context, profilePath string) (root string, cleanup func(), err error)
	// PrepareRestore checks whether the restore can start. A reason means
	// wait and ask again later; an error fails the restore.
	PrepareRestore(ctx context.Context, r agentproto.MigrationRestore) (target restoreTarget, reason string, err error)
	// FinishRestore makes the user owner of what was restored (best effort).
	FinishRestore(ctx context.Context, t restoreTarget) error
}

// restoreTarget is where a restore writes.
type restoreTarget struct {
	Path    string // profile folder
	SID     string // the account's SID on this machine
	SameSID bool   // the account kept its SID: hive files return too
}

type migrationKey struct {
	phase string
	id    int64
}

type migrationJob struct {
	cancel context.CancelFunc
	last   agentproto.MigrationStatus
}

type migrationState struct {
	// out carries status messages to the current session.
	out    securityState
	mu     sync.Mutex
	jobs   map[migrationKey]*migrationJob
	done   map[migrationKey]agentproto.MigrationStatus // final status of finished jobs
	unsent map[migrationKey]bool                       // finals the server did not get yet
	loaded bool                                        // done read from disk
	// platform and wait are set by tests.
	platform migrationPlatform
	wait     time.Duration
}

func (a *Agent) migrationOS() migrationPlatform {
	if p := a.migration.platform; p != nil {
		return p
	}
	return platformMigration()
}

func (a *Agent) migrationWait() time.Duration {
	if a.migration.wait > 0 {
		return a.migration.wait
	}
	return migrationWaitEvery
}

func isFinalMigration(state string) bool {
	return state == agentproto.MigrationCompleted || state == agentproto.MigrationFailed || state == agentproto.MigrationCanceled
}

// attachMigration connects a new session and sends it the state of running
// jobs and finals that did not reach the server.
func (a *Agent) attachMigration(send func(string, any) bool) int {
	s := &a.migration
	gen := s.out.attach(send)
	s.mu.Lock()
	var pending []agentproto.MigrationStatus
	var keys []migrationKey
	for _, j := range s.jobs {
		if j.last.Phase != "" {
			pending = append(pending, j.last)
		}
	}
	for k := range s.unsent {
		pending = append(pending, s.done[k])
		keys = append(keys, k)
	}
	s.mu.Unlock()
	for _, st := range pending {
		s.out.deliver(agentproto.TypeMigrationStatus, st)
	}
	s.mu.Lock()
	for _, k := range keys {
		delete(s.unsent, k)
	}
	s.mu.Unlock()
	return gen
}

// migrationStatus sends a status, remembers it for reconnects and keeps the
// final one of a job.
func (a *Agent) migrationStatus(st agentproto.MigrationStatus) {
	st.At = time.Now().UTC()
	s := &a.migration
	k := migrationKey{st.Phase, st.ID}
	final := isFinalMigration(st.State)
	s.mu.Lock()
	if final {
		a.loadMigrationDoneLocked()
		s.done[k] = st
		delete(s.jobs, k)
		a.saveMigrationDoneLocked()
	} else if j := s.jobs[k]; j != nil {
		j.last = st
	}
	s.mu.Unlock()
	ok := s.out.deliver(agentproto.TypeMigrationStatus, st)
	if final && !ok {
		s.mu.Lock()
		if s.unsent == nil {
			s.unsent = map[migrationKey]bool{}
		}
		s.unsent[k] = true
		s.mu.Unlock()
	}
}

func (a *Agent) migrationDonePath() string {
	return filepath.Join(a.stateDir(), "migrations.json")
}

// loadMigrationDoneLocked reads the finished jobs, so a restore that ended
// before an agent restart is not done twice.
func (a *Agent) loadMigrationDoneLocked() {
	s := &a.migration
	if s.loaded {
		return
	}
	s.loaded = true
	s.done = map[migrationKey]agentproto.MigrationStatus{}
	raw, err := os.ReadFile(a.migrationDonePath())
	if err != nil {
		return
	}
	var list []agentproto.MigrationStatus
	if json.Unmarshal(raw, &list) != nil {
		return
	}
	for _, st := range list {
		s.done[migrationKey{st.Phase, st.ID}] = st
	}
}

func (a *Agent) saveMigrationDoneLocked() {
	s := &a.migration
	list := make([]agentproto.MigrationStatus, 0, len(s.done))
	for _, st := range s.done {
		list = append(list, st)
	}
	slices.SortFunc(list, func(x, y agentproto.MigrationStatus) int { return y.At.Compare(x.At) })
	if len(list) > migrationDoneKeep {
		for _, st := range list[migrationDoneKeep:] {
			delete(s.done, migrationKey{st.Phase, st.ID})
		}
		list = list[:migrationDoneKeep]
	}
	raw, _ := json.Marshal(list)
	if err := os.MkdirAll(a.stateDir(), 0o700); err == nil {
		err = os.WriteFile(a.migrationDonePath(), raw, 0o600)
		if err != nil {
			a.Log.Warn("saving migration state", "err", err)
		}
	}
}

// startMigrationJob registers a job. It returns false when the job runs
// already, or when it completed before (then the final status goes out
// again). A failed or canceled job runs again: that is how the server asks
// for a new try.
func (a *Agent) startMigrationJob(k migrationKey) (context.Context, bool) {
	s := &a.migration
	s.mu.Lock()
	a.loadMigrationDoneLocked()
	if s.jobs == nil {
		s.jobs = map[migrationKey]*migrationJob{}
	}
	if j := s.jobs[k]; j != nil {
		last := j.last
		s.mu.Unlock()
		if last.Phase != "" {
			s.out.deliver(agentproto.TypeMigrationStatus, last)
		}
		return nil, false
	}
	if st, ok := s.done[k]; ok && st.State == agentproto.MigrationCompleted {
		s.mu.Unlock()
		s.out.deliver(agentproto.TypeMigrationStatus, st)
		return nil, false
	}
	ctx, cancel := context.WithCancel(a.runCtx())
	s.jobs[k] = &migrationJob{cancel: cancel}
	s.mu.Unlock()
	return ctx, true
}

// endMigrationJob sends the final status, or nothing when the agent stops
// (the server sends the job again after the restart).
func (a *Agent) endMigrationJob(ctx context.Context, k migrationKey, st agentproto.MigrationStatus) {
	if ctx.Err() != nil && st.State != agentproto.MigrationCompleted {
		if a.runCtx().Err() != nil {
			a.migration.mu.Lock()
			delete(a.migration.jobs, k)
			a.migration.mu.Unlock()
			return
		}
		st.State, st.Message = agentproto.MigrationCanceled, "canceled"
	}
	a.Log.Info("migration finished", "id", k.id, "phase", k.phase, "state", st.State, "message", st.Message)
	a.migrationStatus(st)
}

// handleMigrationCancel stops a capture or restore that runs or waits.
func (a *Agent) handleMigrationCancel(e *agentproto.Envelope) {
	var c agentproto.MigrationCancel
	if err := e.Decode(&c); err != nil || c.ID <= 0 {
		return
	}
	s := &a.migration
	s.mu.Lock()
	for k, j := range s.jobs {
		if k.id == c.ID {
			j.cancel()
		}
	}
	s.mu.Unlock()
}

// handleMigrationProfiles answers the profile list in the background.
func (a *Agent) handleMigrationProfiles(e *agentproto.Envelope, reply func(typ, id string, v any)) {
	if e.ID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.runCtx(), 2*time.Minute)
		defer cancel()
		list, err := a.migrationOS().Profiles(ctx)
		out := agentproto.MigrationProfileList{Profiles: list}
		if err != nil {
			out.Error = truncate(err.Error(), 500)
		}
		if out.Profiles == nil {
			out.Profiles = []agentproto.MigrationProfile{}
		}
		if len(out.Profiles) > agentproto.MaxMigrationProfiles {
			out.Profiles = out.Profiles[:agentproto.MaxMigrationProfiles]
		}
		reply(agentproto.TypeMigrationProfileList, e.ID, out)
	}()
}

// markMainProfile sets Main on the most recently used profile of a real user:
// not the built-in Administrator (RID 500), not the local administrator an
// OS deployment made (deployAdmins, by upper-case SID: the account carries
// agentproto.OSDAdminComment; "fwadmin", the default name, also when the
// comment is gone) and not the setup account defaultuser*.
func markMainProfile(list []agentproto.MigrationProfile, deployAdmins map[string]bool) {
	best := -1
	for i := range list {
		list[i].Main = false
		if !realUserProfile(list[i], deployAdmins) {
			continue
		}
		if best < 0 || newer(list[i].LastUsed, list[best].LastUsed) {
			best = i
		}
	}
	if best >= 0 {
		list[best].Main = true
	}
}

func newer(a, b *time.Time) bool {
	switch {
	case a == nil:
		return false
	case b == nil:
		return true
	}
	return a.After(*b)
}

func realUserProfile(p agentproto.MigrationProfile, deployAdmins map[string]bool) bool {
	if strings.HasSuffix(p.SID, "-500") || deployAdmins[strings.ToUpper(p.SID)] {
		return false
	}
	for _, n := range []string{accountPart(p.UserName), lastPathPart(p.Path)} {
		n = strings.ToLower(n)
		if n == "fwadmin" || strings.HasPrefix(n, "defaultuser") {
			return false
		}
	}
	return true
}

// accountPart is "user" of "DOMAIN\user".
func accountPart(name string) string {
	if i := strings.LastIndex(name, `\`); i >= 0 {
		return name[i+1:]
	}
	return name
}

func lastPathPart(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// ---- capture ----

func (a *Agent) handleMigrationCapture(e *agentproto.Envelope) {
	var c agentproto.MigrationCapture
	if err := e.Decode(&c); err != nil || c.ID <= 0 {
		return
	}
	k := migrationKey{agentproto.MigrationPhaseCapture, c.ID}
	ctx, ok := a.startMigrationJob(k)
	if !ok {
		return
	}
	go func() {
		st := a.runCapture(ctx, c)
		a.endMigrationJob(ctx, k, st)
	}()
}

// migProgress is shared by the stream writer, the uploader and the status
// ticker.
type migProgress struct {
	mu        sync.Mutex
	files     int
	filesDone int
	bytesDone int64
	skipped   map[string]int
	sent      atomic.Int64
}

func newMigProgress() *migProgress { return &migProgress{skipped: map[string]int{}} }

func (p *migProgress) skip(key string, n int) {
	if n <= 0 {
		return
	}
	p.mu.Lock()
	p.skipped[key] += n
	p.mu.Unlock()
}

func (p *migProgress) file(size int64) {
	p.mu.Lock()
	p.filesDone++
	p.bytesDone += size
	p.mu.Unlock()
}

// drop takes back a file that was counted as done and counts it as locked.
func (p *migProgress) drop(size int64) {
	p.mu.Lock()
	p.filesDone--
	p.bytesDone -= size
	p.skipped[agentproto.SkipLocked]++
	p.mu.Unlock()
}

// fill copies the progress into a status.
func (p *migProgress) fill(st *agentproto.MigrationStatus) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st.Files, st.FilesDone, st.BytesDone = p.files, p.filesDone, p.bytesDone
	if len(p.skipped) > 0 {
		st.Skipped = make(map[string]int, len(p.skipped))
		for k, v := range p.skipped {
			st.Skipped[k] = v
		}
	}
}

// runCapture copies the profile to the server and returns the final status.
func (a *Agent) runCapture(ctx context.Context, c agentproto.MigrationCapture) agentproto.MigrationStatus {
	base := agentproto.MigrationStatus{ID: c.ID, Phase: agentproto.MigrationPhaseCapture}
	fail := func(format string, args ...any) agentproto.MigrationStatus {
		st := base
		st.State, st.Message = agentproto.MigrationFailed, truncate(fmt.Sprintf(format, args...), 500)
		return st
	}
	for _, x := range c.Options.Excludes {
		if !agentproto.ValidExclude(x) {
			return fail("invalid exclude pattern %q", x)
		}
	}
	plat := a.migrationOS()
	pctx, pcancel := context.WithTimeout(ctx, 2*time.Minute)
	list, err := plat.Profiles(pctx)
	pcancel()
	if err != nil {
		return fail("listing the profiles: %v", err)
	}
	var prof *agentproto.MigrationProfile
	for i := range list {
		if (c.UserSID != "" && strings.EqualFold(list[i].SID, c.UserSID)) || (c.UserSID == "" && list[i].Main) {
			prof = &list[i]
			break
		}
	}
	if prof == nil {
		if c.UserSID == "" {
			return fail("no user profile found on this device")
		}
		return fail("no profile for %s on this device", c.UserSID)
	}
	base.UserSID, base.UserName, base.AccountType, base.WasAdmin = prof.SID, prof.UserName, prof.AccountType, prof.Admin
	running := base
	running.State = agentproto.MigrationRunning
	running.Message = "making a shadow copy"
	a.migrationStatus(running)

	root, cleanup, err := plat.Snapshot(ctx, prof.Path)
	live := false
	if err != nil {
		if ctx.Err() != nil {
			return fail("canceled")
		}
		a.Log.Warn("migration: no shadow copy, copying the live profile", "err", err)
		root, cleanup, live = prof.Path, func() {}, true
	}
	defer cleanup()

	limitGB := c.Options.LimitGB
	if limitGB <= 0 {
		limitGB = agentproto.DefaultMigrationLimitGB
	}
	limit := min(int64(limitGB)<<30, agentproto.MaxMigrationSize)
	prog := newMigProgress()
	var size int64
	var sum string
	var scanErr error
	// The walk and every file open run on one thread that holds
	// SeBackupPrivilege: files whose ACL leaves out SYSTEM are read too.
	err = withMigrationPrivileges(migrationCapturePrivileges, func() error {
		// A first walk only counts, so the progress has its total without
		// keeping the whole file list in memory; the second walk streams.
		files, err := countProfile(ctx, root, c.Options)
		if err != nil {
			scanErr = err
			return err
		}
		prog.mu.Lock()
		prog.files = files
		prog.mu.Unlock()
		running.Message = "copying"
		if live {
			running.Message = "copying (no shadow copy: files in use are skipped)"
		}
		stop := a.migrationTicker(ctx, func() agentproto.MigrationStatus {
			st := running
			prog.fill(&st)
			st.Size = prog.sent.Load()
			return st
		})
		defer stop()
		size, sum, err = a.captureStream(ctx, c.ID, root, c.Options, migrationOpener(root, live), limit, prog)
		return err
	})
	if err != nil {
		if ctx.Err() != nil {
			return fail("canceled")
		}
		if scanErr != nil {
			return fail("reading the profile: %v", err)
		}
		return fail("%v", err)
	}
	st := base
	st.State, st.Size, st.SHA256 = agentproto.MigrationCompleted, size, sum
	prog.fill(&st)
	if live {
		st.Message = "copied without a shadow copy"
	}
	return st
}

// migrationTicker sends the status that status() gives now and every few
// seconds, until the returned function is called.
func (a *Agent) migrationTicker(ctx context.Context, status func() agentproto.MigrationStatus) (stop func()) {
	tick := time.NewTicker(migrationStatusEvery)
	stopCh := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer tick.Stop()
		for {
			a.migrationStatus(status())
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return func() {
		close(stopCh)
		<-done
	}
}

// captureStream writes the tar/zstd stream of the profile and posts it to
// the server. It returns the size and SHA-256 of the posted bytes. The walk,
// the file reads and the tar writer run on the calling goroutine; the
// compression and the upload run beside it (migration_pipe.go).
func (a *Agent) captureStream(ctx context.Context, id int64, root string, opts agentproto.MigrationOptions,
	open func(string) (migFile, error), limit int64, prog *migProgress) (int64, string, error) {
	up := a.newMigUploader(ctx, migrationDataPath(id), limit, prog)
	zw, err := newParallelZstd(up, migWorkers())
	if err != nil {
		_, _, _ = up.Close(false)
		return 0, "", err
	}
	err = writeMigrationTar(ctx, root, opts, open, zw, prog, a.Log.Warn)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	size, sum, uerr := up.Close(err == nil)
	if err == nil {
		err = uerr
	}
	if err != nil {
		return size, "", err
	}
	return size, sum, nil
}

// migEntry is a file or folder found by the walk.
type migEntry struct {
	rel   string // forward slashes, relative to the profile folder
	dir   bool
	size  int64
	attrs uint32
	mtime time.Time
}

// migKind is what the walk does with a directory entry.
type migKind int

const (
	migKindSkip migKind = iota // link, junction, device: left out without counting
	migKindDir
	migKindFile
)

// Default excludes: caches and temporary files, relative to the profile
// folder (lower case, path.Match per segment).
var migrationDefaultExcludes = []string{
	"appdata/local/temp",
	"appdata/local/microsoft/windows/inetcache",
	"appdata/local/microsoft/windows/webcache",
	"appdata/local/microsoft/windows/explorer/thumbcache*",
	"appdata/local/crashdumps",
	"appdata/local/packages/*/tempstate",
	"appdata/local/packages/*/ac/inetcache",
}

// migrationDefaultSegs are the default excludes split once.
var migrationDefaultSegs = func() [][]string {
	out := make([][]string, len(migrationDefaultExcludes))
	for i, p := range migrationDefaultExcludes {
		out[i] = strings.Split(p, "/")
	}
	return out
}()

// browserCacheDirs are cache folders of browsers and Electron apps anywhere
// under AppData/Local.
var browserCacheDirs = map[string]bool{
	"cache": true, "code cache": true, "gpucache": true, "cache2": true, "shadercache": true, "grshadercache": true,
}

// classifyMigration says why a path is left out ("" keeps it). rel uses
// forward slashes; the comparison ignores case like Windows does.
func classifyMigration(rel string, isDir bool, opts agentproto.MigrationOptions) string {
	return newMigClassifier(opts).classify(rel, isDir)
}

// migClassifier is classifyMigration with the patterns split once, for the
// walk that asks it for every file.
type migClassifier struct {
	opts     agentproto.MigrationOptions
	excludes [][]string
}

func newMigClassifier(opts agentproto.MigrationOptions) migClassifier {
	c := migClassifier{opts: opts, excludes: make([][]string, 0, len(opts.Excludes))}
	for _, p := range opts.Excludes {
		c.excludes = append(c.excludes, strings.Split(strings.ToLower(p), "/"))
	}
	return c
}

func (c migClassifier) classify(rel string, isDir bool) string {
	lower := strings.ToLower(rel)
	segs := strings.Split(lower, "/")
	if c.opts.SkipOneDrive && len(segs) == 1 && strings.HasPrefix(segs[0], "onedrive") {
		return agentproto.SkipOneDrive
	}
	if !isDir {
		if c.opts.SkipOutlookCache && strings.HasSuffix(lower, ".ost") {
			return agentproto.SkipOutlook
		}
		// Transaction logs of the registry hives; the hives and their
		// .LOG1/.LOG2 files stay.
		if strings.HasSuffix(lower, ".regtrans-ms") || strings.HasSuffix(lower, ".blf") {
			return agentproto.SkipExcluded
		}
	}
	if isDir && len(segs) >= 3 && segs[0] == "appdata" && segs[1] == "local" && browserCacheDirs[segs[len(segs)-1]] {
		return agentproto.SkipExcluded
	}
	for _, p := range migrationDefaultSegs {
		if matchSegs(p, segs) {
			return agentproto.SkipExcluded
		}
	}
	for _, p := range c.excludes {
		if matchSegs(p, segs) {
			return agentproto.SkipExcluded
		}
	}
	return ""
}

// matchSegments matches a pattern against a whole path, segment by segment.
// The walk leaves out an excluded folder with all it holds, so a pattern
// only has to match the folder itself.
func matchSegments(pattern string, segs []string) bool {
	return matchSegs(strings.Split(pattern, "/"), segs)
}

func matchSegs(ps, segs []string) bool {
	if len(ps) != len(segs) {
		return false
	}
	for i, p := range ps {
		if ok, err := path.Match(p, segs[i]); err != nil || !ok {
			return false
		}
	}
	return true
}

// joinNative joins a root and a relative forward-slash path. It does not
// clean the root, which may be a shadow copy device path.
func joinNative(root, rel string) string {
	if rel == "" {
		return root
	}
	return strings.TrimRight(root, `\/`) + string(os.PathSeparator) + filepath.FromSlash(rel)
}

// walkProfile visits what the capture copies, folders before their
// contents, one folder in memory per level. It never follows links or
// junctions (OneDrive folders and files are reparse points of the cloud
// filter and are walked; files only in the cloud are left out). skip, when
// not nil, counts what is left out.
func walkProfile(ctx context.Context, root string, opts agentproto.MigrationOptions, skip func(key string, n int),
	visit func(migEntry) error) error {
	cls := newMigClassifier(opts)
	var walk func(rel string) error
	walk = func(rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		list, err := os.ReadDir(joinNative(root, rel))
		if err != nil {
			if rel == "" {
				return err
			}
			if skip != nil {
				skip(agentproto.SkipLocked, 1)
			}
			return nil
		}
		for _, de := range list {
			childRel := de.Name()
			if rel != "" {
				childRel = rel + "/" + de.Name()
			}
			fi, err := de.Info()
			if err != nil {
				if skip != nil {
					skip(agentproto.SkipLocked, 1)
				}
				continue
			}
			kind := migrationKind(joinNative(root, childRel), fi)
			if kind == migKindSkip {
				continue // junctions like "Application Data" and symbolic links
			}
			isDir := kind == migKindDir
			attrs := migrationAttrs(fi)
			key := cls.classify(childRel, isDir)
			if key == "" && attrs&attrCloud != 0 {
				key = agentproto.SkipCloud
			}
			if key != "" {
				if skip != nil {
					n := 1
					// A folder that is only in the cloud is not listed: that
					// would make OneDrive fetch it.
					if isDir && attrs&attrCloud == 0 {
						n = countFiles(joinNative(root, childRel))
					}
					skip(key, n)
				}
				continue
			}
			if isDir {
				if err := visit(migEntry{rel: childRel, dir: true, attrs: attrs, mtime: fi.ModTime()}); err != nil {
					return err
				}
				if err := walk(childRel); err != nil {
					return err
				}
				continue
			}
			if err := visit(migEntry{rel: childRel, size: fi.Size(), attrs: attrs, mtime: fi.ModTime()}); err != nil {
				return err
			}
		}
		return nil
	}
	return walk("")
}

// countProfile counts the files the capture copies.
func countProfile(ctx context.Context, root string, opts agentproto.MigrationOptions) (int, error) {
	n := 0
	err := walkProfile(ctx, root, opts, nil, func(en migEntry) error {
		if !en.dir {
			n++
		}
		return nil
	})
	return n, err
}

// scanProfile lists what the capture copies, folders before their contents,
// and counts what it leaves out (tests; the capture streams the walk).
func scanProfile(ctx context.Context, root string, opts agentproto.MigrationOptions, prog *migProgress) ([]migEntry, error) {
	var out []migEntry
	err := walkProfile(ctx, root, opts, prog.skip, func(en migEntry) error {
		out = append(out, en)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// countFiles counts the files under a folder that is left out, for the skip
// counters. It does not follow links, does not list folders that are only
// in the cloud and stops at a million.
func countFiles(dir string) int {
	n := 0
	var walk func(d string)
	walk = func(d string) {
		list, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, de := range list {
			if n >= 1_000_000 {
				return
			}
			fi, err := de.Info()
			if err != nil {
				continue
			}
			p := d + string(os.PathSeparator) + de.Name()
			switch migrationKind(p, fi) {
			case migKindDir:
				if migrationAttrs(fi)&attrCloud == 0 {
					walk(p)
				}
			case migKindFile:
				n++
			}
		}
	}
	walk(dir)
	return max(n, 1)
}

// migFile is a file the capture reads.
type migFile interface {
	io.Reader
	io.Closer
	Stat() (fs.FileInfo, error)
}

// paxDrop marks an entry that takes back the file just before it: the file
// ended early while it was read (a live copy, a read error). Its content was
// padded to keep the stream valid; a restore removes it again. The entry
// itself is an empty file of the same name, which an older agent restores
// as an empty file instead of the padded one.
const paxDrop = "FW.drop"

// readErr remembers the error of a reader, to tell a read error from a
// write error after a copy.
type readErr struct {
	r   io.Reader
	err error
}

func (r *readErr) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// writeMigrationTar walks the profile and writes it as a tar archive with
// PAX records. A file that cannot be opened is left out and counted as
// locked.
func writeMigrationTar(ctx context.Context, root string, opts agentproto.MigrationOptions, open func(string) (migFile, error),
	w io.Writer, prog *migProgress, warn func(msg string, args ...any)) error {
	tw := tar.NewWriter(w)
	bufp := migBufPool.Get().(*[]byte)
	defer migBufPool.Put(bufp)
	buf := *bufp
	err := walkProfile(ctx, root, opts, prog.skip, func(en migEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr := &tar.Header{Name: en.rel, ModTime: en.mtime, Format: tar.FormatPAX,
			PAXRecords: map[string]string{paxAttr: strconv.FormatUint(uint64(en.attrs), 10)}}
		if en.dir {
			hdr.Typeflag, hdr.Name, hdr.Mode = tar.TypeDir, en.rel+"/", 0o755
			return tw.WriteHeader(hdr)
		}
		f, err := open(joinNative(root, en.rel))
		if err != nil {
			prog.skip(agentproto.SkipLocked, 1)
			return nil
		}
		defer f.Close()
		size := en.size
		if fi, err := f.Stat(); err == nil {
			size = fi.Size() // a live file may have changed since the walk
		}
		hdr.Typeflag, hdr.Mode, hdr.Size = tar.TypeReg, 0o644, size
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		src := &readErr{r: io.LimitReader(f, size)}
		n, err := copyBuffered(tw, src, buf)
		if n == size {
			prog.file(size)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && src.err == nil {
			return err // the stream, not the file
		}
		// The file ended early or could not be read to the end. The header
		// promised size bytes: pad, and take the file back with a drop entry.
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		warn("migration: file changed while copying, left out", "file", en.rel, "err", err)
		if _, err := io.CopyN(tw, zeroReader{}, size-n); err != nil {
			return err
		}
		prog.skip(agentproto.SkipLocked, 1)
		return tw.WriteHeader(&tar.Header{Name: en.rel, ModTime: en.mtime, Format: tar.FormatPAX, Typeflag: tar.TypeReg, Mode: 0o644,
			PAXRecords: map[string]string{paxAttr: strconv.FormatUint(uint64(en.attrs), 10), paxDrop: "1"}})
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func migrationDataPath(id int64) string {
	return agentproto.PathMigration + strconv.FormatInt(id, 10) + "/data"
}

// ---- restore ----

func (a *Agent) handleMigrationRestore(e *agentproto.Envelope) {
	var r agentproto.MigrationRestore
	if err := e.Decode(&r); err != nil || r.ID <= 0 {
		return
	}
	k := migrationKey{agentproto.MigrationPhaseRestore, r.ID}
	ctx, ok := a.startMigrationJob(k)
	if !ok {
		return
	}
	go func() {
		st := a.runRestore(ctx, r)
		a.endMigrationJob(ctx, k, st)
	}()
}

// runRestore waits until the profile can be restored, restores it and
// returns the final status.
func (a *Agent) runRestore(ctx context.Context, r agentproto.MigrationRestore) agentproto.MigrationStatus {
	base := agentproto.MigrationStatus{ID: r.ID, Phase: agentproto.MigrationPhaseRestore}
	fail := func(format string, args ...any) agentproto.MigrationStatus {
		st := base
		st.State, st.Message = agentproto.MigrationFailed, truncate(fmt.Sprintf(format, args...), 500)
		return st
	}
	if !agentproto.ValidSID(r.UserSID) || len(r.SHA256) != 64 || r.Size <= 0 || r.Size > agentproto.MaxMigrationSize {
		return fail("incomplete restore request")
	}
	if _, err := hex.DecodeString(r.SHA256); err != nil {
		return fail("incomplete restore request")
	}
	plat := a.migrationOS()
	lastReason := ""
	var target restoreTarget
	for {
		pctx, pcancel := context.WithTimeout(ctx, 5*time.Minute)
		t, reason, err := plat.PrepareRestore(pctx, r)
		pcancel()
		if err != nil {
			if ctx.Err() != nil {
				return fail("canceled")
			}
			return fail("%v", err)
		}
		if reason == "" {
			target = t
			break
		}
		if reason != lastReason {
			st := base
			st.State, st.Reason = agentproto.MigrationWaiting, reason
			a.migrationStatus(st)
			lastReason = reason
		}
		if !sleep(ctx, a.migrationWait()) {
			return fail("canceled")
		}
	}
	running := base
	running.State, running.Message = agentproto.MigrationRunning, "restoring to "+target.Path
	prog := newMigProgress()
	stop := a.migrationTicker(ctx, func() agentproto.MigrationStatus {
		st := running
		prog.fill(&st)
		st.Size = r.Size
		return st
	})
	err := a.restoreStream(ctx, r, target, prog)
	stop()
	if err != nil {
		if ctx.Err() != nil {
			return fail("canceled")
		}
		return fail("%v", err)
	}
	if err := plat.FinishRestore(ctx, target); err != nil {
		a.Log.Warn("migration: setting the owner", "path", target.Path, "err", err)
	}
	st := base
	st.State, st.Size = agentproto.MigrationCompleted, r.Size
	prog.fill(&st)
	st.Files = st.FilesDone
	if !target.SameSID {
		st.Message = "the account has a new SID: files restored, registry settings (NTUSER.DAT, UsrClass.dat) not"
	}
	return st
}

// restoreStream downloads the stream, checks its hash and writes the files.
// The hash is checked at the end: the files are written as the stream comes.
// The next chunk downloads while the current one is written.
func (a *Agent) restoreStream(ctx context.Context, r agentproto.MigrationRestore, t restoreTarget, prog *migProgress) error {
	dl := a.newMigrationReader(ctx, migrationDataPath(r.ID), r.Size)
	defer dl.Close()
	h := sha256.New()
	tee := io.TeeReader(dl, h)
	zr, err := zstd.NewReader(tee, zstd.WithDecoderConcurrency(max(1, min(runtime.NumCPU(), 4))), zstd.WithDecoderMaxWindow(64<<20))
	if err != nil {
		return err
	}
	defer zr.Close()
	// File creates run on one thread that holds SeRestorePrivilege.
	err = withMigrationPrivileges(migrationRestorePrivileges, func() error {
		return extractMigrationTar(ctx, zr, t.Path, t.SameSID, prog)
	})
	if err != nil {
		return err
	}
	// Read what follows the archive (padding, end of the zstd frame) so the
	// hash covers the whole stream.
	if _, err := io.Copy(io.Discard, zr); err != nil {
		return fmt.Errorf("reading the stream: %w", err)
	}
	if _, err := io.Copy(io.Discard, tee); err != nil {
		return fmt.Errorf("reading the stream: %w", err)
	}
	if dl.off != r.Size {
		return fmt.Errorf("the stream has %d bytes, expected %d", dl.off, r.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, r.SHA256) {
		return errors.New("the stream's SHA-256 does not match the capture (files may be partly restored)")
	}
	return nil
}

// getChunkFrom downloads one chunk with retries.
func (a *Agent) getChunkFrom(ctx context.Context, p string, off int64) ([]byte, error) {
	var last error
	for attempt := range 5 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 3 * time.Second):
			}
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		res, err := a.signedRequest(cctx, http.MethodGet, p, "offset="+strconv.FormatInt(off, 10), nil, 0)
		if err != nil {
			cancel()
			last = err
			continue
		}
		var data []byte
		var rerr error
		if res.StatusCode == http.StatusOK {
			data, rerr = readChunkBody(res.Body, res.ContentLength)
		} else {
			data, _ = io.ReadAll(io.LimitReader(res.Body, 512))
		}
		res.Body.Close()
		cancel()
		switch {
		case res.StatusCode == http.StatusOK && rerr == nil:
			return data, nil
		case res.StatusCode == http.StatusOK && errors.Is(rerr, errChunkTooLarge):
			return nil, rerr
		case res.StatusCode == http.StatusOK:
			last = rerr
		case res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests:
			last = fmt.Errorf("server answered %s", res.Status)
		default:
			return nil, fmt.Errorf("download from the server: %s: %s", res.Status, strings.TrimSpace(string(data[:min(len(data), 300)])))
		}
	}
	return nil, fmt.Errorf("download from the server: %w", last)
}

var errChunkTooLarge = errors.New("the server sent a chunk that is too large")

// readChunkBody reads a chunk of at most TransferChunk bytes into one buffer
// of the announced length (no growing and copying).
func readChunkBody(r io.Reader, length int64) ([]byte, error) {
	if length > agentproto.TransferChunk {
		return nil, errChunkTooLarge
	}
	if length >= 0 {
		buf := make([]byte, length)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return buf, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, agentproto.TransferChunk+1))
	if err == nil && len(data) > agentproto.TransferChunk {
		return nil, errChunkTooLarge
	}
	return data, err
}

var errUnsafeDest = errors.New("a link or junction is in the way")

// validRestoreName checks a name from the stream: relative, forward slashes,
// no "..", no drive letters or alternate data streams.
func validRestoreName(name string) bool {
	name = strings.TrimSuffix(name, "/")
	if name == "" || len(name) > 4096 || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\:\x00") {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		// Windows drops trailing dots and spaces: "..." or ". ." would become
		// ".." or an existing name.
		if strings.TrimRight(seg, ". ") == "" || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return false
		}
	}
	return true
}

// isHiveFile reports whether a profile path is a registry hive or its log:
// NTUSER.DAT* in the profile folder, UsrClass.dat* in
// AppData/Local/Microsoft/Windows.
func isHiveFile(rel string) bool {
	lower := strings.ToLower(rel)
	if !strings.Contains(lower, "/") && strings.HasPrefix(lower, "ntuser.dat") {
		return true
	}
	return strings.HasPrefix(lower, "appdata/local/microsoft/windows/usrclass.dat") &&
		!strings.Contains(strings.TrimPrefix(lower, "appdata/local/microsoft/windows/"), "/")
}

type dirTimes struct {
	path  string
	want  string // where path must lead
	mtime time.Time
	attrs uint32
}

// extractMigrationTar writes the archive into dst. An unsafe name fails the
// whole restore (the stream is not what a capture writes); a file that
// cannot be written, or a link in the way, is counted as locked. A file that
// is already there with the same size and time (a restore that started
// again) is not written again.
func extractMigrationTar(ctx context.Context, r io.Reader, dst string, sameSID bool, prog *migProgress) error {
	fi, err := os.Lstat(dst)
	if err != nil {
		return fmt.Errorf("the profile folder: %w", err)
	}
	if !fi.IsDir() || migrationIsLink(fi) || migrationAttrs(fi)&attrReparsePoint != 0 {
		return fmt.Errorf("the profile folder %s is not a plain folder", dst)
	}
	// Every file and folder the restore opens must turn out to be at
	// realDst+rel: a process of the user may swap a folder that was checked for
	// a junction while the restore runs, and the restore runs as SYSTEM.
	realDst, err := migrationRealPath(dst)
	if err != nil {
		return fmt.Errorf("the profile folder: %w", err)
	}
	want := func(rel string) string {
		if rel == "" {
			return realDst
		}
		return realDst + string(os.PathSeparator) + filepath.FromSlash(rel)
	}
	ok := map[string]bool{} // folders checked or made
	// ensureDir makes the folders of rel one by one and refuses links.
	ensureDir := func(rel string) (string, error) {
		cur := dst
		if rel == "" {
			return cur, nil
		}
		curRel := ""
		for seg := range strings.SplitSeq(rel, "/") {
			cur = cur + string(os.PathSeparator) + seg
			curRel = path.Join(curRel, seg)
			if ok[cur] {
				continue
			}
			fi, err := os.Lstat(cur)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				if err := os.Mkdir(cur, 0o755); err != nil {
					return "", err
				}
				if err := migrationCheckDir(cur, want(curRel)); err != nil {
					return "", err
				}
			case err != nil:
				return "", err
			case !fi.IsDir() || migrationIsLink(fi) || migrationAttrs(fi)&attrReparsePoint != 0:
				return "", errUnsafeDest
			}
			ok[cur] = true
		}
		return cur, nil
	}
	bufp := migBufPool.Get().(*[]byte)
	defer migBufPool.Put(bufp)
	var dirs []dirTimes
	// The file this restore wrote last, which a drop entry may take back.
	var lastRel, lastPath string
	var lastSize int64
	tr := tar.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("reading the stream: %w", err)
		}
		if !validRestoreName(hdr.Name) {
			return fmt.Errorf("unsafe path in the stream: %q", truncate(hdr.Name, 200))
		}
		rel := strings.TrimSuffix(hdr.Name, "/")
		attrs := uint32(0)
		if v, err := strconv.ParseUint(hdr.PAXRecords[paxAttr], 10, 32); err == nil {
			attrs = uint32(v)
		}
		prevRel, prevPath, prevSize := lastRel, lastPath, lastSize
		lastRel, lastPath = "", ""
		switch hdr.Typeflag {
		case tar.TypeDir:
			p, err := ensureDir(rel)
			if err != nil {
				prog.skip(agentproto.SkipLocked, 1)
				continue
			}
			dirs = append(dirs, dirTimes{p, want(rel), hdr.ModTime, attrs})
		case tar.TypeReg:
			if hdr.PAXRecords[paxDrop] != "" {
				// The capture could not read the file before to the end.
				if prevRel == rel && prevPath != "" {
					if fi, err := os.Lstat(prevPath); err == nil && fi.Mode().IsRegular() {
						_ = migrationRemove(prevPath, want(rel))
					}
					prog.drop(prevSize)
				}
				continue
			}
			if !sameSID && isHiveFile(rel) {
				continue
			}
			parent, name := "", rel
			if i := strings.LastIndex(rel, "/"); i >= 0 {
				parent, name = rel[:i], rel[i+1:]
			}
			dir, err := ensureDir(parent)
			if err != nil {
				prog.skip(agentproto.SkipLocked, 1)
				continue
			}
			p := dir + string(os.PathSeparator) + name
			wrote, err := writeRestoredFile(p, want(rel), tr, hdr, attrs, *bufp)
			if err != nil {
				prog.skip(agentproto.SkipLocked, 1)
				continue
			}
			if wrote {
				lastRel, lastPath, lastSize = rel, p, hdr.Size
			}
			prog.file(hdr.Size)
		}
	}
	// Folder times last, deepest first: writing files changes them.
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		_ = migrationSetInfo(d.path, d.want, d.mtime, d.attrs&attrRestorable)
	}
	return nil
}

// writeRestoredFile writes one file at p, which must lead to want. It
// reports false when the file was already there with the same size and time
// and was left as it is.
func writeRestoredFile(p, want string, r io.Reader, hdr *tar.Header, attrs uint32, buf []byte) (bool, error) {
	if fi, err := os.Lstat(p); err == nil {
		switch {
		case migrationIsLink(fi):
			// Replace the link itself, never write through it.
			if err := migrationRemove(p, want); err != nil {
				return false, err
			}
		case fi.IsDir():
			return false, errUnsafeDest
		case fi.Mode().IsRegular() && fi.Size() == hdr.Size && fi.ModTime().Equal(hdr.ModTime):
			// Written by a restore that started again (or never changed).
			if attrs&attrRestorable != 0 {
				_ = migrationSetInfo(p, want, time.Time{}, attrs&attrRestorable)
			}
			return false, nil
		default:
			// Hidden, system or read-only files refuse to be overwritten.
			_ = migrationSetInfo(p, want, time.Time{}, attrNormal)
		}
	}
	f, err := migrationCreate(p, want)
	if err != nil {
		return false, err
	}
	_, err = copyBuffered(f, r, buf)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return true, err
	}
	_ = migrationSetInfo(p, want, hdr.ModTime, attrs&attrRestorable)
	return true, nil
}
