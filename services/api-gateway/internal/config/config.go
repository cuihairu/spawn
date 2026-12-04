// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// Auth local JWT validation of the upload entry: the secret must match user-service's Auth.JWTSecret
	// (HS256); claims shape documented in internal/upload.UserClaims.
	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`
	}

	// Upload unified upload entry: images land on the local disk (option A); business services only store the returned URL.
	Upload struct {
		Dir      string `json:",default=./uploads"`
		MaxBytes int64  `json:",default=10485760"`
	}

	Upstreams struct {
		UserService struct {
			BaseURL string `json:",env=USER_SERVICE_URL"`
			Timeout int64  `json:",default=5000"`
		}
		GameCatalog struct {
			BaseURL string `json:",env=GAME_SERVICE_URL"`
			Timeout int64  `json:",default=5000"`
		}
		Content struct {
			BaseURL string `json:",env=CONTENT_SERVICE_URL"`
			Timeout int64  `json:",default=5000"`
		}
		Community struct {
			BaseURL string `json:",env=COMMUNITY_SERVICE_URL"`
			Timeout int64  `json:",default=5000"`
		}
		DataPanel struct {
			BaseURL string `json:",env=DATA_PANEL_URL"`
			Timeout int64  `json:",default=5000"`
		}
		// realtime-hub WS tunnel: raw /ws passthrough (the gateway does not register /ws when unset).
		RealtimeHub struct {
			BaseURL string `json:",env=REALTIME_HUB_URL,optional"`
			Timeout int64  `json:",default=5000"`
		}
		// GP-201 Courier adapter service: game session tickets/binding/cancel sync/mapping admin surface.
		CourierAdapter struct {
			BaseURL string `json:",env=COURIER_ADAPTER_URL,optional"`
			Timeout int64  `json:",default=5000"`
		}
		// GP-202 payments service: product config/order placement/callback signature-verification seam.
		Payments struct {
			BaseURL string `json:",env=PAYMENTS_URL,optional"`
			Timeout int64  `json:",default=5000"`
		}
		// GP-301 activity/promotions config service: activity state machine/version snapshot admin surface.
		Promotions struct {
			BaseURL string `json:",env=PROMOTIONS_URL,optional"`
			Timeout int64  `json:",default=5000"`
		}
	}
}
