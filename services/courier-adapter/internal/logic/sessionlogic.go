package logic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/tappi/tappi/services/courier-adapter/courier"
	"github.com/tappi/tappi/services/courier-adapter/internal/svc"
	"github.com/tappi/tappi/services/courier-adapter/internal/ticket"
	"github.com/tappi/tappi/services/courier-adapter/internal/types"
	"github.com/tappi/tappi/services/courier-adapter/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type SessionLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSessionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SessionLogic {
	return &SessionLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// GameSession enter a game (integration design §1.3): validate the mapping and
// capabilities → look up/create the binding (silently create a Courier account
// when unbound) → proxy login that scope → issue a one-time launch ticket.
func (l *SessionLogic) GameSession(spawnGameID, authHeader string, userID int64) (*types.GameSessionResponse, error) {
	mapping, err := l.svcCtx.Mappings.Get(spawnGameID)
	if err != nil {
		if errors.Is(err, model.ErrMappingNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game is not integrated with Courier")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query mapping")
	}
	if !mapping.Capabilities.Login {
		return nil, newAPIError(http.StatusForbidden, "in-game login is not enabled for this game")
	}

	sess, err := l.EnsureSession(mapping, authHeader, userID)
	if err != nil {
		return nil, err
	}

	// GP-303 return-flow decision source: a successfully issued game session = an
	// account×game activity fact (login behavior), reported to promotions
	// (the outbox row lands first, then the first delivery is attempted
	// synchronously; no-op when PROMOTIONS_URL is unset; whether the report
	// succeeds does not affect the session main flow).
	l.svcCtx.ActivityReport.Report(l.ctx, strconv.FormatInt(userID, 10), spawnGameID,
		time.Now().UTC().Format(time.RFC3339Nano))

	t, err := l.svcCtx.Tickets.Issue(userID, mapping.CourierGameId, mapping.Env, sess)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to issue ticket")
	}
	return &types.GameSessionResponse{
		Ticket:    t.Token,
		ExpiresAt: t.ExpiresAt.UTC().Format("2006-01-02T15:04:05.000Z"),
		GameId:    mapping.CourierGameId,
		Env:       mapping.Env,
	}, nil
}

// EnsureSession look up/create the binding (silently create a Courier account
// when unbound) → proxy login that scope and return the session. GP-201 game
// sessions and GP-307 after-sales tickets share this binding/proxy-login path.
func (l *SessionLogic) EnsureSession(mapping *model.GameMapping, authHeader string, userID int64) (*courier.Session, error) {
	binding, err := l.svcCtx.Bindings.GetByUser(userID)
	switch {
	case errors.Is(err, model.ErrBindingNotFound):
		// First entry: silently create the account (register also logs in that scope); reuse the registration session directly.
		_, sess, err := l.autoBind(mapping, authHeader, userID)
		if err != nil {
			return nil, err
		}
		return sess, nil
	case err != nil:
		return nil, newAPIError(http.StatusInternalServerError, "failed to query binding")
	default:
		return l.proxyLogin(mapping, binding, userID)
	}
}

// autoBind silent account creation when unbound: a random password (stored
// AES-GCM encrypted, never in plaintext), the platform email or a placeholder
// email; registering also logs in that scope; write the binding + audit; return
// the registration session so the first game entry can issue a ticket directly
// (saving one proxy login).
func (l *SessionLogic) autoBind(mapping *model.GameMapping, authHeader string, userID int64) (*model.Binding, *courier.Session, error) {
	password, err := model.GenerateAppPassword()
	if err != nil {
		return nil, nil, newAPIError(http.StatusInternalServerError, "failed to generate credential")
	}
	email := fetchUserEmail(l.ctx, l.svcCtx, authHeader, userID)
	if email == "" {
		email = placeholderEmail(userID)
	}
	sess, err := l.svcCtx.Courier.Register(l.ctx, mapping.CourierGameId, mapping.Env, email, password)
	if err != nil {
		l.Errorf("courier register failed (user %d game %s): %v", userID, mapping.SpawnGameId, err)
		return nil, nil, courierUpstreamError("courier account creation failed", err)
	}
	enc, err := model.EncryptSecret(l.svcCtx.Config.Credential.Key, password)
	if err != nil {
		return nil, nil, newAPIError(http.StatusInternalServerError, "failed to encrypt credential")
	}
	binding := &model.Binding{
		SpawnUserID:      userID,
		CourierAccountID: sess.AccountID,
		CourierEmail:     email,
		SecretEnc:        enc,
		Status:           model.BindingActive,
		BindMethod:       "auto",
	}
	// Save: INSERT on first binding; on re-entry after deregistration (the
	// UNBOUND terminal-state row) reuse the primary-key slot in place.
	if err := l.svcCtx.Bindings.Save(binding); err != nil {
		l.Errorf("save binding failed (user %d): %v", userID, err)
		return nil, nil, newAPIError(http.StatusInternalServerError, "failed to save binding")
	}
	if err := l.svcCtx.Audits.Insert(userID, "courier_bind", "binding", fmt.Sprintf("user:%d", userID),
		fmt.Sprintf(`{"courierAccountId":%q,"spawnGameId":%q,"method":"auto"}`, sess.AccountID, mapping.SpawnGameId), clientIP(l.ctx)); err != nil {
		l.Errorf("audit courier_bind failed: %v", err)
	}
	return binding, sess, nil
}

// proxyLogin proxy login (bound path; accounts are company-level, and the
// decrypted password is discarded right after use).
func (l *SessionLogic) proxyLogin(mapping *model.GameMapping, binding *model.Binding, userID int64) (*courier.Session, error) {
	password, err := model.DecryptSecret(l.svcCtx.Config.Credential.Key, binding.SecretEnc)
	if err != nil {
		l.Errorf("decrypt courier secret failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to decrypt binding credential")
	}
	sess, err := l.svcCtx.Courier.Login(l.ctx, mapping.CourierGameId, mapping.Env, binding.CourierEmail, password)
	if err != nil {
		l.Errorf("courier login failed (user %d game %s): %v", userID, mapping.SpawnGameId, err)
		return nil, courierUpstreamError("courier proxy login failed", err)
	}
	return sess, nil
}

// Redeem exchange a ticket for a scope-bound token (one-time; the ticket
// itself is the credential, so no platform JWT is needed).
func (l *SessionLogic) Redeem(token string) (*types.RedeemResponse, error) {
	t, err := l.svcCtx.Tickets.Redeem(token)
	if err != nil {
		if errors.Is(err, ticket.ErrTicketNotFound) {
			return nil, newAPIError(http.StatusNotFound, "ticket not found, already redeemed, or expired")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to redeem ticket")
	}
	sess := t.Session
	if sess == nil {
		return nil, newAPIError(http.StatusInternalServerError, "ticket session is missing")
	}
	return &types.RedeemResponse{
		Account: types.RedeemAccount{
			Id:     sess.AccountID,
			Type:   sess.AccountType,
			Status: sess.AccountStatus,
		},
		AccessToken:      sess.AccessToken,
		AccessExpiresAt:  sess.AccessExpiresAt,
		RefreshToken:     sess.RefreshToken,
		RefreshExpiresAt: sess.RefreshExpiresAt,
	}, nil
}

// courierUpstreamError the uniform presentation of Courier upstream errors:
// pass through the semantics of domain error codes, everything else becomes
// 502 (gateway upstream failure), without swallowing the details into the response.
func courierUpstreamError(prefix string, err error) error {
	var apiErr *courier.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case "AUTH_ACCOUNT_PENDING_DELETE":
			return newAPIError(http.StatusConflict, "the Courier account is in its deregistration grace period; revoke it first")
		case "AUTH_ACCOUNT_DISABLED":
			return newAPIError(http.StatusForbidden, "the Courier account is disabled")
		}
	}
	return newAPIError(http.StatusBadGateway, prefix)
}

func clientIP(ctx context.Context) string {
	// The handler side injects client_ip; the logic side falls back to an empty value.
	if v := ctx.Value("client_ip"); v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
