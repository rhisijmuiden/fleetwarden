package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	fwmail "github.com/rhisijmuiden/fleetwarden/internal/mail"
	"github.com/rhisijmuiden/fleetwarden/internal/secrets"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
	"github.com/rhisijmuiden/fleetwarden/internal/updates"
)

// ApplianceAnswers are the settings the appliance installer (the Debian 13
// ISO) asked for. Every field is optional: an empty value keeps the default.
type ApplianceAnswers struct {
	AdminPassword string // chosen administrator password; empty keeps the one-time password
	AdminEmail    string
	Language      string // en or nl, the language the installer ran in
	PublicURL     string
	Channel       string // production or test
	Mail          *fwmail.Config
}

// ParseApplianceAnswers reads KEY=value lines (the format the installer
// writes). Values are taken literally up to the end of the line: no quoting
// and no shell expansion. Unknown keys are ignored, so the installer and the
// server can be updated separately.
func ParseApplianceAnswers(r io.Reader) (ApplianceAnswers, error) {
	kv := map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 64*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return ApplianceAnswers{}, errors.New("answers: line without '='")
		}
		k = strings.TrimSpace(k)
		if _, dup := kv[k]; dup {
			// First boot reads some keys itself; both must see the same value.
			return ApplianceAnswers{}, fmt.Errorf("answers: %s given twice", k)
		}
		kv[k] = v
	}
	if err := sc.Err(); err != nil {
		return ApplianceAnswers{}, err
	}
	a := ApplianceAnswers{
		AdminPassword: kv["FW_ADMIN_PASSWORD"],
		AdminEmail:    strings.TrimSpace(kv["FW_ADMIN_EMAIL"]),
		Language:      strings.TrimSpace(kv["FW_LANGUAGE"]),
		PublicURL:     strings.TrimRight(strings.TrimSpace(kv["FW_PUBLIC_URL"]), "/"),
		Channel:       strings.TrimSpace(kv["FW_CHANNEL"]),
	}
	if host := strings.TrimSpace(kv["FW_SMTP_HOST"]); host != "" {
		port, err := strconv.Atoi(strings.TrimSpace(kv["FW_SMTP_PORT"]))
		if err != nil {
			return ApplianceAnswers{}, fmt.Errorf("answers: FW_SMTP_PORT: %w", err)
		}
		c := fwmail.Config{
			Enabled:     true,
			Host:        host,
			Port:        port,
			Security:    strings.TrimSpace(kv["FW_SMTP_SECURITY"]),
			Auth:        fwmail.AuthNone,
			Username:    strings.TrimSpace(kv["FW_SMTP_USERNAME"]),
			Password:    kv["FW_SMTP_PASSWORD"],
			FromName:    strings.TrimSpace(kv["FW_SMTP_FROM_NAME"]),
			FromAddress: strings.TrimSpace(kv["FW_SMTP_FROM"]),
		}
		if c.Username != "" {
			c.Auth = fwmail.AuthLogin
		}
		a.Mail = &c
	}
	return a, a.Validate()
}

// Validate checks the answers before anything is changed.
func (a ApplianceAnswers) Validate() error {
	var errs []string
	if a.AdminPassword != "" {
		if err := auth.ValidatePassword(a.AdminPassword, BreakGlassUsername); err != nil {
			errs = append(errs, "admin password: "+err.Error())
		}
	}
	if a.AdminEmail != "" {
		if addr, err := mail.ParseAddress(a.AdminEmail); err != nil || addr.Address != a.AdminEmail {
			errs = append(errs, "admin e-mail")
		}
	}
	if a.Language != "" && a.Language != "en" && a.Language != "nl" {
		errs = append(errs, "language")
	}
	if a.PublicURL != "" {
		u, err := url.Parse(a.PublicURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.User != nil {
			errs = append(errs, "public URL")
		}
	}
	if a.Channel != "" && !updates.ValidChannel(a.Channel) {
		errs = append(errs, "channel")
	}
	if a.Mail != nil {
		if err := a.Mail.Validate(); err != nil {
			errs = append(errs, "SMTP: "+err.Error())
		}
		if a.Mail.FromAddress == "" {
			errs = append(errs, "SMTP: from address")
		}
	}
	if len(errs) > 0 {
		return errors.New("invalid installer answers: " + strings.Join(errs, "; "))
	}
	return nil
}

// ApplyAppliance applies the installer answers to a freshly bootstrapped
// server. It runs once, at the first boot of an appliance installation, after
// EnsureAdmin. Secrets are encrypted with the server key like the web
// interface does, and are never written to the audit log.
func ApplyAppliance(ctx context.Context, st *store.Store, box *secrets.Box, passwordFile string, a ApplianceAnswers) error {
	if err := a.Validate(); err != nil {
		return err
	}
	u, err := st.BreakGlassUser(ctx)
	if err != nil {
		return fmt.Errorf("administrator: %w", err)
	}
	if a.AdminPassword != "" {
		hash, err := auth.HashPassword(a.AdminPassword)
		if err != nil {
			return err
		}
		// Chosen at the console of the installer, so not a one-time password.
		if err := st.SetPassword(ctx, u.ID, hash, false); err != nil {
			return err
		}
		if passwordFile != "" {
			if err := os.Remove(passwordFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if a.AdminEmail != "" {
		if err := st.UpdateProfile(ctx, u.ID, u.DisplayName, a.AdminEmail, u.Role, u.Disabled); err != nil {
			return err
		}
	}
	if a.Language != "" {
		if err := st.SetLanguage(ctx, u.ID, a.Language); err != nil {
			return err
		}
	}
	if a.PublicURL != "" {
		if err := st.PutSetting(ctx, keyGeneral, generalSettings{PublicURL: a.PublicURL}); err != nil {
			return err
		}
	}
	if a.Channel != "" {
		var us updateSettings
		_ = st.GetSetting(ctx, keyUpdates, &us)
		us.Channel = a.Channel
		if err := st.PutSetting(ctx, keyUpdates, us); err != nil {
			return err
		}
	}
	if a.Mail != nil {
		stored := *a.Mail
		if stored.Password, err = box.Seal(a.Mail.Password); err != nil {
			return err
		}
		if err := st.PutSetting(ctx, keyMail, stored); err != nil {
			return err
		}
	}
	details := map[string]any{
		"adminPasswordChosen": a.AdminPassword != "", "adminEmail": a.AdminEmail != "", "language": a.Language,
		"publicUrl": a.PublicURL, "channel": a.Channel, "smtp": a.Mail != nil,
	}
	if a.Mail != nil {
		details["smtpHost"] = a.Mail.Host
	}
	_ = st.Audit(ctx, auditSystem("system.appliance_setup", BreakGlassUsername, true, details))
	return nil
}
