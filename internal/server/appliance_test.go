package server

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/mail"
)

func TestParseApplianceAnswers(t *testing.T) {
	a, err := ParseApplianceAnswers(strings.NewReader(`# written by the installer
FW_ADMIN_PASSWORD=pa ss=word with spaces
FW_ADMIN_EMAIL=it@example.com
FW_LANGUAGE=nl
FW_PUBLIC_URL=https://fleet.example.com/
FW_CHANNEL=test
FW_UNKNOWN=ignored
FW_SMTP_HOST=smtp.example.com
FW_SMTP_PORT=587
FW_SMTP_SECURITY=starttls
FW_SMTP_USERNAME=fleet@example.com
FW_SMTP_PASSWORD=$(not expanded)
FW_SMTP_FROM=fleet@example.com
FW_SMTP_FROM_NAME=FleetWarden
`))
	if err != nil {
		t.Fatal(err)
	}
	if a.AdminPassword != "pa ss=word with spaces" || a.PublicURL != "https://fleet.example.com" || a.Channel != "test" || a.Language != "nl" {
		t.Fatalf("answers: %+v", a)
	}
	if a.Mail == nil || a.Mail.Port != 587 || a.Mail.Auth != mail.AuthLogin || a.Mail.Password != "$(not expanded)" || !a.Mail.Enabled {
		t.Fatalf("mail: %+v", a.Mail)
	}

	empty, err := ParseApplianceAnswers(strings.NewReader("\n"))
	if err != nil || empty.Mail != nil || empty.AdminPassword != "" {
		t.Fatalf("empty answers: %+v %v", empty, err)
	}

	for name, in := range map[string]string{
		"short password":     "FW_ADMIN_PASSWORD=short",
		"username in pw":     "FW_ADMIN_PASSWORD=admin-is-my-password",
		"bad url":            "FW_PUBLIC_URL=ftp://x",
		"url with path":      "FW_PUBLIC_URL=https://x.example/fleet",
		"url with user":      "FW_PUBLIC_URL=https://u:p@x.example",
		"bad channel":        "FW_CHANNEL=nightly",
		"bad e-mail":         "FW_ADMIN_EMAIL=not an address",
		"bad language":       "FW_LANGUAGE=de",
		"bad port":           "FW_SMTP_HOST=smtp.example.com\nFW_SMTP_PORT=x",
		"password over none": "FW_SMTP_HOST=smtp.example.com\nFW_SMTP_PORT=25\nFW_SMTP_SECURITY=none\nFW_SMTP_USERNAME=u\nFW_SMTP_FROM=a@example.com",
		"no from":            "FW_SMTP_HOST=smtp.example.com\nFW_SMTP_PORT=587\nFW_SMTP_SECURITY=starttls",
		"no equals":          "FW_CHANNEL",
		"duplicate key":      "FW_PUBLIC_URL=https://a.example\nFW_PUBLIC_URL=https://b.example",
	} {
		if _, err := ParseApplianceAnswers(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestApplyAppliance(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, err := ParseApplianceAnswers(strings.NewReader(`FW_ADMIN_PASSWORD=chosen-at-the-console
FW_ADMIN_EMAIL=it@example.com
FW_LANGUAGE=nl
FW_PUBLIC_URL=https://fleet.example.com
FW_CHANNEL=test
FW_SMTP_HOST=smtp.example.com
FW_SMTP_PORT=465
FW_SMTP_SECURITY=tls
FW_SMTP_USERNAME=fleet@example.com
FW_SMTP_PASSWORD=smtp-secret
FW_SMTP_FROM=fleet@example.com
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyAppliance(ctx, e.st, e.srv.box, e.cfg.InitialPasswordPath(), a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.cfg.InitialPasswordPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("one-time password file still there: %v", err)
	}

	// The chosen password works and is not a one-time password.
	c := e.client()
	if code, _ := c.login("admin", e.adminPW); code == 200 {
		t.Fatal("the one-time password still works")
	}
	code, r := c.login("admin", "chosen-at-the-console")
	if code != 200 || r.User == nil || r.User.MustChangePassword {
		t.Fatalf("login with chosen password: %d %+v", code, r.User)
	}
	u, _ := e.st.BreakGlassUser(ctx)
	if u.Email != "it@example.com" || u.Language != "nl" {
		t.Fatalf("admin profile: %+v", u)
	}

	var g generalSettings
	if err := e.st.GetSetting(ctx, keyGeneral, &g); err != nil || g.PublicURL != "https://fleet.example.com" {
		t.Fatalf("public URL: %+v %v", g, err)
	}
	if us := e.srv.loadUpdateSettings(ctx); us.Channel != "test" {
		t.Fatalf("channel: %q", us.Channel)
	}
	var stored mail.Config
	if err := e.st.GetSetting(ctx, keyMail, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Password == "smtp-secret" || stored.Password == "" {
		t.Fatal("SMTP password not encrypted")
	}
	m, err := e.srv.loadMail(ctx)
	if err != nil || m.Password != "smtp-secret" || m.Host != "smtp.example.com" || m.Security != mail.SecurityTLS || !m.Enabled {
		t.Fatalf("mail settings: %+v %v", m, err)
	}

	// No answers: nothing changes, the one-time password stays.
	e2 := newEnv(t)
	if err := ApplyAppliance(ctx, e2.st, e2.srv.box, e2.cfg.InitialPasswordPath(), ApplianceAnswers{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e2.cfg.InitialPasswordPath()); err != nil {
		t.Fatalf("one-time password file removed without a chosen password: %v", err)
	}
}
