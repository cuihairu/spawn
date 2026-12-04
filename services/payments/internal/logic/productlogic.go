package logic

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// ProductLogic product configuration admin surface (server-side pricing +
// merchant ownership).
// The role authority is decided via game-catalog /me
// (platform_admin/operator), same scope as the courier-adapter admin surface.
type ProductLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewProductLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ProductLogic {
	return &ProductLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func validForm(form string) bool {
	switch form {
	case model.FormDirectPurchase, model.FormAccountWallet,
		model.FormGameWallet, model.FormExternalPay:
		return true
	}
	return false
}

// Create creates a product (server-side pricing): amount/currency are stored
// from server-side configuration and cannot be changed by the client
// (payment.md security boundary 1).
func (l *ProductLogic) Create(req *types.CreateProductRequest, authHeader string) (*types.Product, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Id) == "" || strings.TrimSpace(req.ProductId) == "" {
		return nil, newAPIError(http.StatusBadRequest, "product id and product_id cannot be empty")
	}
	if !validForm(req.Form) {
		return nil, newAPIError(http.StatusBadRequest, "invalid product form")
	}
	if req.AmountCents <= 0 {
		return nil, newAPIError(http.StatusBadRequest, "amount must be positive")
	}
	if len(req.Currency) != 3 {
		return nil, newAPIError(http.StatusBadRequest, "currency must be a 3-letter ISO 4217 code")
	}
	// Merchant ownership verification (F15): game-catalog is the authoritative
	// game→partner source; the product's partner_id determines the settlement
	// split ledger, so admin input must never be trusted. Query failure /
	// missing ownership / revoked / declared mismatch are all refused storage
	// (fail closed).
	ownerPartnerID, err := catalogGameOwnership(l.ctx, l.svcCtx, req.GameId)
	if errors.Is(err, errGameOwnershipMissing) {
		return nil, newAPIError(http.StatusNotFound, "game has no active partner binding")
	}
	if err != nil {
		l.Errorf("verify game ownership failed: %v", err)
		return nil, newAPIError(http.StatusBadGateway, "ownership service unavailable")
	}
	if req.PartnerId != ownerPartnerID {
		return nil, newAPIError(http.StatusForbidden, "partner does not match game ownership")
	}
	p, err := l.svcCtx.ProductDB.Create(&model.Product{
		Id: req.Id, ProductId: req.ProductId, Form: req.Form,
		AmountCents: req.AmountCents, BaseQuantity: req.BaseQuantity,
		Currency: strings.ToUpper(req.Currency),
		GameId:   req.GameId, PartnerId: req.PartnerId,
	})
	if err == model.ErrProductExists {
		return nil, newAPIError(http.StatusConflict, "product id already exists")
	}
	if err != nil {
		l.Errorf("create product failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to create product")
	}
	return toTypesProduct(p), nil
}

// SetEnabled enables/disables a product (disabled products are excluded from the player-visible purchasable list).
func (l *ProductLogic) SetEnabled(req *types.SetProductEnabledRequest, authHeader string) (*types.Product, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	p, err := l.svcCtx.ProductDB.SetEnabled(req.Id, req.Enabled)
	if err == model.ErrProductNotFound {
		return nil, newAPIError(http.StatusNotFound, "product not found")
	}
	if err != nil {
		l.Errorf("set product enabled failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update product")
	}
	return toTypesProduct(p), nil
}

// ListByGame lists a game's products (full admin-surface list).
func (l *ProductLogic) ListByGame(gameID, authHeader string) (*types.ProductListResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	products, err := l.svcCtx.ProductDB.ListByGame(gameID, false)
	if err != nil {
		l.Errorf("list products failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query products")
	}
	items := make([]types.Product, 0, len(products))
	for _, p := range products {
		items = append(items, *toTypesProduct(p))
	}
	return &types.ProductListResponse{Items: items}, nil
}

func toTypesProduct(p *model.Product) *types.Product {
	if p == nil {
		return &types.Product{}
	}
	return &types.Product{
		Id: p.Id, ProductId: p.ProductId, Form: p.Form,
		AmountCents: p.AmountCents, BaseQuantity: p.BaseQuantity,
		Currency: p.Currency,
		GameId:   p.GameId, PartnerId: p.PartnerId, Enabled: p.Enabled,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}
