package channel

// Channel adapter seam (payment.md v1.1 security boundary 2): callbacks only
// trust channel signatures.
//
// Real channels (WeChat Pay v3 / Alipay etc.) must implement
// VerifyNativeSignature using the channel's native signature verification
// (platform certificate/RSA2 etc.) and inject the channel key via environment
// variables; a sandbox HMAC must never impersonate payment-institution
// verification. SandboxHMAC is limited to dev/sandbox teller.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// ErrRealChannelNotConfigured real channel adapter not wired up (no channel
// key/implementation).
var ErrRealChannelNotConfigured = errors.New("real channel adapter not configured")

// ChannelAdapter payment channel adapter: Name identifies the channel;
// VerifyNativeSignature verifies the channel's native signature over the raw
// body (real channels use platform certificates/RSA etc., not HMAC).
type ChannelAdapter interface {
	Name() string
	// VerifyNativeSignature verifies the channel callback signature; meta
	// carries channel-specific parameters (e.g. platform-serial-no, timestamp,
	// nonce), which implementations parse themselves.
	VerifyNativeSignature(rawBody []byte, signature string, meta map[string]string) error
}

// SandboxHMAC dev/sandbox only: HMAC-SHA256 (used by teller sandbox channel
// callbacks). Sandbox environments only; real channels must never take this
// path (see ErrRealChannelNotConfigured).
type SandboxHMAC struct {
	Secret []byte
}

func (s *SandboxHMAC) Name() string { return "sandbox-hmac" }

func (s *SandboxHMAC) VerifyNativeSignature(rawBody []byte, signature string, _ map[string]string) error {
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write(rawBody)
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(signature)) {
		return errors.New("sandbox hmac mismatch")
	}
	return nil
}

// RealChannel placeholder real-channel adapter: with no channel wired up all
// verification fails, explicitly never treating the sandbox HMAC as real
// channel verification (Name implements the interface; the field holds the
// channel name).
type RealChannel struct {
	name string
}

func NewRealChannel(name string) *RealChannel { return &RealChannel{name: name} }

func (r *RealChannel) Name() string { return r.name }

func (r *RealChannel) VerifyNativeSignature(_ []byte, _ string, _ map[string]string) error {
	return ErrRealChannelNotConfigured
}
