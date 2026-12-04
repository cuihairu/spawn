package logic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/tappi/tappi/services/courier-adapter/internal/svc"
	"github.com/tappi/tappi/services/courier-adapter/internal/types"
	"github.com/tappi/tappi/services/courier-adapter/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type AdminLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminLogic {
	return &AdminLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

var envRe = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

// UpsertMapping mapping write (operator/platform_admin). scope.md:
// (courier_game_id, env) is globally unique; env is handled as a string
// (registry-driven extensibility); here we only validate the shape (lowercase
// alphanumeric, ≤16).
func (l *AdminLogic) UpsertMapping(req *types.UpsertMappingRequest, authHeader string, userID int64) error {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return err
	}
	if strings.TrimSpace(req.CourierGameId) == "" {
		return newAPIError(http.StatusBadRequest, "courierGameId must not be empty")
	}
	env := strings.TrimSpace(req.Env)
	if env == "" {
		env = "prod"
	}
	if !envRe.MatchString(env) {
		return newAPIError(http.StatusBadRequest, "env must be ≤16 lowercase letters/digits (e.g. prod/staging/dev)")
	}
	m := &model.GameMapping{
		SpawnGameId:   req.Id,
		CourierGameId: strings.TrimSpace(req.CourierGameId),
		Env:           env,
		PartnerId:     req.PartnerId,
		Capabilities: model.Capabilities{
			Login:    req.Capabilities.Login,
			Payment:  req.Capabilities.Payment,
			Download: req.Capabilities.Download,
			Support:  req.Capabilities.Support,
		},
	}
	if err := l.svcCtx.Mappings.Upsert(m); err != nil {
		l.Errorf("upsert mapping failed (game %s): %v", req.Id, err)
		return newAPIError(http.StatusInternalServerError, "failed to save mapping")
	}
	if err := l.svcCtx.Audits.Insert(userID, "courier_mapping_upsert", "mapping", req.Id,
		fmtMappingDetail(m), clientIP(l.ctx)); err != nil {
		l.Errorf("audit mapping upsert failed: %v", err)
	}
	return nil
}

// GetMapping mapping read-back (operator/platform_admin; players sense it via the capability endpoint).
func (l *AdminLogic) GetMapping(spawnGameID, authHeader string) (*types.MappingResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	m, err := l.svcCtx.Mappings.Get(spawnGameID)
	if err != nil {
		if errors.Is(err, model.ErrMappingNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game is not integrated with Courier")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query mapping")
	}
	return &types.MappingResponse{
		SpawnGameId:   m.SpawnGameId,
		CourierGameId: m.CourierGameId,
		Env:           m.Env,
		PartnerId:     m.PartnerId,
		Capabilities: types.Capabilities{
			Login:    m.Capabilities.Login,
			Payment:  m.Capabilities.Payment,
			Download: m.Capabilities.Download,
			Support:  m.Capabilities.Support,
		},
	}, nil
}

// GetMappingInternal read-only mapping query (S2S, for payments to resolve
// spawn_game_id → courier scope; no role check, accessed via X-Internal-Token,
// GP-202 integration gap).
func (l *AdminLogic) GetMappingInternal(spawnGameID string) (*types.MappingResponse, error) {
	m, err := l.svcCtx.Mappings.Get(spawnGameID)
	if err != nil {
		if errors.Is(err, model.ErrMappingNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game is not integrated with Courier")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query mapping")
	}
	return &types.MappingResponse{
		SpawnGameId:   m.SpawnGameId,
		CourierGameId: m.CourierGameId,
		Env:           m.Env,
		PartnerId:     m.PartnerId,
		Capabilities: types.Capabilities{
			Login:    m.Capabilities.Login,
			Payment:  m.Capabilities.Payment,
			Download: m.Capabilities.Download,
			Support:  m.Capabilities.Support,
		},
	}, nil
}

// ListAudit recent audit logs (operator/platform_admin).
func (l *AdminLogic) ListAudit(authHeader string) (*types.ListAuditResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	items, err := l.svcCtx.Audits.ListRecent(50)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query audit logs")
	}
	out := &types.ListAuditResponse{Items: make([]types.AuditItem, 0, len(items))}
	for _, e := range items {
		out.Items = append(out.Items, types.AuditItem{
			Id: e.ID, ActorId: e.ActorID, Action: e.Action, ResourceType: e.ResourceType,
			ResourceId: e.ResourceID, Detail: e.Detail, Ip: e.IP, CreatedAt: e.CreatedAt,
		})
	}
	return out, nil
}

func fmtMappingDetail(m *model.GameMapping) string {
	return fmt.Sprintf(`{"courierGameId":%q,"env":%q,"partnerId":%d,`+
		`"capabilities":{"login":%t,"payment":%t,"download":%t,"support":%t}}`,
		m.CourierGameId, m.Env, m.PartnerId,
		m.Capabilities.Login, m.Capabilities.Payment, m.Capabilities.Download,
		m.Capabilities.Support)
}
