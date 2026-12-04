package logic

// GP-306 server-open planning and reservations (F21): players reserve not-yet-open game servers (idempotent);
// on open, community delivers an in-app notification + realtime-hub remote push (reminder sent once); the game-level
// deduplicated reservation audience doubles as the version/activity notification audience (S2S for promotions to pull).

import (
	"context"
	"errors"
	"net/http"

	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReservationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReservationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReservationLogic {
	return &ReservationLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Reserve reserves a server opening (idempotent: a repeat reservation returns the existing row, created=false).
// The server must belong to the game and not be open yet (already open → 409, no reservation needed).
func (l *ReservationLogic) Reserve(req *types.ServerPathRequest) (*types.ReserveServerResponse, error) {
	userID, _ := l.ctx.Value("user_id").(int64)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	s, err := l.svcCtx.AdminRepository.GetGameServer(req.ServerId)
	if errors.Is(err, model.ErrServerNotFound) || (err == nil && s.GameId != req.Id) {
		return nil, newAPIError(http.StatusNotFound, "server not found")
	}
	if err != nil {
		l.Errorf("get server %d failed: %v", req.ServerId, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query servers")
	}
	if s.Status == model.ServerStatusOpen {
		return nil, newAPIError(http.StatusConflict, "server is already open, no reservation needed")
	}
	_, created, err := l.svcCtx.AdminRepository.ReserveServer(&model.ServerReservation{
		GameId: req.Id, ServerId: req.ServerId, UserId: userID,
	})
	if err != nil {
		l.Errorf("reserve server %d for user %d failed: %v", req.ServerId, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "reservation failed")
	}
	return &types.ReserveServerResponse{
		ServerId: req.ServerId, GameId: req.Id, Status: s.Status,
		PlannedOpenAt: s.PlannedOpenAt, Created: created,
	}, nil
}

// Cancel cancels a reservation (idempotent: succeeds even without a reservation).
func (l *ReservationLogic) Cancel(req *types.ServerPathRequest) error {
	userID, _ := l.ctx.Value("user_id").(int64)
	if userID <= 0 {
		return newAPIError(http.StatusUnauthorized, "not logged in")
	}
	s, err := l.svcCtx.AdminRepository.GetGameServer(req.ServerId)
	if errors.Is(err, model.ErrServerNotFound) || (err == nil && s.GameId != req.Id) {
		return newAPIError(http.StatusNotFound, "server not found")
	}
	if err != nil {
		l.Errorf("get server %d failed: %v", req.ServerId, err)
		return newAPIError(http.StatusInternalServerError, "failed to query servers")
	}
	if err := l.svcCtx.AdminRepository.CancelReservation(req.ServerId, userID); err != nil {
		l.Errorf("cancel reservation server %d user %d failed: %v", req.ServerId, userID, err)
		return newAPIError(http.StatusInternalServerError, "cancel reservation failed")
	}
	return nil
}

// MyReservations the caller's server-open reservations (with the server's current state: name/status/open schedule/whether already notified).
func (l *ReservationLogic) MyReservations() (*types.MyReservationsResponse, error) {
	userID, _ := l.ctx.Value("user_id").(int64)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	rows, err := l.svcCtx.AdminRepository.ListMyReservations(userID, 100)
	if err != nil {
		l.Errorf("list reservations for user %d failed: %v", userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "query reservations failed")
	}
	items := make([]types.MyReservationView, 0, len(rows))
	for _, r := range rows {
		s, err := l.svcCtx.AdminRepository.GetGameServer(r.ServerId)
		if err != nil {
			continue // server deleted: skip (reservation row kept for audit)
		}
		items = append(items, types.MyReservationView{
			GameId: r.GameId, ServerId: r.ServerId, ServerName: s.Name,
			ServerStatus: s.Status, PlannedOpenAt: s.PlannedOpenAt,
			NotifiedAt: r.NotifiedAt, CreatedAt: r.CreatedAt,
		})
	}
	return &types.MyReservationsResponse{Items: items}, nil
}

// ListReservationUsers S2S: game-level deduplicated reservation audience (version/activity notification audience).
func (l *ReservationLogic) ListReservationUsers(gameID string) (*types.InternalReservationUsersResponse, error) {
	users, err := l.svcCtx.AdminRepository.ListReservationUsersByGame(gameID, 10000)
	if err != nil {
		l.Errorf("list reservation users for game %s failed: %v", gameID, err)
		return nil, newAPIError(http.StatusInternalServerError, "query reservation audience failed")
	}
	return &types.InternalReservationUsersResponse{GameId: gameID, UserIds: users}, nil
}
