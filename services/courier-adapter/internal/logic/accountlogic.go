package logic

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/tappi/tappi/services/courier-adapter/internal/svc"
	"github.com/tappi/tappi/services/courier-adapter/internal/types"
	"github.com/tappi/tappi/services/courier-adapter/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type AccountLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAccountLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AccountLogic {
	return &AccountLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// Delete deregistration sync (integration design §1.3 step 9): proxy login →
// Courier account/delete → binding PENDING_DELETE (grace period) or UNBOUND
// (immediate deletion).
func (l *AccountLogic) Delete(spawnGameID, authHeader string, userID int64) (*types.DeleteResultResponse, error) {
	mapping, binding, err := l.mappingAndBinding(spawnGameID, userID)
	if err != nil {
		return nil, err
	}
	sess, err := l.proxyLogin(mapping, binding, userID)
	if err != nil {
		return nil, err
	}
	res, err := l.svcCtx.Courier.DeleteAccount(l.ctx, mapping.CourierGameId, mapping.Env, sess)
	if err != nil {
		l.Errorf("courier account/delete failed (user %d): %v", userID, err)
		return nil, courierUpstreamError("courier account deletion request failed", err)
	}
	out := &types.DeleteResultResponse{Status: res.Status, CancelToken: res.CancelToken,
		PendingDelete: res.PendingDelete, DeletedAt: res.DeletedAt}
	switch res.Status {
	case "DELETED":
		// Immediate deletion (GUEST/grace period=0): binding terminal state UNBOUND, kept for audit traceability.
		if err := l.svcCtx.Bindings.UpdateStatus(userID, model.BindingUnbound); err != nil {
			l.Errorf("mark binding unbound failed (user %d): %v", userID, err)
		}
	default:
		if err := l.svcCtx.Bindings.UpdateStatus(userID, model.BindingPendingDelete); err != nil {
			l.Errorf("mark binding pending delete failed (user %d): %v", userID, err)
		}
	}
	if err := l.svcCtx.Audits.Insert(userID, "courier_account_delete", "binding",
		fmt.Sprintf("user:%d", userID), fmt.Sprintf(`{"status":%q,"courierAccountId":%q}`, res.Status, binding.CourierAccountID), clientIP(l.ctx)); err != nil {
		l.Errorf("audit courier_account_delete failed: %v", err)
	}
	return out, nil
}

// CancelDelete grace-period revocation: Courier cancel → binding back to ACTIVE.
func (l *AccountLogic) CancelDelete(spawnGameID, cancelToken string, userID int64) error {
	if cancelToken == "" {
		return newAPIError(http.StatusBadRequest, "cancelToken must not be empty")
	}
	mapping, binding, err := l.mappingAndBinding(spawnGameID, userID)
	if err != nil {
		return err
	}
	if err := l.svcCtx.Courier.CancelDelete(l.ctx, mapping.CourierGameId, mapping.Env, cancelToken); err != nil {
		l.Errorf("courier delete cancel failed (user %d): %v", userID, err)
		return courierUpstreamError("courier deletion revocation failed", err)
	}
	if err := l.svcCtx.Bindings.UpdateStatus(userID, model.BindingActive); err != nil {
		l.Errorf("reactivate binding failed (user %d): %v", userID, err)
	}
	if err := l.svcCtx.Audits.Insert(userID, "courier_account_delete_cancel", "binding",
		fmt.Sprintf("user:%d", userID), fmt.Sprintf(`{"courierAccountId":%q}`, binding.CourierAccountID), clientIP(l.ctx)); err != nil {
		l.Errorf("audit cancel failed: %v", err)
	}
	return nil
}

func (l *AccountLogic) mappingAndBinding(spawnGameID string, userID int64) (*model.GameMapping, *model.Binding, error) {
	mapping, err := l.svcCtx.Mappings.Get(spawnGameID)
	if err != nil {
		if errors.Is(err, model.ErrMappingNotFound) {
			return nil, nil, newAPIError(http.StatusNotFound, "game is not integrated with Courier")
		}
		return nil, nil, newAPIError(http.StatusInternalServerError, "failed to query mapping")
	}
	binding, err := l.svcCtx.Bindings.GetByUser(userID)
	if err != nil {
		if errors.Is(err, model.ErrBindingNotFound) {
			return nil, nil, newAPIError(http.StatusNotFound, "no Courier account bound to this account yet")
		}
		return nil, nil, newAPIError(http.StatusInternalServerError, "failed to query binding")
	}
	return mapping, binding, nil
}

// proxyLogin proxy login (obtains a Bearer session before deletion/revocation;
// accounts are company-level, so any session with an integrated game scope can
// perform deletion).
func (l *AccountLogic) proxyLogin(mapping *model.GameMapping, binding *model.Binding, userID int64) (string, error) {
	password, err := model.DecryptSecret(l.svcCtx.Config.Credential.Key, binding.SecretEnc)
	if err != nil {
		l.Errorf("decrypt courier secret failed: %v", err)
		return "", newAPIError(http.StatusInternalServerError, "failed to decrypt binding credential")
	}
	sess, err := l.svcCtx.Courier.Login(l.ctx, mapping.CourierGameId, mapping.Env, binding.CourierEmail, password)
	if err != nil {
		l.Errorf("courier login failed (user %d game %s): %v", userID, mapping.SpawnGameId, err)
		return "", courierUpstreamError("courier proxy login failed", err)
	}
	return sess.AccessToken, nil
}
