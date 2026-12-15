package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/osdeploy"
	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// The API for the WinPE client on a boot medium. The boot key opens a
// session; nothing else works without one. A machine nobody registered can
// only ask; a technician approves it in the web interface unless the medium
// approves requests itself.

func (s *Server) osdClientRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+osdproto.PathHello, s.handleOSDHello)
	mux.HandleFunc("POST "+osdproto.PathRequest, s.handleOSDRequest)
	mux.HandleFunc("GET "+osdproto.PathStatus, s.handleOSDClientStatus)
	mux.HandleFunc("POST "+osdproto.PathProgress, s.handleOSDProgress)
	mux.HandleFunc("GET "+osdproto.PathFiles+"{kind}", s.handleOSDFile)
	mux.HandleFunc("GET "+osdproto.PathFiles+"driver/{id}", s.handleOSDDriverDownload)
}

func cleanHardware(hw osdproto.Hardware) osdproto.Hardware {
	out := osdproto.Hardware{Serial: cleanText(osdproto.NormalizeSerial(hw.Serial), 100), UUID: osdproto.NormalizeUUID(cleanText(hw.UUID, 40)),
		Manufacturer: cleanText(hw.Manufacturer, 120), Model: cleanText(hw.Model, 120), MemoryBytes: hw.MemoryBytes,
		ClientVer: cleanText(hw.ClientVer, 50), MACs: []string{}, Disks: []osdproto.Disk{}}
	if !uuidRe.MatchString(out.UUID) {
		out.UUID = ""
	}
	if hw.Firmware == "uefi" || hw.Firmware == "bios" {
		out.Firmware = hw.Firmware
	}
	for _, m := range hw.MACs {
		if v := osdproto.NormalizeMAC(m); v != "" && len(out.MACs) < 16 {
			out.MACs = append(out.MACs, v)
		}
	}
	for _, d := range hw.Disks {
		if len(out.Disks) >= 16 || d.Number < 0 || d.Number > 64 {
			continue
		}
		out.Disks = append(out.Disks, osdproto.Disk{Number: d.Number, Model: cleanText(d.Model, 120), SizeBytes: d.SizeBytes,
			Bus: cleanText(d.Bus, 20), Removable: d.Removable})
	}
	return out
}

func readOSDJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		apiError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

// osdCode is the short code the machine shows and the web interface lists.
func osdCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 6)
	for i := range b {
		b[i] = alphabet[randIntn(len(alphabet))]
	}
	return string(b[:3]) + "-" + string(b[3:])
}

func (s *Server) handleOSDHello(w http.ResponseWriter, r *http.Request) {
	ip := ClientIP(r)
	key := limiterIPKey(ip)
	if s.agentFails.Blocked(key) || s.osd.hellos.Blocked(ip) {
		apiError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	// Every hello counts, valid key or not: a stolen key must not allow
	// trying registered serial numbers and MAC addresses at speed.
	s.osd.hellos.Fail(ip)
	var req osdproto.HelloRequest
	if !readOSDJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	m, err := s.st.OSDMediaByKey(ctx, strings.TrimSpace(req.BootKey))
	if err != nil || !m.Usable(s.now()) {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return
		}
		s.agentFails.Fail(key)
		s.auditAs(r, nil, "osdeploy", "osdeploy.hello", "", false, map[string]any{"reason": "invalid_boot_key"})
		apiError(w, http.StatusUnauthorized, "invalid_boot_key")
		return
	}
	_ = s.st.TouchOSDMedia(ctx, m.ID)
	hw := cleanHardware(req.Hardware)
	if len(hw.MACs) == 0 && hw.Serial == "" && hw.UUID == "" {
		apiError(w, http.StatusBadRequest, "no_identity")
		return
	}
	d := store.OSDDeployment{ID: newUUID(), MediaID: &m.ID, Code: osdCode(), Hardware: hw, Serial: hw.Serial, UUID: hw.UUID,
		Manufacturer: hw.Manufacturer, Model: hw.Model, Disk: -1, IP: ip}
	if len(hw.MACs) > 0 {
		d.MAC = hw.MACs[0]
	}
	resp := osdproto.HelloResponse{Code: d.Code}
	recent := s.osdRecentInstall(ctx, hw)
	reg, rerr := s.st.MatchOSDRegistration(ctx, hw)
	switch {
	case rerr != nil && !errors.Is(rerr, store.ErrNotFound):
		s.internalError(w, r, rerr)
		return
	case rerr == nil && !recent && m.TrustRegs:
		if err := s.osdApplyRegistration(ctx, &d, reg); err != nil {
			s.internalError(w, r, err)
			return
		}
		resp.Known, resp.Hostname = true, reg.Hostname
	case rerr == nil || recent:
		// Booted the medium again right after an install (the stick is still
		// in), or a medium that does not trust registrations: a technician
		// approves, with the registration's choices filled in.
		d.State = osdproto.StatePending
		if recent {
			d.Message = "installed recently; approve to install again"
		}
		if rerr == nil {
			d.RegistrationID, d.Hostname = &reg.ID, reg.Hostname
			if p, err := s.st.OSDProfileByID(ctx, reg.ProfileID); err == nil {
				d.ProfileID, d.ProfileName, d.GroupID = &p.ID, p.Name, p.GroupID
				if reg.GroupID != nil {
					d.GroupID = reg.GroupID
				}
			}
		}
	case m.Wizard:
		d.State = osdproto.StateWizard
	default:
		d.State = osdproto.StatePending
	}
	// A profile migration that is not captured yet holds the install back.
	mig := s.osdMigrationGate(ctx, &d)
	if d.State == osdproto.StateWizard {
		profiles, err := s.st.ListOSDProfiles(ctx)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, p := range profiles {
			if !p.InWizard || p.GroupID == nil {
				continue
			}
			resp.Profiles = append(resp.Profiles, osdproto.ProfileChoice{ID: p.ID, Name: p.Name, Description: p.Description,
				OS: p.EditionName, JoinType: p.JoinType, Domain: p.Domain, SuggestedHostname: osdeploy.ExpandHostname(p.HostnameTemplate, hw)})
		}
		if len(resp.Profiles) == 0 {
			d.State = osdproto.StatePending
		}
	}
	session := "fws_" + newToken()
	// Earlier boots of the same machine that never got anywhere are replaced.
	s.cancelOSDDuplicates(ctx, hw)
	d, err = s.st.CreateOSDDeployment(ctx, d, session)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if mig != nil {
		_ = s.st.LinkOSDMigrationDeployment(ctx, mig.ID, d.ID)
	}
	s.auditAs(r, nil, "osdeploy", "osdeploy.hello", d.Hostname, true, map[string]any{"deployment": d.ID, "media": m.Name,
		"mac": d.MAC, "serial": d.Serial, "model": d.Model, "state": d.State})
	resp.Session, resp.DeploymentID, resp.State, resp.Message = session, d.ID, d.State, d.Message
	if d.State == osdproto.StateApproved && d.RegistrationID != nil {
		_ = s.st.UseOSDRegistration(ctx, *d.RegistrationID)
	}
	if d.State == osdproto.StateApproved {
		plan, err := s.osdPlan(ctx, r, d)
		if err != nil {
			s.osdPlanFailed(ctx, d, err)
			resp.State, resp.Message = osdproto.StateFailed, err.Error()
		} else {
			resp.Plan = plan
		}
	}
	if sum, err := s.osdClientSHA(); err == nil {
		resp.ClientSHA256 = sum
	}
	writeJSON(w, http.StatusOK, resp)
}

// osdApplyRegistration fills in a deployment from its registration and
// approves it, as for a registered machine on a medium that trusts
// registrations.
func (s *Server) osdApplyRegistration(ctx context.Context, d *store.OSDDeployment, reg store.OSDRegistration) error {
	p, err := s.st.OSDProfileByID(ctx, reg.ProfileID)
	if err != nil {
		return err
	}
	d.RegistrationID, d.Hostname, d.ProfileID, d.ProfileName = &reg.ID, reg.Hostname, &p.ID, p.Name
	d.GroupID = p.GroupID
	if reg.GroupID != nil {
		d.GroupID = reg.GroupID
	}
	d.State, d.ApprovedBy, d.Message = osdproto.StateApproved, "registration", ""
	if d.GroupID == nil {
		d.State, d.Message = osdproto.StatePending, "the registration and its profile have no group"
	}
	return nil
}

// osdRecentInstall reports whether the machine finished Windows setup or
// restarted into it in the last day.
func (s *Server) osdRecentInstall(ctx context.Context, hw osdproto.Hardware) bool {
	recent, err := s.st.RecentOSDInstall(ctx, hw, s.now().Add(-24*time.Hour))
	return err != nil || recent // when unsure, do not reinstall on its own
}

func sameMachine(d store.OSDDeployment, hw osdproto.Hardware) bool {
	if hw.UUID != "" && d.UUID == hw.UUID {
		return true
	}
	if hw.Serial != "" && strings.EqualFold(d.Serial, hw.Serial) {
		return true
	}
	for _, m := range hw.MACs {
		if m == d.MAC && m != "" {
			return true
		}
	}
	return false
}

func (s *Server) cancelOSDDuplicates(ctx context.Context, hw osdproto.Hardware) {
	list, err := s.st.ListOSDDeployments(ctx, store.OSDDeploymentQuery{Scope: store.Scope{All: true}, Active: true})
	if err != nil {
		return
	}
	for _, d := range list {
		// Only waiting ones: an install in progress is never cut off by
		// another hello, which anyone with the medium could send.
		if (d.State != osdproto.StateWizard && d.State != osdproto.StatePending) || !sameMachine(d, hw) {
			continue
		}
		_ = s.st.SetOSDState(ctx, d.ID, osdproto.StateCanceled, "the machine started the boot medium again",
			[]string{osdproto.StateWizard, osdproto.StatePending})
		if d.TokenID != nil {
			_ = s.st.RevokeToken(ctx, *d.TokenID)
		}
	}
}

// osdSession authenticates a client call.
func (s *Server) osdSession(w http.ResponseWriter, r *http.Request) (store.OSDDeployment, bool) {
	ip := limiterIPKey(ClientIP(r))
	if s.agentFails.Blocked(ip) {
		apiError(w, http.StatusTooManyRequests, "rate_limited")
		return store.OSDDeployment{}, false
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(tok, "fws_") {
		apiError(w, http.StatusUnauthorized, "invalid_session")
		return store.OSDDeployment{}, false
	}
	d, err := s.st.OSDDeploymentBySession(r.Context(), strings.TrimSpace(tok))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return d, false
		}
		s.agentFails.Fail(ip)
		apiError(w, http.StatusUnauthorized, "invalid_session")
		return d, false
	}
	if d.MediaID != nil {
		if m, err := s.st.OSDMediaByID(r.Context(), *d.MediaID); err != nil || !m.Usable(s.now()) {
			apiError(w, http.StatusUnauthorized, "invalid_boot_key")
			return d, false
		}
	} else {
		apiError(w, http.StatusUnauthorized, "invalid_boot_key")
		return d, false
	}
	return d, true
}

// handleOSDRequest takes the wizard's choice.
func (s *Server) handleOSDRequest(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdSession(w, r)
	if !ok {
		return
	}
	var req osdproto.InstallRequest
	if !readOSDJSON(w, r, &req) {
		return
	}
	if d.State != osdproto.StateWizard {
		apiError(w, http.StatusConflict, "not_in_wizard")
		return
	}
	hostname := strings.ToUpper(strings.TrimSpace(req.Hostname))
	if !osdproto.ValidHostname(hostname) {
		apiError(w, http.StatusBadRequest, "invalid_hostname")
		return
	}
	if regs, err := s.st.ListOSDRegistrations(r.Context(), store.Scope{All: true}); err == nil {
		for _, reg := range regs {
			if strings.EqualFold(reg.Hostname, hostname) && (d.RegistrationID == nil || *d.RegistrationID != reg.ID) {
				apiError(w, http.StatusConflict, "hostname_registered")
				return
			}
		}
	}
	p, err := s.st.OSDProfileByID(r.Context(), req.ProfileID)
	if err != nil || !p.InWizard || p.GroupID == nil {
		apiError(w, http.StatusBadRequest, "invalid_profile")
		return
	}
	if !diskKnown(d.Hardware, req.DiskNum) {
		apiError(w, http.StatusBadRequest, "invalid_disk")
		return
	}
	m, err := s.st.OSDMediaByID(r.Context(), *d.MediaID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d.Hostname, d.ProfileID, d.ProfileName, d.GroupID, d.Disk = hostname, &p.ID, p.Name, p.GroupID, req.DiskNum
	d.State = osdproto.StatePending
	if m.AutoApprove {
		d.State, d.ApprovedBy = osdproto.StateApproved, "boot medium "+m.Name
	}
	if err := s.st.SetOSDChoice(r.Context(), d, []string{osdproto.StateWizard}); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.auditAs(r, nil, "osdeploy", "osdeploy.request", hostname, true, map[string]any{"deployment": d.ID, "profile": p.Name, "state": d.State})
	s.writeOSDStatus(w, r, d)
}

func (s *Server) handleOSDClientStatus(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdSession(w, r)
	if !ok {
		return
	}
	s.writeOSDStatus(w, r, d)
}

func (s *Server) writeOSDStatus(w http.ResponseWriter, r *http.Request, d store.OSDDeployment) {
	resp := osdproto.StatusResponse{State: d.State, Message: d.Message}
	if d.State == osdproto.StateApproved || d.State == osdproto.StateInstalling {
		plan, err := s.osdPlan(r.Context(), r, d)
		if err != nil {
			s.osdPlanFailed(r.Context(), d, err)
			resp.State, resp.Message = osdproto.StateFailed, err.Error()
		} else {
			resp.Plan = plan
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) osdPlanFailed(ctx context.Context, d store.OSDDeployment, err error) {
	s.log.Warn("os deployment: make the plan", "deployment", d.ID, "err", err)
	_ = s.st.SetOSDProgress(ctx, d.ID, osdproto.Progress{Step: "plan", Error: lastLine(err.Error())}, osdproto.StateFailed)
}

// osdPlan makes the install plan. The enrollment token and the local
// administrator password are made once and kept with the deployment.
func (s *Server) osdPlan(ctx context.Context, r *http.Request, d store.OSDDeployment) (*osdproto.Plan, error) {
	if d.ProfileID == nil || d.GroupID == nil {
		return nil, errors.New("the deployment has no profile or group")
	}
	p, err := s.st.OSDProfileByID(ctx, *d.ProfileID)
	if err != nil {
		return nil, fmt.Errorf("the profile is gone: %w", err)
	}
	src, err := s.st.OSDSourceByID(ctx, p.SourceID)
	if err != nil || src.State != "ready" {
		return nil, errors.New("the Windows source of the profile is not ready")
	}
	var edition store.OSDEdition
	for _, e := range src.Editions {
		if e.Index == p.ImageIndex {
			edition = e
		}
	}
	// Token and password.
	var tokenPlain string
	if d.TokenID != nil {
		t, err := s.st.TokenByID(ctx, *d.TokenID)
		if err == nil && t.Usable(s.now()) {
			tokenPlain, err = s.box.Open(t.TokenEnc)
			if err != nil {
				return nil, err
			}
		}
	}
	adminEnc := d.AdminPasswordEnc
	if tokenPlain == "" {
		t, plain, err := CreateEnrollmentToken(ctx, s.st, s.box, store.EnrollmentToken{GroupID: *d.GroupID,
			Description: "OS deployment " + d.Hostname, CreatedBy: osdTokenCreator}, 7, 1)
		if err != nil {
			return nil, err
		}
		tokenPlain = plain
		if adminEnc == "" {
			pw := osdeploy.RandomPassword(16)
			if p.AdminPasswordMode == "fixed" {
				if pw, err = s.box.Open(p.AdminPasswordEnc); err != nil {
					return nil, err
				}
			}
			if adminEnc, err = s.box.Seal(pw); err != nil {
				return nil, err
			}
		}
		if err := s.st.SetOSDPlanSecrets(ctx, d.ID, t.ID, p.AdminUser, adminEnc); err != nil {
			return nil, err
		}
	}
	adminPW, err := s.box.Open(adminEnc)
	if err != nil {
		return nil, err
	}
	u := osdeploy.Unattend{ComputerName: d.Hostname, TimeZone: p.TimeZone, UILanguage: p.UILanguage, UserLocale: p.UserLocale,
		InputLocale: p.InputLocale, Organization: p.Organization, Workgroup: p.Workgroup, JoinDomain: p.JoinType == "domain",
		Domain: p.Domain, DomainOU: p.DomainOU, DomainUser: p.DomainUser, AdminUser: p.AdminUser, AdminPassword: adminPW,
		Server: osdeploy.IsServer(edition.Edition, edition.Name), InstallCommand: osdeploy.InstallCommand,
		AutopilotHandover: p.AutopilotHandover}
	if p.DomainPasswordEnc != "" {
		if u.DomainPassword, err = s.box.Open(p.DomainPasswordEnc); err != nil {
			return nil, err
		}
	}
	if p.ProductKeyEnc != "" {
		if u.ProductKey, err = s.box.Open(p.ProductKeyEnc); err != nil {
			return nil, err
		}
	}
	xml, err := u.XML()
	if err != nil {
		return nil, err
	}
	base := s.baseURL(r)
	if d.MediaID != nil {
		if m, err := s.st.OSDMediaByID(ctx, *d.MediaID); err == nil {
			base = m.ServerURL
		}
	}
	script, err := osdeploy.InstallScript(base, tokenPlain)
	if err != nil {
		return nil, err
	}
	plan := &osdproto.Plan{
		Hostname: d.Hostname, Disk: d.Disk, ImageIndex: p.ImageIndex,
		Image:    osdproto.File{Name: filepath.Base(src.ImageFile), URL: osdproto.PathFiles + "image", SHA256: src.ImageSHA256, Size: src.ImageSize},
		Unattend: xml, InstallScript: script, SetupComplete: osdeploy.SetupComplete(),
		AgentMSI: osdproto.File{Name: osdeploy.AgentMSIName, URL: osdproto.PathFiles + "agent.msi"},
	}
	drivers, err := s.osdPlanDrivers(ctx, d, p)
	if err != nil {
		return nil, err
	}
	for _, dr := range drivers {
		plan.Drivers = append(plan.Drivers, osdproto.File{Name: dr.FileName, URL: osdproto.PathFiles + "driver/" + strconv.FormatInt(dr.ID, 10),
			SHA256: dr.SHA256, Size: dr.Size})
	}
	return plan, nil
}

// osdTokenCreator marks enrollment tokens made for OS deployments.
const osdTokenCreator = "osdeploy"

// osdPlanDrivers are the Windows drivers for a machine: the profile's, the
// registration's and every "os" package whose manufacturer and model match.
func (s *Server) osdPlanDrivers(ctx context.Context, d store.OSDDeployment, p store.OSDProfile) ([]store.OSDDriver, error) {
	all, err := s.st.ListOSDDrivers(ctx)
	if err != nil {
		return nil, err
	}
	want := map[int64]bool{}
	for _, id := range p.DriverIDs {
		want[id] = true
	}
	if d.RegistrationID != nil {
		if reg, err := s.st.OSDRegistrationByID(ctx, *d.RegistrationID); err == nil {
			for _, id := range reg.DriverIDs {
				want[id] = true
			}
		}
	}
	out := []store.OSDDriver{}
	for _, dr := range all {
		if dr.Usage != "os" {
			continue
		}
		matched := (dr.Manufacturer != "" || dr.Model != "") && osdeploy.DriverMatches(dr.Manufacturer, dr.Model, d.Hardware)
		if want[dr.ID] || matched {
			out = append(out, dr)
		}
	}
	return out, nil
}

func (s *Server) handleOSDProgress(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdSession(w, r)
	if !ok {
		return
	}
	var p osdproto.Progress
	if !readOSDJSON(w, r, &p) {
		return
	}
	p.Step, p.Message, p.Error = cleanText(p.Step, 30), cleanText(p.Message, 300), cleanText(p.Error, 1000)
	p.Percent = max(0, min(100, p.Percent))
	state := osdproto.StateInstalling
	switch {
	case p.Error != "":
		state = osdproto.StateFailed
	case p.Done:
		state = osdproto.StateRebooting
	}
	if err := s.st.SetOSDProgress(r.Context(), d.ID, p, state); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusConflict, "not_installing")
			return
		}
		s.internalError(w, r, err)
		return
	}
	if state != osdproto.StateInstalling {
		s.auditAs(r, nil, "osdeploy", "osdeploy."+state, d.Hostname, state != osdproto.StateFailed, map[string]any{
			"deployment": d.ID, "step": p.Step, "error": p.Error})
	}
	w.WriteHeader(http.StatusNoContent)
}

// osdFileAllowed: install files only while the plan is being carried out.
func osdFileAllowed(d store.OSDDeployment) bool {
	return d.State == osdproto.StateApproved || d.State == osdproto.StateInstalling
}

func (s *Server) handleOSDFile(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	d, ok := s.osdSession(w, r)
	if !ok {
		return
	}
	switch kind {
	case "client.exe":
		s.serveOSDFile(w, r, s.osdClientPath(), "fleetwarden-pe.exe", "application/octet-stream")
		return
	case "image", "agent.msi":
	default:
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if !osdFileAllowed(d) || d.ProfileID == nil {
		apiError(w, http.StatusForbidden, "not_approved")
		return
	}
	p, err := s.st.OSDProfileByID(r.Context(), *d.ProfileID)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if kind == "image" {
		src, err := s.st.OSDSourceByID(r.Context(), p.SourceID)
		if err != nil || src.State != "ready" {
			apiError(w, http.StatusNotFound, "not_found")
			return
		}
		path := filepath.Join(s.osdDir("sources", strconv.FormatInt(src.ID, 10)), filepath.FromSlash(src.ImageFile))
		s.serveOSDFile(w, r, path, filepath.Base(src.ImageFile), "application/octet-stream")
		return
	}
	s.serveOSDAgent(w, r, d)
}

// serveOSDAgent hands out the Windows agent MSI with the deployment's server
// address and token baked in (msitools); the install script passes both too.
func (s *Server) serveOSDAgent(w http.ResponseWriter, r *http.Request, d store.OSDDeployment) {
	channel := s.loadUpdateSettings(r.Context()).Channel
	if d.GroupID != nil {
		channel = s.groupChannel(r, *d.GroupID)
	}
	pkg, ok := s.agentPackages().latest("windows-x64.msi", channel)
	if !ok {
		apiError(w, http.StatusNotFound, "no_agent_package")
		return
	}
	raw, err := os.ReadFile(pkg.path)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if d.TokenID != nil {
		if t, err := s.st.TokenByID(r.Context(), *d.TokenID); err == nil {
			if plain, err := s.box.Open(t.TokenEnc); err == nil {
				base := s.baseURL(r)
				if m, err := s.st.OSDMediaByID(r.Context(), *d.MediaID); err == nil {
					base = m.ServerURL
				}
				if out, err := s.bakeMSI(r.Context(), raw, enrollConfig{Server: base, Token: plain}); err == nil {
					raw = out
				}
			}
		}
	}
	w.Header().Set("Content-Type", "application/x-msi")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	_, _ = w.Write(raw)
}

func (s *Server) handleOSDDriverDownload(w http.ResponseWriter, r *http.Request) {
	d, ok := s.osdSession(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r)
	if !ok || !osdFileAllowed(d) || d.ProfileID == nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	p, err := s.st.OSDProfileByID(r.Context(), *d.ProfileID)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	drivers, err := s.osdPlanDrivers(r.Context(), d, p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, dr := range drivers {
		if dr.ID == id {
			s.serveOSDFile(w, r, filepath.Join(s.osdDriversDir(), dr.SHA256), dr.FileName, "application/octet-stream")
			return
		}
	}
	apiError(w, http.StatusNotFound, "not_found")
}

// serveOSDFile serves a file with range support, so a broken download of a
// multi-gigabyte image resumes.
func (s *Server) serveOSDFile(w http.ResponseWriter, r *http.Request, path, name, ctype string) {
	f, err := os.Open(path)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// osdClientSHA is the hash of the shipped client, cached by modification time.
func (s *Server) osdClientSHA() (string, error) {
	fi, err := os.Stat(s.osdClientPath())
	if err != nil {
		return "", err
	}
	s.osd.uploadMu.Lock()
	defer s.osd.uploadMu.Unlock()
	if s.osd.clientMod.Equal(fi.ModTime()) && s.osd.clientSHA != "" {
		return s.osd.clientSHA, nil
	}
	sum, err := osdeploy.FileSHA256(s.osdClientPath())
	if err != nil {
		return "", err
	}
	s.osd.clientSHA, s.osd.clientMod = sum, fi.ModTime()
	return sum, nil
}

// osdEnrolled marks the deployment that made an enrollment token as completed
// once the new Windows installation's agent enrolled with it.
func (s *Server) osdEnrolled(ctx context.Context, tok store.EnrollmentToken, deviceID string) {
	if tok.CreatedBy != osdTokenCreator {
		return
	}
	d, err := s.st.CompleteOSDByToken(ctx, tok.ID, deviceID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("os deployment: complete", "err", err)
		}
		return
	}
	s.log.Info("os deployment completed", "hostname", d.Hostname, "device", deviceID)
	s.osdMigrationEnrolled(ctx, d, deviceID)
	s.osdPostInstall(ctx, deviceID)
}

// osdPostInstall hands the profile's Windows Server roles and features to
// the Windows Server module. A new server only counts as one after its first
// inventory, so until then the roles wait on the deployment and the
// inventory handler calls this again; housekeeping gives up after 7 days.
func (s *Server) osdPostInstall(ctx context.Context, deviceID string) {
	if !s.mods.On(modules.WindowsServer) {
		return
	}
	id, names, err := s.st.PendingOSDFeatures(ctx, deviceID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("os deployment: pending server roles", "err", err)
		}
		return
	}
	msg := "server roles and features queued"
	switch err := s.queueServerFeatures(ctx, deviceID, names); {
	case err == nil:
	case errors.Is(err, errNotServer):
		dev, derr := s.st.DeviceByID(ctx, deviceID)
		if derr != nil || dev.InventoryAt == nil {
			return // no inventory yet
		}
		msg = "server roles not installed: the device is not a Windows Server"
	case errors.Is(err, errInvalidFeatures):
		msg = "server roles not installed: invalid feature list"
	default:
		// Another change is still open, or a passing error: try again with
		// the next inventory.
		s.log.Info("os deployment: server roles wait", "device", deviceID, "err", err)
		return
	}
	if err := s.st.ClearOSDFeatures(ctx, id, msg); err != nil {
		s.log.Warn("os deployment: clear server roles", "err", err)
		return
	}
	s.log.Info("os deployment: "+msg, "device", deviceID, "features", names)
}
