package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// Device management, part 2: the BIOS settings a device group asks for,
// per vendor, compared with what devices report and repaired with the BIOS
// administrator password FleetWarden keeps. And the password for BIOS
// updates on locked Dell and HP devices.

const (
	biosActionSettings  = "settings"
	maxBIOSSettingRules = 200
	// biosSettingsRetry is how long a device waits after a settings action
	// before the next automatic one: many settings only change after a
	// restart, and a refused change should not be retried every minute.
	biosSettingsRetry = 24 * time.Hour
)

var biosVendors = []string{"dell", "hp", "lenovo"}

// Setting states.
const (
	biosSettingOK       = "ok"       // the device has the value
	biosSettingDiffers  = "differs"  // it has another value: can be changed
	biosSettingMissing  = "missing"  // the device has no such setting
	biosSettingReadOnly = "readonly" // it differs but cannot be changed
	biosSettingInvalid  = "invalid"  // the value is not one the device offers
)

// biosSettingState compares one setting of a group with a device.
type biosSettingState struct {
	Name    string   `json:"name"`
	Want    string   `json:"want"`
	Have    string   `json:"have"`
	Status  string   `json:"status"`
	Options []string `json:"options,omitempty"`
	// device spelling of the name and value, for the change
	devName, devValue string
}

// biosNameKey makes names comparable: vendors and the Linux drivers differ
// in case, spaces and underscores.
func biosNameKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r != ' ' && r != '_' && r != '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// biosCompare compares a device's report with the group's settings for its
// vendor.
func biosCompare(rep agentproto.BIOSReport, rules []store.BIOSSettingRule) []biosSettingState {
	byName := map[string]agentproto.BIOSSetting{}
	for _, st := range rep.Settings {
		byName[biosNameKey(st.Name)] = st
	}
	out := []biosSettingState{}
	for _, r := range rules {
		if r.Vendor != rep.Vendor {
			continue
		}
		s := biosSettingState{Name: r.Name, Want: r.Value}
		st, ok := byName[biosNameKey(r.Name)]
		switch {
		case !ok:
			s.Status = biosSettingMissing
		case strings.EqualFold(strings.TrimSpace(st.Value), strings.TrimSpace(r.Value)):
			s.Have, s.Status = st.Value, biosSettingOK
		default:
			s.Have, s.Options, s.devName, s.devValue = st.Value, st.Options, st.Name, r.Value
			s.Status = biosSettingDiffers
			if len(st.Options) > 0 {
				i := slices.IndexFunc(st.Options, func(o string) bool { return strings.EqualFold(strings.TrimSpace(o), strings.TrimSpace(r.Value)) })
				if i < 0 {
					s.Status = biosSettingInvalid
				} else {
					s.devValue = st.Options[i]
				}
			}
			// A name or option the agent would refuse cannot be set.
			if s.Status == biosSettingDiffers && (!agentproto.BIOSSettingNameRE.MatchString(s.devName) ||
				!agentproto.BIOSSettingValueRE.MatchString(s.devValue)) {
				s.Status = biosSettingInvalid
			}
			if st.ReadOnly {
				s.Status = biosSettingReadOnly
			}
		}
		out = append(out, s)
	}
	return out
}

// biosChanges are the changes that bring a device in line.
func biosChanges(states []biosSettingState) []agentproto.BIOSSettingValue {
	var out []agentproto.BIOSSettingValue
	for _, s := range states {
		if s.Status == biosSettingDiffers {
			out = append(out, agentproto.BIOSSettingValue{Name: s.devName, Value: s.devValue})
		}
	}
	return out
}

func decodeBIOSReport(raw json.RawMessage) agentproto.BIOSReport {
	var rep agentproto.BIOSReport
	_ = json.Unmarshal(raw, &rep)
	return rep
}

// biosDeviceSettings is the settings state of one device of a group.
type biosDeviceSettings struct {
	DeviceID      string             `json:"deviceId"`
	Hostname      string             `json:"hostname"`
	Vendor        string             `json:"vendor"`
	State         string             `json:"state"` // ok, differs, none (no settings for its vendor)
	Differs       int                `json:"differs"`
	Problems      int                `json:"problems"` // missing, read-only or invalid
	Locked        bool               `json:"locked"`
	PasswordKnown bool               `json:"passwordKnown"`
	Settings      []biosSettingState `json:"settings"`
}

func biosDeviceState(d store.BIOSGroupDevice, rules []store.BIOSSettingRule) biosDeviceSettings {
	states := biosCompare(decodeBIOSReport(d.Report), rules)
	out := biosDeviceSettings{DeviceID: d.DeviceID, Hostname: d.Hostname, Vendor: d.Vendor, Settings: states,
		Locked: d.Admin != nil && *d.Admin, PasswordKnown: d.HasActive, State: "none"}
	if len(states) > 0 {
		out.State = biosSettingOK
	}
	for _, s := range states {
		switch s.Status {
		case biosSettingDiffers:
			out.Differs++
			out.State = biosSettingDiffers
		case biosSettingOK:
		default:
			out.Problems++
		}
	}
	return out
}

// biosKnownSetting is a setting the group's devices of a vendor have, to
// choose from in the editor.
type biosKnownSetting struct {
	Name    string   `json:"name"`
	Options []string `json:"options,omitempty"`
}

type biosSettingsView struct {
	GroupID        int64                         `json:"groupId"`
	GroupName      string                        `json:"groupName"`
	SettingsRepair bool                          `json:"settingsRepair"`
	Rules          []store.BIOSSettingRule       `json:"rules"`
	Devices        []biosDeviceSettings          `json:"devices"`
	Known          map[string][]biosKnownSetting `json:"known"`
}

func (s *Server) handleBIOSSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.scope(r).Allows(id) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	ctx := r.Context()
	pol, err := s.st.BIOSPolicyOf(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	rules, err := s.st.BIOSSettingRules(ctx, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	devices, err := s.st.BIOSGroupDevices(ctx, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := biosSettingsView{GroupID: id, GroupName: pol.GroupName, SettingsRepair: pol.SettingsRepair, Rules: rules,
		Devices: []biosDeviceSettings{}, Known: map[string][]biosKnownSetting{}}
	seen := map[string]bool{}
	for _, d := range devices {
		out.Devices = append(out.Devices, biosDeviceState(d, rules))
		for _, st := range decodeBIOSReport(d.Report).Settings {
			k := d.Vendor + "\x00" + biosNameKey(st.Name)
			if st.ReadOnly || seen[k] || !agentproto.BIOSSettingNameRE.MatchString(st.Name) || len(out.Known[d.Vendor]) >= 1000 {
				continue
			}
			seen[k] = true
			out.Known[d.Vendor] = append(out.Known[d.Vendor], biosKnownSetting{Name: st.Name, Options: st.Options})
		}
	}
	for v := range out.Known {
		slices.SortFunc(out.Known[v], func(a, b biosKnownSetting) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type biosSettingsReq struct {
	SettingsRepair bool                    `json:"settingsRepair"`
	Rules          []store.BIOSSettingRule `json:"rules"`
}

func (s *Server) handleSaveBIOSSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.scope(r).Allows(id) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	var req biosSettingsReq
	if !decode(w, r, &req) {
		return
	}
	if len(req.Rules) > maxBIOSSettingRules {
		apiError(w, http.StatusBadRequest, "too_many_settings")
		return
	}
	seen := map[string]bool{}
	rules := make([]store.BIOSSettingRule, 0, len(req.Rules))
	for _, rule := range req.Rules {
		rule.Name, rule.Value = strings.TrimSpace(rule.Name), strings.TrimSpace(rule.Value)
		if !slices.Contains(biosVendors, rule.Vendor) {
			apiError(w, http.StatusBadRequest, "invalid_vendor")
			return
		}
		if !agentproto.BIOSSettingNameRE.MatchString(rule.Name) || !agentproto.BIOSSettingValueRE.MatchString(rule.Value) || rule.Value == "" {
			apiError(w, http.StatusBadRequest, "invalid_bios_setting")
			return
		}
		k := rule.Vendor + "\x00" + biosNameKey(rule.Name)
		if seen[k] {
			apiError(w, http.StatusBadRequest, "duplicate_bios_setting")
			return
		}
		seen[k] = true
		rules = append(rules, rule)
	}
	pol, err := s.st.BIOSPolicyOf(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, _ := currentUser(r)
	if err := s.st.SaveBIOSSettingRules(r.Context(), id, req.SettingsRepair, rules, u.Username); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "bios.settings.rules", pol.GroupName, true, map[string]any{"settings": len(rules), "repair": req.SettingsRepair})
	s.handleBIOSSettings(w, r)
}

// biosSettingsChanges returns what a settings action for a device would
// change, or an API error code.
func (s *Server) biosSettingsChanges(ctx context.Context, groupID int64, db store.DeviceBIOS, hasActive bool) ([]agentproto.BIOSSettingValue, string, error) {
	rules, err := s.st.BIOSSettingRules(ctx, groupID)
	if err != nil {
		return nil, "", err
	}
	changes := biosChanges(biosCompare(decodeBIOSReport(db.Report), rules))
	switch {
	case len(changes) == 0:
		return nil, "no_setting_changes", nil
	case db.Admin == nil:
		return nil, "state_unknown", nil
	case *db.Admin && !hasActive:
		return nil, "password_unknown", nil
	}
	return changes, "", nil
}

// applyBIOSSettings starts settings actions on devices of groups that
// repair their settings automatically.
func (s *Server) applyBIOSSettings(ctx context.Context, budget int) error {
	if budget <= 0 {
		return nil
	}
	list, err := s.st.BIOSRepairDevices(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	rules := map[int64][]store.BIOSSettingRule{}
	for _, d := range list {
		if budget <= 0 {
			break
		}
		if d.HasPending || d.Denied || d.Admin == nil || (*d.Admin && !d.HasActive) {
			continue
		}
		if d.LastSettings != nil && now.Sub(*d.LastSettings) < biosSettingsRetry {
			continue
		}
		if !s.hub.online(d.DeviceID) {
			continue
		}
		rs, ok := rules[d.GroupID]
		if !ok {
			if rs, err = s.st.BIOSSettingRules(ctx, d.GroupID); err != nil {
				return err
			}
			rules[d.GroupID] = rs
		}
		changes := biosChanges(biosCompare(decodeBIOSReport(d.Report), rs))
		if len(changes) == 0 {
			continue
		}
		raw, _ := json.Marshal(changes)
		a, err := s.st.CreateBIOSAction(ctx, store.BIOSActionCreate{DeviceID: d.DeviceID, Action: biosActionSettings, Trigger: "policy",
			RequestedBy: "policy", Settings: raw})
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		budget--
		s.sendBIOSAction(ctx, a)
		_ = s.st.Audit(ctx, auditSystem("bios.settings", d.Hostname, true, map[string]any{"action": a.ID, "trigger": "policy",
			"settings": len(changes)}))
	}
	return nil
}

// cleanBIOSResults keeps what an agent reports per setting within bounds.
func cleanBIOSResults(in []agentproto.BIOSSettingResult) []agentproto.BIOSSettingResult {
	out := []agentproto.BIOSSettingResult{}
	for i, r := range in {
		if i >= maxBIOSSettingRules {
			break
		}
		out = append(out, agentproto.BIOSSettingResult{Name: cleanText(r.Name, 100), OK: r.OK, Code: cleanBIOSCode(r.Code),
			Message: cleanText(r.Message, 300)})
	}
	return out
}

func cleanBIOSCode(code string) string {
	switch code {
	case "", agentproto.BIOSCodeAccessDenied, agentproto.BIOSCodeNotSupported, agentproto.BIOSCodeFirstPassword, agentproto.BIOSCodeBusy,
		agentproto.BIOSCodeNoInterface, agentproto.BIOSCodeInvalid, agentproto.BIOSCodeInvalidValue, agentproto.BIOSCodeUnknownName:
		return code
	}
	return ""
}

// withBIOSPassword gives Dell and HP BIOS updates the device's BIOS
// administrator password, so a locked device can be flashed. Without a
// known password the update goes as it is (and fails if the BIOS asks).
func (s *Server) withBIOSPassword(ctx context.Context, deviceID string, drivers []agentproto.DriverInstall) []agentproto.DriverInstall {
	need := slices.ContainsFunc(drivers, biosUpdateNeedsPassword)
	if !need || s.box == nil || !s.mods.On(modules.DeviceMgmt) {
		return drivers
	}
	// Only a locked BIOS needs it.
	if db, err := s.st.DeviceBIOS(ctx, deviceID); err != nil || db.Admin == nil || !*db.Admin {
		return drivers
	}
	p, err := s.st.ActiveBIOSPassword(ctx, deviceID)
	if err != nil {
		return drivers
	}
	pw, err := s.box.Open(p.Password())
	if err != nil {
		s.log.Warn("bios password for update", "device", deviceID, "err", err)
		return drivers
	}
	out := slices.Clone(drivers)
	var ids []string
	for i := range out {
		if biosUpdateNeedsPassword(out[i]) {
			out[i].BIOSPassword = pw
			ids = append(ids, out[i].ID)
		}
	}
	_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("bios.password.update", deviceID, true, map[string]any{"password": p.ID,
		"updates": ids}))
	return out
}

func biosUpdateNeedsPassword(d agentproto.DriverInstall) bool {
	return d.Kind == agentproto.DriverKindFirmware && (d.Installer == agentproto.InstallerDell || d.Installer == agentproto.InstallerHP)
}
