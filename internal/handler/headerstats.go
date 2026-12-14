package handler

import (
	"context"
	"fmt"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/store"
)

// HeaderStatsData computes the data for the "header-stats" fragment. It is the
// single place building it; errors are returned, not swallowed.
func HeaderStatsData(ctx context.Context, db store.DBTX, user *auth.RequestUser) (map[string]any, error) {
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("header stats: get settings: %w", err)
	}
	balance, err := store.GetUserBalance(ctx, db, user.ID)
	if err != nil {
		return nil, fmt.Errorf("header stats: user balance: %w", err)
	}
	data := map[string]any{
		"UserBalance": balance,
		"Settings":    settings,
		"User":        user,
	}
	// Leaderboard data (total balance, rank) is only computed and sent when
	// the viewer may see it: admins always, members if enabled in settings.
	showLeaderboard := user.IsAdmin || settings.ShowLeaderboard
	data["ShowLeaderboard"] = showLeaderboard
	if showLeaderboard {
		totalBalance, err := store.GetAllBalancesSum(ctx, db)
		if err != nil {
			return nil, fmt.Errorf("header stats: total balance: %w", err)
		}
		rank, total, err := store.GetUserRank(ctx, db, user.ID)
		if err != nil {
			return nil, fmt.Errorf("header stats: rank: %w", err)
		}
		data["TotalBalance"] = totalBalance
		data["UserRank"] = rank
		data["TotalUsers"] = total
	}
	if user.IsAdmin {
		negativeSum, err := store.GetNegativeBalancesSum(ctx, db)
		if err != nil {
			return nil, fmt.Errorf("header stats: negative balances: %w", err)
		}
		data["NegativeBalancesSum"] = negativeSum
	}
	return data, nil
}

// ActorFrom builds a ledger actor from the authenticated user.
func ActorFrom(u *auth.RequestUser) ledger.Actor {
	return ledger.Actor{ID: u.ID, IsAdmin: u.IsAdmin, IsKiosk: u.IsKiosk}
}

// NewAuditEvent builds an audit event for an action by user. targetID may be 0
// for actions without a target row.
func NewAuditEvent(user *auth.RequestUser, action, targetType string, targetID int64, details map[string]any) store.AuditEvent {
	e := store.AuditEvent{
		ActorEmail: user.Email,
		Action:     action,
		TargetType: targetType,
		Details:    details,
	}
	uid := user.ID
	e.ActorUserID = &uid
	if targetID != 0 {
		id := targetID
		e.TargetID = &id
	}
	return e
}
