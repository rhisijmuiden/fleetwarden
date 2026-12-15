package intune

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // Entra shows certificate thumbprints as SHA-1
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"time"
)

// ErrCertificate is returned for a certificate or key that cannot be used.
var ErrCertificate = errors.New("invalid certificate or private key")

// Thumbprint is the SHA-1 thumbprint of a certificate in upper-case hex, as
// the Entra admin center shows it.
func Thumbprint(c *x509.Certificate) string {
	sum := sha1.Sum(c.Raw) //nolint:gosec // identification only
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// ParseCertificate reads the first certificate of a PEM block list.
func ParseCertificate(certPEM string) (*x509.Certificate, error) {
	rest := []byte(certPEM)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return nil, ErrCertificate
		}
		if b.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return nil, ErrCertificate
			}
			return c, nil
		}
	}
}

// ParsePrivateKey reads an RSA private key in PKCS#1 or PKCS#8 PEM form.
func ParsePrivateKey(keyPEM string) (*rsa.PrivateKey, error) {
	rest := []byte(keyPEM)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return nil, ErrCertificate
		}
		switch b.Type {
		case "RSA PRIVATE KEY":
			k, err := x509.ParsePKCS1PrivateKey(b.Bytes)
			if err != nil {
				return nil, ErrCertificate
			}
			return k, nil
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
			if err != nil {
				return nil, ErrCertificate
			}
			rk, ok := k.(*rsa.PrivateKey)
			if !ok {
				return nil, ErrCertificate // Entra client assertions here are RS256 only
			}
			return rk, nil
		}
	}
}

// ParsePair parses a certificate and its private key and checks they belong
// together.
func ParsePair(certPEM, keyPEM string) (*x509.Certificate, *rsa.PrivateKey, error) {
	c, err := ParseCertificate(certPEM)
	if err != nil {
		return nil, nil, err
	}
	k, err := ParsePrivateKey(keyPEM)
	if err != nil {
		return nil, nil, err
	}
	pub, ok := c.PublicKey.(*rsa.PublicKey)
	if !ok || !pub.Equal(&k.PublicKey) {
		return nil, nil, ErrCertificate
	}
	return c, k, nil
}

// GenerateCertificate makes a self-signed RSA 2048 certificate valid for two
// years, to upload to the Entra app registration. It returns the certificate
// and the PKCS#8 private key, both PEM.
func GenerateCertificate(commonName string, now time.Time) (certPEM, keyPEM string, err error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return "", "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(2, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	p8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p8}))
	return certPEM, keyPEM, nil
}
