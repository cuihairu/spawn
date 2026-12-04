package channel

// WeChat Pay v3 callback native signature verification (GP-202).
//
// WeChat Pay v3 notification signature rules (public docs):
//   - signature message = "timestamp\nnonce\nbody\n" (body is the raw request
//     body bytes)
//   - verification uses the **platform certificate** (the Wechatpay-Serial
//     header selects the certificate), RSA-PKCS1v15 + SHA-256
//   - signature, timestamp, nonce and certificate serial travel in the
//     Wechatpay-Signature / -Timestamp / -Nonce / -Serial request headers
//
// The platform certificate is publicly distributed channel material (no
// merchant private key), so this adapter is credential-free; an empty
// certificate means the channel is not wired up (verification always fails →
// 501) and we never fall back to the sandbox HMAC (payment.md security
// boundary 2).

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// WechatPayV3Name WeChat Pay v3 channel name (callback/:channel path value).
const WechatPayV3Name = "wechat-pay-v3"

// WechatPayV3 WeChat Pay v3 notification signature verification adapter.
type WechatPayV3 struct {
	// PlatformCertPEM WeChat Pay platform certificate PEM (CERTIFICATE
	// container). Empty = not wired up.
	PlatformCertPEM string
	// CertsBySerial optional multi-certificate table keyed by certificate serial
	// (Wechatpay-Serial); when non-empty the serial selects the certificate
	// first, and a missing serial fails verification (certificate rotation).
	CertsBySerial map[string]string
}

func (a *WechatPayV3) Name() string { return WechatPayV3Name }

func (a *WechatPayV3) VerifyNativeSignature(rawBody []byte, signature string, meta map[string]string) error {
	if strings.TrimSpace(a.PlatformCertPEM) == "" {
		return ErrRealChannelNotConfigured
	}
	ts := meta["timestamp"]
	nonce := meta["nonce"]
	if ts == "" || nonce == "" {
		return errors.New("wechat: timestamp or nonce missing in meta")
	}
	certPEM := a.PlatformCertPEM
	if len(a.CertsBySerial) > 0 {
		serial := meta["platform-serial"]
		if serial == "" {
			return errors.New("wechat: platform-serial missing in meta")
		}
		cert, ok := a.CertsBySerial[serial]
		if !ok {
			return fmt.Errorf("wechat: unknown platform serial %s", serial)
		}
		certPEM = cert
	}
	if signature == "" {
		return errors.New("wechat: signature missing")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return fmt.Errorf("wechat: signature base64: %w", err)
	}
	msg := ts + "\n" + nonce + "\n" + string(rawBody) + "\n"
	return verifyRSASHA256(certPEM, []byte(msg), sigBytes)
}
