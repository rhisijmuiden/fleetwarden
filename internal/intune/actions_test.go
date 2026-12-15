package intune

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDeviceAction(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/"+tenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599}`)
	})
	mux.HandleFunc("POST /graph/deviceManagement/managedDevices/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.PathValue("id")+" "+r.PathValue("action")+" "+string(body))
		mu.Unlock()
		if r.PathValue("id") == "denied" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":{"code":"Forbidden","message":"no"}}`)
			return
		}
		w.WriteHeader(204)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := New(Config{TenantID: tenant, ClientID: client, ClientSecret: "x", LoginURL: srv.URL + "/login", GraphURL: srv.URL + "/graph"})
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(context.Context, time.Duration) error { return nil }
	ctx := context.Background()
	for _, a := range []string{ActionSync, ActionReboot, ActionRetire, ActionWipe, ActionAutopilotReset} {
		if err := c.DeviceAction(ctx, "m1", a); err != nil {
			t.Fatalf("%s: %v", a, err)
		}
	}
	want := []string{
		"m1 syncDevice ",
		"m1 rebootNow ",
		"m1 retire ",
		`m1 wipe {"keepEnrollmentData":false,"keepUserData":false}`,
		`m1 wipe {"keepEnrollmentData":true,"keepUserData":false}`,
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s", strings.Join(calls, "\n"))
	}
	if err := c.DeviceAction(ctx, "denied", ActionSync); !Forbidden(err) {
		t.Errorf("forbidden: %v", err)
	}
	if err := c.DeviceAction(ctx, "a/b", ActionSync); err == nil {
		t.Error("an id with a slash was sent")
	}
	if err := c.DeviceAction(ctx, "m1", "explode"); err == nil {
		t.Error("unknown action")
	}
	if !DestructiveAction(ActionWipe) || DestructiveAction(ActionReboot) || ValidAction("x") {
		t.Error("action classes")
	}
}
