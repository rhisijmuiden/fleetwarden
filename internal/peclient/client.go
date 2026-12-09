// Package peclient is the FleetWarden WinPE client: it runs from a boot
// medium, says hello to the server, shows the wizard for a machine the server
// does not know, and installs Windows from the plan it gets (partition the
// disk, apply the image, add drivers, write the answer file and the agent
// installer, make the disk bootable).
//
// The Windows-specific work is behind System, so the flow is tested on Linux.
package peclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/x509roots/fallback/bundle"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

// Client talks to the server.
type Client struct {
	Server  string
	Session string
	HTTP    *http.Client
}

// RootPool is the public roots built into the client plus extra PEM roots.
// WinPE has almost no root certificates and cannot fetch them, so the client
// never relies on the system store.
func RootPool(extraPEM string) *x509.CertPool {
	pool := x509.NewCertPool()
	for r := range bundle.Roots() {
		c, err := x509.ParseCertificate(r.Certificate)
		if err != nil {
			continue
		}
		if r.Constraint != nil {
			pool.AddCertWithConstraint(c, r.Constraint)
		} else {
			pool.AddCert(c)
		}
	}
	if extraPEM != "" {
		pool.AppendCertsFromPEM([]byte(extraPEM))
	}
	return pool
}

// NewClient makes a client for the medium's configuration.
func NewClient(cfg osdproto.Config) *Client {
	tr := &http.Transport{
		Proxy:               nil,
		TLSClientConfig:     &tls.Config{RootCAs: RootPool(cfg.CAPEM), MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 20 * time.Second,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{Server: strings.TrimRight(cfg.Server, "/"), HTTP: &http.Client{Transport: tr}}
}

// APIError is an error answer of the server.
type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string { return fmt.Sprintf("server answered %d %s", e.Status, e.Code) }

func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Session != "" {
		req.Header.Set("Authorization", "Bearer "+c.Session)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&e)
		return &APIError{Status: res.StatusCode, Code: e.Error}
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
	}
	return nil
}

// Hello opens a session.
func (c *Client) Hello(ctx context.Context, key string, hw osdproto.Hardware) (osdproto.HelloResponse, error) {
	var out osdproto.HelloResponse
	err := c.call(ctx, "POST", osdproto.PathHello, osdproto.HelloRequest{BootKey: key, Hardware: hw}, &out)
	if err == nil {
		c.Session = out.Session
	}
	return out, err
}

// Request sends the wizard's choice.
func (c *Client) Request(ctx context.Context, req osdproto.InstallRequest) (osdproto.StatusResponse, error) {
	var out osdproto.StatusResponse
	return out, c.call(ctx, "POST", osdproto.PathRequest, req, &out)
}

// Status polls the deployment.
func (c *Client) Status(ctx context.Context) (osdproto.StatusResponse, error) {
	var out osdproto.StatusResponse
	return out, c.call(ctx, "GET", osdproto.PathStatus, nil, &out)
}

// Progress reports a step; errors are ignored by callers that cannot do
// anything about them.
func (c *Client) Progress(ctx context.Context, p osdproto.Progress) error {
	return c.call(ctx, "POST", osdproto.PathProgress, p, nil)
}

// Download fetches f into path. A partial file is resumed with a Range
// request; the result is checked against f.SHA256 when the server gave one.
// progress gets the bytes done and the total.
func (c *Client) Download(ctx context.Context, f osdproto.File, path string, progress func(done, total int64)) error {
	var lastErr error
	for attempt := 0; attempt < 8; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * time.Second):
			}
		}
		err := c.downloadOnce(ctx, f, path, progress)
		if err == nil {
			break
		}
		var api *APIError
		if errors.As(err, &api) && api.Status != http.StatusServiceUnavailable && api.Status != http.StatusTooManyRequests && api.Status < 500 {
			return err
		}
		lastErr = err
		if attempt == 7 {
			return fmt.Errorf("download %s: %w", f.Name, lastErr)
		}
	}
	if f.SHA256 == "" {
		return nil
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(sum, f.SHA256) {
		os.Remove(path)
		return fmt.Errorf("download %s: checksum mismatch", f.Name)
	}
	return nil
}

func (c *Client) downloadOnce(ctx context.Context, f osdproto.File, path string, progress func(done, total int64)) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	have, err := out.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if f.Size > 0 && have == f.Size {
		return nil
	}
	if f.Size > 0 && have > f.Size {
		if err := out.Truncate(0); err != nil {
			return err
		}
		have, _ = out.Seek(0, io.SeekStart)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.Server+f.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Session)
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		if have > 0 { // the server ignored the range: start over
			if err := out.Truncate(0); err != nil {
				return err
			}
			if _, err := out.Seek(0, io.SeekStart); err != nil {
				return err
			}
			have = 0
		}
	case http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		if err := out.Truncate(0); err != nil {
			return err
		}
		return errors.New("range not satisfiable, starting over")
	default:
		return &APIError{Status: res.StatusCode}
	}
	total := f.Size
	if total <= 0 && res.ContentLength > 0 {
		total = have + res.ContentLength
	}
	buf := make([]byte, 1<<20)
	done := have
	last := time.Time{}
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			if progress != nil && time.Since(last) > 500*time.Millisecond {
				progress(done, total)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if progress != nil {
		progress(done, total)
	}
	if f.Size > 0 && done != f.Size {
		return fmt.Errorf("short download: %d of %d bytes", done, f.Size)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FileSHA256 hashes a file.
func FileSHA256(path string) (string, error) { return fileSHA256(path) }
