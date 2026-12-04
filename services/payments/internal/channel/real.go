package channel

// Real channel adapter registry (GP-202): picks the configured native
// signature-verification adapter by the callback/:channel channel name.
// Unconfigured/unknown channels fall back to the RealChannel placeholder
// (always 501).
//
// Channel verification material is all public material (platform
// certificates/public keys) injected via environment variables; an empty
// injection = that channel is not wired up (501), consistent with "an unwired
// real channel returns 501 and never impersonates with the sandbox HMAC"
// (payment.md security boundary 2).

import (
	"strings"
)

// RealConfig real-channel verification material config (from env, see
// etc/payments-api.yaml).
type RealConfig struct {
	// WechatPlatformCert WeChat Pay v3 platform certificate PEM (CERTIFICATE
	// container).
	WechatPlatformCert string
	// AlipayPublicKey Alipay public key PEM (PUBLIC KEY container).
	AlipayPublicKey string
}

// RealAdapter runtime channel-name → adapter selector.
type RealAdapter struct {
	adapters map[string]ChannelAdapter
}

// NewRealAdapter builds the wired real-channel adapters from config;
// unconfigured channels are not registered.
func NewRealAdapter(cfg RealConfig) *RealAdapter {
	a := &RealAdapter{adapters: map[string]ChannelAdapter{}}
	if strings.TrimSpace(cfg.WechatPlatformCert) != "" {
		a.adapters[WechatPayV3Name] = &WechatPayV3{PlatformCertPEM: cfg.WechatPlatformCert}
	}
	if strings.TrimSpace(cfg.AlipayPublicKey) != "" {
		a.adapters[AlipayName] = &Alipay{PublicKey: cfg.AlipayPublicKey}
	}
	return a
}

// For returns the adapter for channel name; unwired/unknown channels fall
// back to the 501 placeholder.
func (a *RealAdapter) For(name string) ChannelAdapter {
	if ad, ok := a.adapters[name]; ok {
		return ad
	}
	return NewRealChannel(name)
}

// Has reports whether channel name is wired up (a verification adapter is
// registered).
func (a *RealAdapter) Has(name string) bool {
	_, ok := a.adapters[name]
	return ok
}
