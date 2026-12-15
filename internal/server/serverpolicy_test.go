//go:build linux

package server

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// Policies that target one kind of device: server hardening only for
// servers, and configurations that reach only devices of their kind.
func TestServerPolicies(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Datacenter", UpdateRing: 1}, &grp)

	// Two devices of the group: a server and a workstation. Their agents run
	// once, so no later inventory changes the kind back.
	_, info := e.createToken(admin, grp.ID)
	ids := map[string]string{}
	for _, name := range []string{"SRV-FS1", "PC-001"} {
		a := newTestAgent(t, e, info.Token, name, true)
		a.MachineID = "machine-" + name
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := a.Run(ctx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cancel()
		var list deviceList
		admin.do("GET", "/api/v1/devices?search="+name, nil, &list)
		if list.Total != 1 {
			t.Fatalf("%s: %+v", name, list)
		}
		ids[name] = list.Items[0].ID
	}
	conn, err := pgx.Connect(context.Background(), os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for name, kind := range map[string]string{"SRV-FS1": "server", "PC-001": "workstation"} {
		if _, err := conn.Exec(context.Background(), "UPDATE devices SET platform = 'windows', kind = $2 WHERE id::text = $1", ids[name], kind); err != nil {
			t.Fatal(err)
		}
	}

	var list epPolicyList
	admin.do("GET", "/api/v1/endpoint/policies", nil, &list)
	found := false
	for _, st := range list.Steps {
		if st.Key == "serverHardening" {
			found = len(st.Kinds) == 1 && st.Kinds[0] == "server" && st.Module == "windows-server" && st.Available
		}
	}
	if !found {
		t.Fatalf("server hardening step: %+v", list.Steps)
	}

	hardening := map[string]any{"smbSigning": true, "ntlmv2Only": true, "rdpNla": true}
	bad := []struct {
		name, kind, code string
	}{
		{"every device", "", "step_wrong_kind"},
		{"workstations", "workstation", "step_wrong_kind"},
		{"hypervisors", "hypervisor", "invalid_device_kind"},
	}
	for _, b := range bad {
		var er struct{ Error, Detail string }
		body := map[string]any{"name": "x", "platform": "windows", "deviceKind": b.kind, "answers": map[string]any{"serverHardening": hardening}}
		if code := admin.do("POST", "/api/v1/endpoint/policies", body, &er); code != 400 || er.Error != b.code {
			t.Errorf("%s: %d %+v", b.name, code, er)
		}
	}

	srv := map[string]any{"name": "Server baseline", "platform": "windows", "deviceKind": "server", "groupIds": []int64{grp.ID}, "answers": map[string]any{
		"serverHardening":  hardening,
		"securityBaseline": map[string]any{"firewallOn": true},
	}}
	var sp store.EndpointPolicy
	if code := admin.do("POST", "/api/v1/endpoint/policies", srv, &sp); code != 201 || sp.DeviceKind != "server" || len(sp.ConfigIDs) != 2 || sp.Devices != 1 {
		t.Fatalf("server policy: %d %+v", code, sp)
	}
	var c store.Configuration
	admin.do("GET", fmt.Sprintf("/api/v1/configurations/%d", sp.ConfigIDs[0]), nil, &struct {
		Configuration *store.Configuration `json:"configuration"`
	}{&c})
	if c.DeviceKind != "server" || c.Devices != 1 {
		t.Errorf("configuration of the server policy: %+v", c)
	}
	var pv epPolicyView
	admin.do("GET", fmt.Sprintf("/api/v1/endpoint/policies/%d", sp.ID), nil, &pv)
	if len(pv.Devices) != 1 || pv.Devices[0].DeviceID != ids["SRV-FS1"] {
		t.Errorf("devices of the server policy: %+v", pv.Devices)
	}

	// The device kind survives an update without deviceKind.
	delete(srv, "deviceKind")
	srv["description"] = "Microsoft baseline settings"
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/endpoint/policies/%d", sp.ID), srv, &sp); code != 200 || sp.DeviceKind != "server" {
		t.Errorf("update: %d %+v", code, sp)
	}

	// A workstation policy reaches only the workstation; one for every
	// device reaches both.
	for kind, want := range map[string]int{"workstation": 1, "": 2} {
		var p store.EndpointPolicy
		body := map[string]any{"name": "Power " + kind, "platform": "windows", "deviceKind": kind, "groupIds": []int64{grp.ID},
			"answers": map[string]any{"power": map[string]any{"monitorAc": 10}}}
		if code := admin.do("POST", "/api/v1/endpoint/policies", body, &p); code != 201 || p.Devices != want || p.DeviceKind != kind {
			t.Errorf("policy for %q: %d %+v", kind, code, p)
		}
	}

	// What the agents get.
	configs, err := e.srv.st.EnabledConfigurations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	count := func(kind string) (n int, hardened bool) {
		for _, it := range configPolicyFor(configs, []int64{grp.ID}, "windows", kind).Items {
			n++
			if it.Type == agentproto.ConfigRegistry && it.Name == "Server baseline · Server hardening" {
				hardened = true
			}
		}
		return
	}
	if n, h := count("server"); n != 3 || !h {
		t.Errorf("server gets %d configurations, hardening %v", n, h)
	}
	if n, h := count("workstation"); n != 2 || h {
		t.Errorf("workstation gets %d configurations, hardening %v", n, h)
	}

	// With the Windows Server module off the step is refused.
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"windows-server": false}}, nil)
	var er struct{ Error, Detail string }
	srv["name"] = "Another"
	srv["deviceKind"] = "server"
	if code := admin.do("POST", "/api/v1/endpoint/policies", srv, &er); code != 400 || er.Error != "module_disabled" || er.Detail != "serverHardening" {
		t.Errorf("module off: %d %+v", code, er)
	}
}
