package server

import (
	"errors"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/backup"
	"github.com/rhisijmuiden/fleetwarden/internal/mail"
)

func TestMergeMailKeepsSecretOnlyForSameServer(t *testing.T) {
	cur := mail.Config{Host: "smtp.example.com", Port: 587, Security: mail.SecuritySTARTTLS, Auth: mail.AuthLogin, Username: "u", Password: "s3cret"}
	same := cur
	same.Password = ""
	if got, missing := mergeMail(cur, same); missing || got.Password != "s3cret" {
		t.Fatalf("same server: password %q missing %v", got.Password, missing)
	}
	moved := same
	moved.Host = "evil.example"
	if got, missing := mergeMail(cur, moved); !missing || got.Password != "" {
		t.Fatalf("new host: password %q missing %v, want secret_required", got.Password, missing)
	}
	moved.Password = "new"
	if got, missing := mergeMail(cur, moved); missing || got.Password != "new" {
		t.Fatalf("new host with new password: %q %v", got.Password, missing)
	}
}

func TestMergeLocationKeepsSecretOnlyForSameServer(t *testing.T) {
	cur := backup.Location{Type: backup.TypeFTPS, Host: "ftp.example.com", Port: 21, Username: "u", Password: "s3cret"}
	req := locationRequest{Location: backup.Location{Type: backup.TypeFTPS, Host: "ftp.example.com", Port: 21, Username: "u"}}
	got, err := mergeLocation(cur, req)
	if err != nil || got.Password != "s3cret" {
		t.Fatalf("same server: %q %v", got.Password, err)
	}
	req.Host = "attacker.example"
	if _, err := mergeLocation(cur, req); !errors.Is(err, errSecretRequired) {
		t.Fatalf("new host: err %v, want errSecretRequired", err)
	}
	req.Password = "new"
	if got, err := mergeLocation(cur, req); err != nil || got.Password != "new" {
		t.Fatalf("new host with new password: %q %v", got.Password, err)
	}
}
