package channel

// Shared crypto core for real-channel native signature verification (GP-202):
// RSA-PKCS1v15 + SHA-256.
//
// Credential-free: verification only uses the **public** material the channel
// distributes (WeChat Pay v3 platform certificate / Alipay public key), never
// a merchant private key, so unit tests can use self-signed keys; production
// injects real material via environment variables.

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
)

// parseRSAPublicKeyPEM parses the RSA public key inside a PEM container.
// Accepts two containers: CERTIFICATE (WeChat Pay v3 platform certificate)
// and PUBLIC KEY (Alipay public key).
func parseRSAPublicKeyPEM(pemBlock string) (*rsa.PublicKey, error) {
	der, _ := pem.Decode([]byte(pemBlock))
	if der == nil {
		return nil, errors.New("rsa: pem decode failed")
	}
	var pub any
	if der.Type == "CERTIFICATE" {
		cert, err := x509.ParseCertificate(der.Bytes)
		if err != nil {
			return nil, fmt.Errorf("rsa: parse certificate: %w", err)
		}
		pub = cert.PublicKey
	} else {
		var err error
		pub, err = x509.ParsePKIXPublicKey(der.Bytes)
		if err != nil {
			return nil, fmt.Errorf("rsa: parse public key: %w", err)
		}
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("rsa: key is not RSA")
	}
	return rsaPub, nil
}

// verifyRSASHA256 verifies that sig is the RSA-SHA256 signature of msg
// (PKCS#1 v1.5).
func verifyRSASHA256(keyPEM string, msg, sig []byte) error {
	pub, err := parseRSAPublicKeyPEM(keyPEM)
	if err != nil {
		return err
	}
	hashed := sha256.Sum256(msg)
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, hashed[:], sig); err != nil {
		return fmt.Errorf("rsa: signature mismatch: %w", err)
	}
	return nil
}
