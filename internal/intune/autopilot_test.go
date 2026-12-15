package intune

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAutopilot is a Graph that imports devices: the first state read of an
// import answers pending, the next complete, unless the serial is OTHER,
// which ends in ZtdDeviceAssignedToOtherTenant.
type fakeAutopilot struct {
	mu       sync.Mutex
	imports  map[string]map[string]any
	polls    map[string]int
	deleted  []string
	updates  []map[string]string
	removed  []string
	nextID   int
	lastBody map[string]any
	posts    int      // POSTs of imports received
	lists    int      // reads of the import list
	faults   []string // per POST, in order: store503, drop (stored, no answer), throttle (429, not stored)
}

func newFakeAutopilot(t *testing.T) (*fakeAutopilot, *Client) {
	f := &fakeAutopilot{imports: map[string]map[string]any{}, polls: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/"+tenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599}`)
	})
	mux.HandleFunc("POST /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(400)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.posts++
		fault := ""
		if len(f.faults) > 0 {
			fault, f.faults = f.faults[0], f.faults[1:]
		}
		if fault == "throttle" {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		f.nextID++
		id := fmt.Sprintf("imp-%d", f.nextID)
		f.imports[id], f.lastBody = body, body
		body["id"] = id
		switch fault {
		case "store503":
			w.WriteHeader(503)
		case "drop":
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
		default:
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(body)
		}
	})
	mux.HandleFunc("GET /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.lists++
		list := []map[string]any{}
		for _, b := range f.imports {
			list = append(list, map[string]any{"id": b["id"], "importId": b["importId"], "serialNumber": b["serialNumber"]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": list})
	})
	mux.HandleFunc("GET /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id := r.PathValue("id")
		b, ok := f.imports[id]
		if !ok {
			w.WriteHeader(404)
			return
		}
		f.polls[id]++
		state := map[string]any{"deviceImportStatus": "pending", "deviceErrorCode": 0, "deviceErrorName": ""}
		if f.polls[id] > 1 {
			state["deviceImportStatus"] = "complete"
			if b["serialNumber"] == "OTHER" {
				state = map[string]any{"deviceImportStatus": "error", "deviceErrorCode": 808, "deviceErrorName": "ZtdDeviceAssignedToOtherTenant"}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "state": state})
	})
	mux.HandleFunc("DELETE /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.deleted = append(f.deleted, r.PathValue("id"))
		delete(f.imports, r.PathValue("id"))
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /graph/deviceManagement/windowsAutopilotDeviceIdentities/{id}/updateDeviceProperties", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["id"] = r.PathValue("id")
		f.mu.Lock()
		f.updates = append(f.updates, body)
		f.mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /graph/deviceManagement/windowsAutopilotDeviceIdentities/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "gone" {
			w.WriteHeader(404)
			return
		}
		f.mu.Lock()
		f.removed = append(f.removed, r.PathValue("id"))
		f.mu.Unlock()
		w.WriteHeader(200)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := New(Config{TenantID: tenant, ClientID: client, ClientSecret: "x", LoginURL: srv.URL + "/login", GraphURL: srv.URL + "/graph"})
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return f, c
}

func TestAutopilotImport(t *testing.T) {
	f, c := newFakeAutopilot(t)
	ctx := t.Context()

	if _, err := c.ImportAutopilot(ctx, AutopilotImport{Serial: "X", Hash: "not base64!"}); err != ErrBadHash {
		t.Errorf("bad hash: %v", err)
	}
	id, err := c.ImportAutopilot(ctx, AutopilotImport{Serial: "SER-1", Hash: "SGFzaA==", GroupTag: "Sales", AssignedUser: "a@b.nl"})
	if err != nil || id == "" {
		t.Fatalf("import: %q %v", id, err)
	}
	b := f.lastBody
	if b["@odata.type"] != "#microsoft.graph.importedWindowsAutopilotDeviceIdentity" || b["hardwareIdentifier"] != "SGFzaA==" ||
		b["groupTag"] != "Sales" || b["assignedUserPrincipalName"] != "a@b.nl" || b["serialNumber"] != "SER-1" ||
		b["state"].(map[string]any)["deviceImportStatus"] != "pending" {
		t.Errorf("body: %v", b)
	}
	// pending, then complete; then the imported record is deleted.
	for _, want := range []string{ImportPending, ImportComplete} {
		st, err := c.AutopilotImportState(ctx, id)
		if err != nil || st.Status != want {
			t.Fatalf("state: %+v %v, want %s", st, err, want)
		}
	}
	if err := c.DeleteAutopilotImport(ctx, id); err != nil || len(f.deleted) != 1 {
		t.Errorf("delete import: %v %v", err, f.deleted)
	}
	if err := c.DeleteAutopilotImport(ctx, id); err != nil {
		t.Errorf("delete twice: %v", err)
	}

	// Another tenant owns the device.
	id, _ = c.ImportAutopilot(ctx, AutopilotImport{Serial: "OTHER", Hash: "SGFzaA=="})
	c.AutopilotImportState(ctx, id) //nolint:errcheck
	st, err := c.AutopilotImportState(ctx, id)
	if err != nil || st.Status != ImportError || st.ErrorName != "ZtdDeviceAssignedToOtherTenant" || st.ErrorCode != 808 {
		t.Errorf("other tenant: %+v %v", st, err)
	}
	if txt := ImportErrorText(st.ErrorName); !strings.Contains(txt, "another organization") {
		t.Errorf("text: %s", txt)
	}

	hr, empty := "HR", ""
	if err := c.UpdateAutopilotProperties(ctx, "ap-1", &hr, nil); err != nil || len(f.updates) != 1 ||
		f.updates[0]["groupTag"] != "HR" || f.updates[0]["id"] != "ap-1" {
		t.Errorf("update: %v %v", err, f.updates)
	}
	if _, ok := f.updates[0]["userPrincipalName"]; ok {
		t.Errorf("missing user was sent: %v", f.updates)
	}
	if err := c.UpdateAutopilotProperties(ctx, "ap-1", nil, &empty); err != nil || len(f.updates) != 2 {
		t.Fatalf("clear user: %v %v", err, f.updates)
	}
	if v, ok := f.updates[1]["userPrincipalName"]; !ok || v != "" {
		t.Errorf("empty user not sent: %v", f.updates[1])
	}
	if _, ok := f.updates[1]["groupTag"]; ok {
		t.Errorf("missing tag was sent: %v", f.updates[1])
	}
	if err := c.DeleteAutopilotDevice(ctx, "ap-1"); err != nil || len(f.removed) != 1 {
		t.Errorf("delete device: %v %v", err, f.removed)
	}
	if err := c.DeleteAutopilotDevice(ctx, "gone"); err != nil {
		t.Errorf("delete missing device: %v", err)
	}
	if err := c.DeleteAutopilotDevice(ctx, "../managedDevices"); err == nil {
		t.Error("path in id accepted")
	}
}

// TestAutopilotImportOnce checks that a registration is imported once when
// a POST reached Graph but its answer got lost, and that the lookup is
// skipped where Graph certainly did not act.
func TestAutopilotImportOnce(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name      string
		faults    []string
		mayExist  bool
		preload   bool // an import with this importId exists at Graph
		posts     int  // POSTs Graph receives
		lookups   int  // reads of the import list
		imports   int  // imports at Graph afterwards
		wantError bool
	}{
		{name: "plain", posts: 1, imports: 1},
		{name: "stored then 503", faults: []string{"store503"}, posts: 1, lookups: 1, imports: 1},
		{name: "stored then connection lost", faults: []string{"drop"}, posts: 1, lookups: 1, imports: 1},
		{name: "throttled, then stored and 503", faults: []string{"throttle", "store503"}, posts: 2, lookups: 1, imports: 1},
		{name: "throttled: not stored, no lookup", faults: []string{"throttle", "throttle"}, posts: 3, imports: 1},
		{name: "earlier call reached Graph", mayExist: true, preload: true, posts: 0, lookups: 1, imports: 1},
		{name: "earlier call did not", mayExist: true, posts: 1, lookups: 1, imports: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFakeAutopilot(t)
			key := "3f0c3c4e-0000-4000-8000-000000000001"
			if tc.preload {
				f.imports["imp-pre"] = map[string]any{"id": "imp-pre", "importId": key, "serialNumber": "SER-1"}
			}
			f.faults = tc.faults
			id, err := c.ImportAutopilot(ctx, AutopilotImport{Serial: "SER-1", Hash: "SGFzaA==", ImportID: key, MayExist: tc.mayExist})
			if (err != nil) != tc.wantError || (err == nil && id == "") {
				t.Fatalf("import: %q %v", id, err)
			}
			if f.posts != tc.posts || f.lists != tc.lookups || len(f.imports) != tc.imports {
				t.Errorf("posts %d lookups %d imports %d, want %d %d %d", f.posts, f.lists, len(f.imports), tc.posts, tc.lookups, tc.imports)
			}
			if tc.preload && id != "imp-pre" {
				t.Errorf("id %q, want the existing import", id)
			}
			if !tc.preload && tc.posts > 0 && f.lastBody["importId"] != key {
				t.Errorf("importId not sent: %v", f.lastBody["importId"])
			}
		})
	}
	// Without an importId nothing is looked up (and nothing is safe).
	f, c := newFakeAutopilot(t)
	f.faults = []string{"store503"}
	if _, err := c.ImportAutopilot(ctx, AutopilotImport{Serial: "SER-1", Hash: "SGFzaA=="}); err != nil || f.lists != 0 || f.posts != 2 {
		t.Errorf("no import id: %v lists %d posts %d", err, f.lists, f.posts)
	}
}
