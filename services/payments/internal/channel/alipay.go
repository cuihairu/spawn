package channel

// Alipay async notification native signature verification (GP-202,
// RSA2 = RSA-PKCS1v15 + SHA-256).
//
// The Alipay async notification (notify) is x-www-form-urlencoded with the
// signature in the form field sign; the canonical string = all parameters
// except sign/sign_type joined as "k=v" in ascending key order with "&";
// verification uses the **Alipay public key** (publicly distributed channel
// material, no merchant private key).

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// AlipayName Alipay channel name (callback/:channel path value).
const AlipayName = "alipay"

// Alipay async notification signature verification adapter.
type Alipay struct {
	// PublicKey Alipay public key PEM (PUBLIC KEY container). Empty = not
	// wired up.
	PublicKey string
}

func (a *Alipay) Name() string { return AlipayName }

// VerifyNativeSignature verifies the signature. When signature is non-empty it
// takes precedence (handy for tests/explicit passing); otherwise it is
// extracted from the rawBody form field sign (how Alipay notify actually
// carries it).
func (a *Alipay) VerifyNativeSignature(rawBody []byte, signature string, _ map[string]string) error {
	if strings.TrimSpace(a.PublicKey) == "" {
		return ErrRealChannelNotConfigured
	}
	form, err := url.ParseQuery(string(rawBody))
	if err != nil {
		return fmt.Errorf("alipay: parse notify body: %w", err)
	}
	sig := signature
	if sig == "" {
		sig = form.Get("sign")
	}
	if sig == "" {
		return errors.New("alipay: sign missing")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		return fmt.Errorf("alipay: sign base64: %w", err)
	}
	canonical, err := alipayCanonical(form)
	if err != nil {
		return err
	}
	return verifyRSASHA256(a.PublicKey, []byte(canonical), sigBytes)
}

// alipayCanonical builds the Alipay canonical string: all fields except
// sign/sign_type joined as k=v in ascending key order. Values take the first
// occurrence (Alipay form keys are unique). sign_type is not part of the
// signature (per the spec).
func alipayCanonical(form url.Values) (string, error) {
	keys := make([]string, 0, len(form))
	for k := range form {
		if k == "sign" || k == "sign_type" {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return "", errors.New("alipay: no params to sign")
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+form.Get(k))
	}
	return strings.Join(parts, "&"), nil
}
