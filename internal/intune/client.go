// Package intune reads Microsoft Intune and Windows Autopilot devices through
// Microsoft Graph with app-only authentication (OAuth2 client credentials,
// with a client secret or a certificate), and matches them to FleetWarden
// devices by serial number.
package intune

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // x5t is defined as the SHA-1 thumbprint
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Default endpoints. Tests and sovereign clouds override them in Config.
const (
	DefaultLoginURL = "https://login.microsoftonline.com"
	DefaultGraphURL = "https://graph.microsoft.com/v1.0"
	graphScope      = "https://graph.microsoft.com/.default"
)

// Graph permissions (application) the integration uses.
const (
	PermManagedDevicesRead  = "DeviceManagementManagedDevices.Read.All"
	PermServiceConfigRead   = "DeviceManagementServiceConfig.Read.All"
	PermServiceConfigWrite  = "DeviceManagementServiceConfig.ReadWrite.All"
	PermPrivilegedOperation = "DeviceManagementManagedDevices.PrivilegedOperations.All"
)

var guidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ValidGUID reports whether s is a GUID such as an Entra tenant or client ID.
// Only GUIDs end up in the login URL, so a tenant ID cannot change its path.
func ValidGUID(s string) bool { return guidRE.MatchString(s) }

// Config is the app registration and where to reach Microsoft.
type Config struct {
	TenantID string
	ClientID string
	// Either ClientSecret, or Certificate with its PrivateKey.
	ClientSecret string
	Certificate  *x509.Certificate
	PrivateKey   *rsa.PrivateKey

	LoginURL string       // default DefaultLoginURL
	GraphURL string       // default DefaultGraphURL
	HTTP     *http.Client // default: 60 s timeout
}

// Client calls Microsoft Graph. It caches its access token and is safe for
// concurrent use.
type Client struct {
	cfg      Config
	tokenURL string
	graph    string

	mu    sync.Mutex
	token string
	exp   time.Time

	// pilotNoSelect is set once Graph refused $select on the Autopilot
	// list; later syncs then read the full objects at once.
	pilotNoSelect atomic.Bool

	// now and sleep are replaced in tests.
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

// Errors from New.
var (
	ErrTenantID   = errors.New("tenant ID must be a GUID")
	ErrClientID   = errors.New("client ID must be a GUID")
	ErrCredential = errors.New("a client secret or a certificate with its private key is required")
)

// New checks the configuration and returns a client.
func New(cfg Config) (*Client, error) {
	if !ValidGUID(cfg.TenantID) {
		return nil, ErrTenantID
	}
	if !ValidGUID(cfg.ClientID) {
		return nil, ErrClientID
	}
	if cfg.ClientSecret == "" && (cfg.Certificate == nil || cfg.PrivateKey == nil) {
		return nil, ErrCredential
	}
	if cfg.LoginURL == "" {
		cfg.LoginURL = DefaultLoginURL
	}
	if cfg.GraphURL == "" {
		cfg.GraphURL = DefaultGraphURL
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 60 * time.Second, CheckRedirect: noRedirect}
	}
	return &Client{
		cfg:      cfg,
		tokenURL: strings.TrimRight(cfg.LoginURL, "/") + "/" + strings.ToLower(cfg.TenantID) + "/oauth2/v2.0/token",
		graph:    strings.TrimRight(cfg.GraphURL, "/"),
		now:      time.Now,
		sleep:    sleepCtx,
	}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// TokenError is an error answer of the Entra token endpoint.
type TokenError struct {
	Code        string // e.g. invalid_client
	Description string // first line of error_description, without trace details
}

func (e *TokenError) Error() string {
	if e.Description == "" {
		return e.Code
	}
	return e.Code + ": " + e.Description
}

// GraphError is an error answer of Microsoft Graph.
type GraphError struct {
	Status int
	Code   string
	Msg    string
}

func (e *GraphError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("Microsoft Graph %d %s: %s", e.Status, e.Code, e.Msg)
	}
	return fmt.Sprintf("Microsoft Graph HTTP %d", e.Status)
}

// Forbidden reports a missing permission.
func Forbidden(err error) bool {
	var ge *GraphError
	return errors.As(err, &ge) && ge.Status == http.StatusForbidden
}

// Token returns a valid access token, fetching a new one when the cached one
// expires within two minutes.
func (c *Client) Token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.now().Add(2*time.Minute).Before(c.exp) {
		return c.token, nil
	}
	form := url.Values{
		"client_id":  {c.cfg.ClientID},
		"scope":      {graphScope},
		"grant_type": {"client_credentials"},
	}
	if c.cfg.Certificate != nil && c.cfg.PrivateKey != nil {
		a, err := c.assertion()
		if err != nil {
			return "", err
		}
		form.Set("client_assertion_type", "urn:ietf:params:oauth:client-assertion-type:jwt-bearer")
		form.Set("client_assertion", a)
	} else {
		form.Set("client_secret", c.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("sign-in to Microsoft Entra: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var tr struct {
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
		Error       string          `json:"error"`
		Description string          `json:"error_description"`
	}
	_ = json.Unmarshal(body, &tr)
	if res.StatusCode != http.StatusOK || tr.AccessToken == "" {
		if tr.Error == "" {
			tr.Error = "http_" + strconv.Itoa(res.StatusCode)
		}
		return "", &TokenError{Code: clip(tr.Error, 100), Description: clip(firstLine(tr.Description), 500)}
	}
	secs, _ := strconv.Atoi(strings.Trim(string(tr.ExpiresIn), `"`))
	if secs <= 0 {
		secs = 3600
	}
	c.token, c.exp = tr.AccessToken, c.now().Add(time.Duration(secs)*time.Second)
	return c.token, nil
}

// firstLine keeps the readable part of an Entra error description
// ("AADSTS7000215: Invalid client secret provided. ...\r\nTrace ID: ...").
func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	s, _, _ = strings.Cut(s, " Trace ID:")
	return strings.TrimSpace(s)
}

// assertion is the signed JWT that proves possession of the certificate.
func (c *Client) assertion() (string, error) {
	x5t := sha1.Sum(c.cfg.Certificate.Raw) //nolint:gosec // required by Entra
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "x5t": base64.RawURLEncoding.EncodeToString(x5t[:])})
	jti := make([]byte, 16)
	if _, err := rand.Read(jti); err != nil {
		return "", err
	}
	now := c.now()
	claims, _ := json.Marshal(map[string]any{
		"aud": c.tokenURL, "iss": c.cfg.ClientID, "sub": c.cfg.ClientID,
		"jti": hex.EncodeToString(jti), "nbf": now.Unix(), "iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(),
	})
	signing := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.cfg.PrivateKey, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

const maxAttempts = 5

// get performs a GET on Graph, retrying on throttling (429) and
// unavailability (503, 504) after the Retry-After the server asks for.
func (c *Client) get(ctx context.Context, u string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, u, nil)
}

// do sends a request to Graph (body: JSON or nil) with the retries of get.
// Any 2xx answer is a success.
func (c *Client) do(ctx context.Context, method, u string, body []byte) ([]byte, error) {
	return c.doChecked(ctx, method, u, body, nil)
}

// recheckFunc looks at Graph for the effect of an earlier attempt of a
// request that is not idempotent; found reports that it took effect, with
// the answer the request would have had.
type recheckFunc func(ctx context.Context) (answer []byte, found bool, err error)

// doChecked is do for a request that must not take effect twice (a POST that
// creates). An attempt without an answer (network error, timeout) or with
// 503/504 may still have reached Graph; before such a request is sent again
// recheck looks whether it did. Throttling (429) and 401 mean Graph did not
// act, so those are retried without looking.
func (c *Client) doChecked(ctx context.Context, method, u string, body []byte, recheck recheckFunc) ([]byte, error) {
	// The token only goes to the configured Graph host: a nextLink that
	// points elsewhere is refused.
	if !strings.HasPrefix(u, c.graph+"/") {
		return nil, fmt.Errorf("unexpected Graph URL %q", u)
	}
	var lastErr error
	unsure := false // the previous attempt may have taken effect
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if unsure && recheck != nil {
			if data, found, err := recheck(ctx); err != nil {
				return nil, err
			} else if found {
				return data, nil
			}
		}
		unsure = false
		tok, err := c.Token(ctx)
		if err != nil {
			return nil, err
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.cfg.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr, unsure = err, true
			if err := c.sleep(ctx, time.Duration(attempt+1)*2*time.Second); err != nil {
				return nil, err
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		switch {
		case res.StatusCode >= 200 && res.StatusCode < 300:
			return data, nil
		case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable || res.StatusCode == http.StatusGatewayTimeout:
			lastErr, unsure = graphErr(res.StatusCode, data), res.StatusCode != http.StatusTooManyRequests
			if err := c.sleep(ctx, retryAfter(res.Header.Get("Retry-After"), attempt)); err != nil {
				return nil, err
			}
		case res.StatusCode == http.StatusUnauthorized && attempt == 0:
			// The token may have been revoked; fetch a new one once.
			c.mu.Lock()
			c.token = ""
			c.mu.Unlock()
			lastErr = graphErr(res.StatusCode, data)
		default:
			return nil, graphErr(res.StatusCode, data)
		}
	}
	return nil, lastErr
}

// retryAfter reads a Retry-After in seconds (Graph never sends a date),
// capped at two minutes; without one it backs off exponentially.
func retryAfter(v string, attempt int) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
		return min(time.Duration(n)*time.Second, 2*time.Minute)
	}
	return time.Duration(1<<attempt) * 2 * time.Second
}

// clip shortens s to at most n bytes (on a rune boundary), so long answers
// of Microsoft do not end up whole in lastSyncError.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// noRedirect keeps the client secret or assertion in a POST body from being
// resent to another address on a 307/308.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func graphErr(status int, body []byte) error {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return &GraphError{Status: status, Code: clip(e.Error.Code, 100), Msg: clip(e.Error.Message, 500)}
}

// list reads every page of a collection, following @odata.nextLink.
func list[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	out := []T{}
	u := c.graph + path
	for pages := 0; u != ""; pages++ {
		if pages >= 10000 {
			return nil, errors.New("too many pages from Microsoft Graph")
		}
		body, err := c.get(ctx, u)
		if err != nil {
			return nil, err
		}
		var page struct {
			Value    []T    `json:"value"`
			NextLink string `json:"@odata.nextLink"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("Microsoft Graph answer: %w", err)
		}
		out = append(out, page.Value...)
		u = page.NextLink
	}
	return out, nil
}

// ManagedDevice is an Intune managedDevice (only the fields FleetWarden uses).
type ManagedDevice struct {
	ID                string     `json:"id"`
	DeviceName        string     `json:"deviceName"`
	SerialNumber      string     `json:"serialNumber"`
	Manufacturer      string     `json:"manufacturer"`
	Model             string     `json:"model"`
	OSVersion         string     `json:"osVersion"`
	ComplianceState   string     `json:"complianceState"`
	ManagementAgent   string     `json:"managementAgent"`
	UserPrincipalName string     `json:"userPrincipalName"`
	LastSyncDateTime  *time.Time `json:"lastSyncDateTime"`
	EnrolledDateTime  *time.Time `json:"enrolledDateTime"`
	AzureADDeviceID   string     `json:"azureADDeviceId"`
}

// AutopilotDevice is a windowsAutopilotDeviceIdentity.
type AutopilotDevice struct {
	ID                           string `json:"id"`
	SerialNumber                 string `json:"serialNumber"`
	Manufacturer                 string `json:"manufacturer"`
	Model                        string `json:"model"`
	GroupTag                     string `json:"groupTag"`
	EnrollmentState              string `json:"enrollmentState"`
	AzureActiveDirectoryDeviceID string `json:"azureActiveDirectoryDeviceId"`
	ManagedDeviceID              string `json:"managedDeviceId"`
	// UserPrincipalName is the user assigned in Autopilot (part 2).
	UserPrincipalName string `json:"userPrincipalName"`
}

const (
	managedDevicesPath = "/deviceManagement/managedDevices"
	autopilotPath      = "/deviceManagement/windowsAutopilotDeviceIdentities"
	managedSelect      = "id,deviceName,serialNumber,manufacturer,model,osVersion,complianceState,managementAgent," +
		"userPrincipalName,lastSyncDateTime,enrolledDateTime,azureADDeviceId"
	autopilotSelect = "id,serialNumber,manufacturer,model,groupTag,enrollmentState,azureActiveDirectoryDeviceId,managedDeviceId,userPrincipalName"
)

// ManagedDevices lists the Windows devices managed by Intune.
func (c *Client) ManagedDevices(ctx context.Context) ([]ManagedDevice, error) {
	q := url.Values{"$filter": {"operatingSystem eq 'Windows'"}, "$select": {managedSelect}}
	return list[ManagedDevice](ctx, c, managedDevicesPath+"?"+q.Encode())
}

// AutopilotDevices lists the Windows Autopilot device identities. It asks
// for the needed fields only ($select, about a third of the full objects);
// $select is not documented for this collection, so when Graph refuses it
// (400) the full objects are read, now and on later calls.
func (c *Client) AutopilotDevices(ctx context.Context) ([]AutopilotDevice, error) {
	if !c.pilotNoSelect.Load() {
		out, err := list[AutopilotDevice](ctx, c, autopilotPath+"?"+url.Values{"$select": {autopilotSelect}}.Encode())
		var ge *GraphError
		if !errors.As(err, &ge) || ge.Status != http.StatusBadRequest {
			return out, err
		}
		c.pilotNoSelect.Store(true)
	}
	return list[AutopilotDevice](ctx, c, autopilotPath)
}

// Permission is the result of probing one Graph permission.
type Permission struct {
	Key     string `json:"key"`
	Granted *bool  `json:"granted"` // nil: cannot be probed without writing
	Feature string `json:"feature"`
}

// Probe fetches a token and checks the read permissions with a cheap call
// each. It returns a token error (the permissions are then not probed) or
// the permissions; other Graph errors on a probe count as not granted and
// are returned as the second error.
func (c *Client) Probe(ctx context.Context) ([]Permission, error) {
	if _, err := c.Token(ctx); err != nil {
		return nil, err
	}
	var probeErr error
	probe := func(path string) *bool {
		_, err := c.get(ctx, c.graph+path+"?$top=1")
		ok := err == nil
		if err != nil && !Forbidden(err) && probeErr == nil {
			probeErr = err
		}
		return &ok
	}
	perms := []Permission{
		{Key: PermManagedDevicesRead, Granted: probe(managedDevicesPath), Feature: "import"},
		{Key: PermServiceConfigRead, Granted: probe(autopilotPath), Feature: "autopilot-read"},
		{Key: PermServiceConfigWrite, Feature: "autopilot-register"},
		{Key: PermPrivilegedOperation, Feature: "actions"},
	}
	return perms, probeErr
}

// NewHTTPClient returns the HTTP client for Entra and Graph: a timeout and no
// redirects.
func NewHTTPClient() *http.Client {
	return &http.Client{Timeout: 60 * time.Second, CheckRedirect: noRedirect}
}
