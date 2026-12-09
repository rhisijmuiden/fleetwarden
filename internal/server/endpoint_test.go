//go:build linux

package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestEndpointPolicies(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Kiosks", UpdateRing: 1}, &grp)

	var list epPolicyList
	if code := admin.do("GET", "/api/v1/endpoint/policies", nil, &list); code != 200 || len(list.Items) != 0 || len(list.Steps) < 8 {
		t.Fatalf("empty list: %d %+v", code, list)
	}

	bad := []struct {
		name string
		body map[string]any
		code string
		step string
	}{
		{"no steps", map[string]any{"name": "x", "platform": "linux", "answers": map[string]any{}}, "no_steps", ""},
		{"unknown step", map[string]any{"name": "x", "platform": "linux", "answers": map[string]any{"teleport": map[string]any{}}}, "invalid_step", "teleport"},
		{"windows step on linux", map[string]any{"name": "x", "platform": "linux", "answers": map[string]any{"workstation": map[string]any{"look": map[string]any{"theme": "dark"}}}}, "invalid_step", "workstation"},
		{"phones on linux", map[string]any{"name": "x", "platform": "linux", "answers": map[string]any{"deviceControl": map[string]any{"phones": "block"}}}, "invalid_step", "deviceControl"},
		{"bitlocker storage on linux", map[string]any{"name": "x", "platform": "linux", "answers": map[string]any{"deviceControl": map[string]any{"removableStorage": "encrypted"}}}, "invalid_step", "deviceControl"},
		{"empty device control", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"deviceControl": map[string]any{}}}, "invalid_step", "deviceControl"},
		{"bad theme", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"workstation": map[string]any{"look": map[string]any{"theme": "pink"}}}}, "invalid_theme", "workstation"},
		{"bad wallpaper", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"workstation": map[string]any{"wallpaper": "http://evil/x.jpg"}}}, "invalid_wallpaper", "workstation"},
		{"bitlocker fixed only", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"bitlocker": map[string]any{"encryptFixed": true}}}, "bitlocker_needs_os", "bitlocker"},
		{"bitlocker method", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"bitlocker": map[string]any{"encryptOs": true, "method": "rot13"}}}, "invalid_bitlocker_method", "bitlocker"},
		{"shortcut name", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"workstation": map[string]any{"look": map[string]any{"shortcuts": []any{map[string]any{"name": `a\b`, "target": "https://x.nl"}}}}}}, "invalid_shortcut_name", "workstation"},
		{"shortcut target", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"workstation": map[string]any{"look": map[string]any{"shortcuts": []any{map[string]any{"name": "App", "target": "notepad.exe"}}}}}}, "invalid_shortcut_target", "workstation"},
		{"shortcut twice", map[string]any{"name": "x", "platform": "windows", "answers": map[string]any{"workstation": map[string]any{"look": map[string]any{"shortcuts": []any{
			map[string]any{"name": "Intranet", "target": "https://intra.example"}, map[string]any{"name": "intranet", "target": `C:\x.exe`}}}}}}, "duplicate_shortcut", "workstation"},
		{"unknown group", map[string]any{"name": "x", "platform": "linux", "groupIds": []int64{9999}, "answers": map[string]any{"deviceControl": map[string]any{"removableStorage": "block"}}}, "unknown_group", ""},
	}
	for _, b := range bad {
		var er struct{ Error, Detail string }
		if code := admin.do("POST", "/api/v1/endpoint/policies", b.body, &er); code != 400 || er.Error != b.code || er.Detail != b.step {
			t.Errorf("%s: %d %+v", b.name, code, er)
		}
	}

	// The preview shows the configurations a Windows workstation policy makes.
	win := map[string]any{"name": "Standard workstation", "platform": "windows", "template": "workstation", "answers": map[string]any{
		"deviceControl":    map[string]any{"removableStorage": "encrypted", "phones": "readonly", "disableAutorun": true},
		"securityBaseline": map[string]any{"defenderRealtime": true, "firewallOn": true},
		"workstation":      map[string]any{"wallpaper": `\\fs01\brand\wall.jpg`, "lockMinutes": 10, "look": map[string]any{"theme": "dark", "taskbarAlign": "left", "icons": map[string]any{"thisPc": true}}},
		"power":            map[string]any{"monitorAc": 15},
	}}
	// BitLocker and shortcuts compile too (checked here, left out of the
	// policy below so its counts stay as they are).
	extra := map[string]any{"name": "Encrypted", "platform": "windows", "answers": map[string]any{
		"bitlocker":   map[string]any{"encryptOs": true, "encryptFixed": true, "usedSpaceOnly": true},
		"workstation": map[string]any{"look": map[string]any{"shortcuts": []any{map[string]any{"name": "Intranet", "target": "https://intra.example"}, map[string]any{"name": "Notepad", "target": `%WINDIR%\notepad.exe`}}}},
	}}
	var epv struct{ Items []epPreviewItem }
	if code := admin.do("POST", "/api/v1/endpoint/preview", extra, &epv); code != 200 || len(epv.Items) != 2 || epv.Items[0].Type != "bitlocker" || epv.Items[1].Type != "workstation" {
		t.Fatalf("bitlocker preview: %d %+v", code, epv)
	}
	var pv struct{ Items []epPreviewItem }
	if code := admin.do("POST", "/api/v1/endpoint/preview", win, &pv); code != 200 || len(pv.Items) != 5 || pv.Items[0].Name != "Standard workstation · Device control" ||
		pv.Items[0].Type != "devicecontrol" || pv.Items[1].Type != "registry" || pv.Items[3].Name != "Standard workstation · Desktop look" {
		t.Fatalf("preview: %d %+v", code, pv)
	}
	var wp store.EndpointPolicy
	if code := admin.do("POST", "/api/v1/endpoint/policies", win, &wp); code != 201 || len(wp.ConfigIDs) != 5 || wp.ProfileID == nil {
		t.Fatalf("create windows policy: %d %+v", code, wp)
	}
	if code := admin.do("POST", "/api/v1/endpoint/policies", win, nil); code != 409 {
		t.Errorf("duplicate policy: %d", code)
	}

	// Its configurations and profile change only through the policy.
	cid := wp.ConfigIDs[0]
	var er struct{ Error string }
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/configurations/%d", cid), map[string]any{"name": "mine", "settings": map[string]any{"removableStorage": "block"}}, &er); code != 409 || er.Error != "managed_by_policy" {
		t.Errorf("edit managed configuration: %d %+v", code, er)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/configurations/%d", cid), nil, nil); code != 409 {
		t.Errorf("delete managed configuration: %d", code)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/config-profiles/%d", *wp.ProfileID), nil, nil); code != 409 {
		t.Errorf("delete managed profile: %d", code)
	}
	if code := admin.do("POST", "/api/v1/config-profiles", map[string]any{"name": "Sneaky", "configIds": []int64{cid}}, nil); code != 409 {
		t.Errorf("managed configuration in another profile: %d", code)
	}

	// A Linux policy that blocks USB storage reaches a device of its group.
	lin := map[string]any{"name": "Kiosk lockdown", "platform": "linux", "groupIds": []int64{grp.ID}, "answers": map[string]any{
		"deviceControl": map[string]any{"removableStorage": "block", "optical": "block"}}}
	var lp store.EndpointPolicy
	if code := admin.do("POST", "/api/v1/endpoint/policies", lin, &lp); code != 201 || len(lp.ConfigIDs) != 1 {
		t.Fatalf("create linux policy: %d %+v", code, lp)
	}
	_, info := e.createToken(admin, grp.ID)
	root := t.TempDir()
	a := newTestAgent(t, e, info.Token, "LNX-KIOSK1", false)
	a.Config = agent.NewUnixConfigBackend(root, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "LNX-KIOSK1")

	view := func() epPolicyView {
		var v epPolicyView
		if code := admin.do("GET", fmt.Sprintf("/api/v1/endpoint/policies/%d", lp.ID), nil, &v); code != 200 {
			t.Fatalf("policy: %d", code)
		}
		return v
	}
	waitFor(t, "policy compliant", func() bool {
		v := view()
		return len(v.Devices) == 1 && v.Devices[0].State == "compliant" && v.Policy.Compliant == 1
	})
	if v := view(); v.Devices[0].DeviceID != d.ID || !v.Devices[0].Online {
		t.Errorf("device state: %+v", v.Devices[0])
	}
	modprobe := filepath.Join(root, "etc/modprobe.d/fleetwarden-devicecontrol.conf")
	if raw, err := os.ReadFile(modprobe); err != nil || !strings.Contains(string(raw), "install usb_storage /bin/false") || !strings.Contains(string(raw), "install sr_mod /bin/false") {
		t.Fatalf("modprobe file: %s %v", raw, err)
	}

	// Read-only USB storage instead: the module file goes, a udev rule comes.
	lin["answers"] = map[string]any{"deviceControl": map[string]any{"removableStorage": "readonly"}}
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/endpoint/policies/%d", lp.ID), lin, &lp); code != 200 || len(lp.ConfigIDs) != 1 {
		t.Fatalf("update: %d %+v", code, lp)
	}
	udev := filepath.Join(root, "etc/udev/rules.d/80-fleetwarden-devicecontrol.rules")
	waitFor(t, "udev rule", func() bool {
		raw, err := os.ReadFile(udev)
		_, gone := os.Stat(modprobe)
		return err == nil && strings.Contains(string(raw), "blockdev --setro") && os.IsNotExist(gone)
	})
	var c store.Configuration
	admin.do("GET", fmt.Sprintf("/api/v1/configurations/%d", lp.ConfigIDs[0]), nil, &struct {
		Configuration *store.Configuration `json:"configuration"`
	}{&c})
	if c.Revision != 2 || c.PolicyID == nil || *c.PolicyID != lp.ID {
		t.Errorf("configuration after the change: %+v", c)
	}

	// Read-only users see policies without answers and cannot change them.
	ro := e.newUserClient(admin, "reader", "readonly")
	var roList epPolicyList
	if code := ro.do("GET", "/api/v1/endpoint/policies", nil, &roList); code != 200 || len(roList.Items) != 2 || len(roList.Items[0].Answers) != 0 {
		t.Errorf("readonly list: %d %+v", code, roList)
	}
	if code := ro.do("PUT", fmt.Sprintf("/api/v1/endpoint/policies/%d", lp.ID), lin, nil); code != 403 {
		t.Errorf("readonly update: %d", code)
	}

	// Deleting the policy removes its configurations, and the agent its rule.
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/endpoint/policies/%d", lp.ID), nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := admin.do("GET", fmt.Sprintf("/api/v1/configurations/%d", lp.ConfigIDs[0]), nil, nil); code != 404 {
		t.Errorf("configuration of a deleted policy: %d", code)
	}
	waitFor(t, "udev rule removed", func() bool {
		_, err := os.Stat(udev)
		return os.IsNotExist(err)
	})

	// Modules: with Security off its steps are not offered or accepted;
	// with Endpoint Management off the API is gone.
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"security": false}}, nil); code != 200 && code != 204 {
		t.Fatalf("security off: %d", code)
	}
	var offList epPolicyList
	admin.do("GET", "/api/v1/endpoint/policies", nil, &offList)
	for _, st := range offList.Steps {
		if st.Available == (st.Module == "security") {
			t.Errorf("step %s with security off: %+v", st.Key, st)
		}
	}
	var er2 struct{ Error, Detail string }
	sec := map[string]any{"name": "Sec", "platform": "windows", "answers": map[string]any{"securityBaseline": map[string]any{"firewallOn": true}}}
	if code := admin.do("POST", "/api/v1/endpoint/policies", sec, &er2); code != 400 || er2.Detail != "securityBaseline" {
		t.Errorf("security step with the module off: %d %+v", code, er2)
	}
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"security": true, "endpoint-management": false}}, nil)
	if code := admin.do("GET", "/api/v1/endpoint/policies", nil, &er2); code != 404 || er2.Error != "module_disabled" {
		t.Errorf("module off: %d %+v", code, er2)
	}
}
