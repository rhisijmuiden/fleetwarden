package intune

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	tenant = "11111111-2222-3333-4444-555555555555"
	client = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

// fakeMicrosoft serves a token endpoint and a Graph with two pages of
// managed devices (the second page answers 429 once) and Autopilot.
type fakeMicrosoft struct {
	srv        *httptest.Server
	tokens     atomic.Int32
	throttled  atomic.Bool
	lastForm   atomic.Value // url.Values of the last token request
	denyPilot  bool
	wantSecret string
	// rejectSelect makes the Autopilot list answer 400 to $select;
	// pilotSelect and pilotFull count the calls with and without it.
	rejectSelect bool
	pilotSelect  atomic.Int32
	pilotFull    atomic.Int32
}

func newFake(t *testing.T) *fakeMicrosoft {
	f := &fakeMicrosoft{wantSecret: "s3cret"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/"+tenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.lastForm.Store(r.PostForm)
		ok := r.PostForm.Get("client_secret") == f.wantSecret || r.PostForm.Get("client_assertion") != ""
		if r.PostForm.Get("client_id") != client || !ok {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.\r\nTrace ID: x"}`)
			return
		}
		f.tokens.Add(1)
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599,"token_type":"Bearer"}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/managedDevices", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Query().Get("page") == "2" {
			if !f.throttled.Swap(true) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(429)
				return
			}
			fmt.Fprint(w, `{"value":[{"id":"m2","serialNumber":"default string","deviceName":"VM"}]}`)
			return
		}
		if r.URL.Query().Get("$top") == "" && !strings.Contains(r.URL.Query().Get("$filter"), "Windows") {
			t.Errorf("no Windows filter: %s", r.URL.RawQuery)
		}
		fmt.Fprintf(w, `{"value":[{"id":"m1","serialNumber":" 5cg123 ","deviceName":"PC-01","complianceState":"compliant",
			"lastSyncDateTime":"2026-12-01T10:00:00Z","enrolledDateTime":"0001-01-01T00:00:00Z"}],
			"@odata.nextLink":"%s/graph/deviceManagement/managedDevices?page=2"}`, f.srv.URL)
	})
	mux.HandleFunc("GET /graph/deviceManagement/windowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		if f.denyPilot {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":{"code":"Forbidden","message":"no"}}`)
			return
		}
		if sel := r.URL.Query().Get("$select"); sel != "" {
			f.pilotSelect.Add(1)
			if f.rejectSelect {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"code":"BadRequest","message":"$select not supported"}}`)
				return
			}
			if !strings.Contains(sel, "serialNumber") || !strings.Contains(sel, "groupTag") {
				t.Errorf("autopilot $select: %s", sel)
			}
		} else if r.URL.Query().Get("$top") == "" {
			f.pilotFull.Add(1)
		}
		fmt.Fprint(w, `{"value":[{"id":"a1","serialNumber":"5CG123","groupTag":"Sales","enrollmentState":"enrolled"},
			{"id":"a2","serialNumber":"XYZ","groupTag":"","enrollmentState":"notContacted"}]}`)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMicrosoft) client(t *testing.T, cfg Config) *Client {
	cfg.TenantID, cfg.ClientID = tenant, client
	cfg.LoginURL, cfg.GraphURL = f.srv.URL+"/login", f.srv.URL+"/graph"
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestSyncWithSecret(t *testing.T) {
	f := newFake(t)
	c := f.client(t, Config{ClientSecret: "s3cret"})
	md, err := c.ManagedDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(md) != 2 || md[0].ID != "m1" || md[1].ID != "m2" || !f.throttled.Load() {
		t.Fatalf("paging: %+v", md)
	}
	ap, err := c.AutopilotDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if f.tokens.Load() != 1 {
		t.Errorf("token not cached: %d requests", f.tokens.Load())
	}
	rows := Merge(md, ap)
	if len(rows) != 3 {
		t.Fatalf("rows: %+v", rows)
	}
	byKey := map[string]Device{}
	for _, r := range rows {
		byKey[r.Key] = r
	}
	pc := byKey["5CG123"]
	if pc.IntuneID != "m1" || pc.AutopilotID != "a1" || pc.GroupTag != "Sales" || pc.EnrolledDateTime != nil || pc.LastSyncDateTime == nil {
		t.Errorf("merged: %+v", pc)
	}
	if byKey["intune:m2"].IntuneID != "m2" || byKey["XYZ"].IntuneID != "" || byKey["XYZ"].AutopilotID != "a2" {
		t.Errorf("rows: %+v", byKey)
	}

	if f.pilotSelect.Load() != 1 || f.pilotFull.Load() != 0 {
		t.Errorf("autopilot read with $select %d, full %d", f.pilotSelect.Load(), f.pilotFull.Load())
	}
}

// Graph refusing $select on the Autopilot list: the full objects are read,
// and later calls skip the refused attempt.
func TestAutopilotSelectFallback(t *testing.T) {
	f := newFake(t)
	f.rejectSelect = true
	c := f.client(t, Config{ClientSecret: "s3cret"})
	for range 2 {
		ap, err := c.AutopilotDevices(t.Context())
		if err != nil || len(ap) != 2 || ap[0].GroupTag != "Sales" {
			t.Fatalf("fallback: %+v %v", ap, err)
		}
	}
	if f.pilotSelect.Load() != 1 || f.pilotFull.Load() != 2 {
		t.Errorf("calls with $select %d, full %d", f.pilotSelect.Load(), f.pilotFull.Load())
	}
	f.denyPilot = true
	if _, err := c.AutopilotDevices(t.Context()); !Forbidden(err) {
		t.Errorf("forbidden: %v", err)
	}
}

func TestNormalSerial(t *testing.T) {
	for in, want := range map[string]string{
		" 5cg123 ": "5CG123", "\t5Cg-1x\r\n": "5CG-1X", "Default string": "", "To be filled by O.E.M.": "",
		"system serial number": "", "0": "", "  ": "", "00": "00", "é-ser": "é-SER",
	} {
		if got := NormalSerial(in); got != want {
			t.Errorf("NormalSerial(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTokenError(t *testing.T) {
	f := newFake(t)
	c := f.client(t, Config{ClientSecret: "wrong"})
	_, err := c.Probe(t.Context())
	te, ok := err.(*TokenError)
	if !ok || te.Code != "invalid_client" || strings.Contains(te.Error(), "Trace") {
		t.Fatalf("err: %v", err)
	}
}

func TestCertificateAndProbe(t *testing.T) {
	f := newFake(t)
	f.denyPilot = true
	certPEM, keyPEM, err := GenerateCertificate("FleetWarden", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cert, key, err := ParsePair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if cert.NotAfter.Before(time.Now().AddDate(1, 11, 0)) || len(Thumbprint(cert)) != 40 {
		t.Errorf("cert: %v %s", cert.NotAfter, Thumbprint(cert))
	}
	_, otherKey, _ := GenerateCertificate("x", time.Now())
	if _, _, err := ParsePair(certPEM, otherKey); err == nil {
		t.Error("mismatched key accepted")
	}

	c := f.client(t, Config{Certificate: cert, PrivateKey: key})
	perms, err := c.Probe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(perms) != 4 || !*perms[0].Granted || *perms[1].Granted || perms[2].Granted != nil {
		t.Errorf("perms: %+v", perms)
	}

	// The assertion is an RS256 JWT with the x5t of the certificate.
	form := f.lastForm.Load().(interface{ Get(string) string })
	if form.Get("client_secret") != "" || form.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" {
		t.Fatalf("form: %v", form)
	}
	parts := strings.Split(form.Get("client_assertion"), ".")
	if len(parts) != 3 {
		t.Fatal("not a JWT")
	}
	var hdr map[string]string
	raw, _ := base64.RawURLEncoding.DecodeString(parts[0])
	_ = json.Unmarshal(raw, &hdr)
	sum := sha1.Sum(cert.Raw)
	if hdr["alg"] != "RS256" || hdr["x5t"] != base64.RawURLEncoding.EncodeToString(sum[:]) {
		t.Errorf("header: %v", hdr)
	}
	var claims map[string]any
	raw, _ = base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(raw, &claims)
	if claims["aud"] != f.srv.URL+"/login/"+tenant+"/oauth2/v2.0/token" || claims["iss"] != client || claims["sub"] != client {
		t.Errorf("claims: %v", claims)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, h[:], sig); err != nil {
		t.Errorf("signature: %v", err)
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New(Config{TenantID: "evil.com/x", ClientID: client, ClientSecret: "x"}); err != ErrTenantID {
		t.Errorf("tenant: %v", err)
	}
	if _, err := New(Config{TenantID: tenant, ClientID: "nope", ClientSecret: "x"}); err != ErrClientID {
		t.Errorf("client: %v", err)
	}
	if _, err := New(Config{TenantID: tenant, ClientID: client}); err != ErrCredential {
		t.Errorf("credential: %v", err)
	}
}

func TestForeignNextLink(t *testing.T) {
	var hits atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer evil.Close()
	f := newFake(t)
	c := f.client(t, Config{ClientSecret: "s3cret"})
	if _, err := c.get(t.Context(), evil.URL+"/graph/x"); err == nil || hits.Load() != 0 {
		t.Errorf("token sent to a foreign host: %v", err)
	}
}

func TestRetryAfter(t *testing.T) {
	if d := retryAfter("7", 0); d != 7*time.Second {
		t.Errorf("retry-after: %v", d)
	}
	if d := retryAfter("9999", 0); d != 2*time.Minute {
		t.Errorf("retry-after cap: %v", d)
	}
}
