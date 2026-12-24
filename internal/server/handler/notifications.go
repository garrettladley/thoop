package handler

import (
	"context"

	"github.com/garrettladley/thoop/internal/api"
	"github.com/garrettladley/thoop/internal/service/notification"
	"github.com/garrettladley/thoop/internal/storage"
	"github.com/garrettladley/thoop/internal/xcontext"
	"github.com/garrettladley/thoop/internal/xerrors"
	"github.com/garrettladley/thoop/internal/xslog"
)

const (
	defaultNotificationsLimit = 100
	maxNotificationsLimit     = 1000
)

type Notifications struct {
	service notification.Service
}

func NewNotifications(service notification.Service) *Notifications {
	return &Notifications{service: service}
}

// ListNotifications handles GET /api/notifications requests.
func (h *Notifications) ListNotifications(ctx context.Context, request api.ListNotificationsRequestObject) (api.ListNotificationsResponseObject, error) {
	logger := xslog.FromContext(ctx)

	userID, ok := xcontext.GetWhoopUserID(ctx)
	if !ok {
		return nil, xerrors.Unauthorized(xerrors.WithMessage("missing user context")) //nolint:wrapcheck // constructs our own error, nothing to wrap
	}

	// the generated server parses the params but does not enforce their ranges
	var cursor int64
	if request.Params.Cursor != nil {
		cursor = *request.Params.Cursor
	}
	if cursor < 0 {
		return nil, errInvalidCursor()
	}

	limit := int32(defaultNotificationsLimit)
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if limit <= 0 || limit > maxNotificationsLimit {
		return nil, errInvalidLimit()
	}

	result, err := h.service.GetUnacked(ctx, userID, cursor, limit)
	if err != nil {
		logger.ErrorContext(ctx, "failed to fetch notifications",
			xslog.Error(err),
			xslog.UserID(userID),
		)
		return nil, xerrors.Internal(xerrors.WithMessage("failed to fetch notifications"), xerrors.WithCause(err)) //nolint:wrapcheck // constructs our own error, nothing to wrap
	}

	logger.DebugContext(ctx, "fetched notifications",
		xslog.UserID(userID),
		xslog.Count(len(result.Notifications)),
	)

	return api.ListNotifications200JSONResponse{
		Notifications: toAPINotifications(result.Notifications),
	}, nil
}

// AckNotifications handles POST /api/notifications/ack requests.
func (h *Notifications) AckNotifications(ctx context.Context, request api.AckNotificationsRequestObject) (api.AckNotificationsResponseObject, error) {
	logger := xslog.FromContext(ctx)

	userID, ok := xcontext.GetWhoopUserID(ctx)
	if !ok {
		return nil, xerrors.Unauthorized(xerrors.WithMessage("missing user context")) //nolint:wrapcheck // constructs our own error, nothing to wrap
	}

	traceIDs := request.Body.TraceIds
	if len(traceIDs) == 0 {
		return nil, xerrors.Validation(map[string]string{"trace_ids": "array cannot be empty"}) //nolint:wrapcheck // constructs our own error, nothing to wrap
	}

	if err := h.service.Acknowledge(ctx, userID, traceIDs); err != nil {
		logger.ErrorContext(ctx, "failed to acknowledge notifications",
			xslog.Error(err),
			xslog.UserID(userID),
		)
		return nil, xerrors.Internal(xerrors.WithMessage("failed to acknowledge notifications"), xerrors.WithCause(err)) //nolint:wrapcheck // constructs our own error, nothing to wrap
	}

	logger.DebugContext(ctx, "acknowledged notifications",
		xslog.UserID(userID),
		xslog.Count(len(traceIDs)),
	)

	return api.AckNotifications200JSONResponse{Status: "ok"}, nil
}

func toAPINotifications(notifications []storage.Notification) []api.Notification {
	// never nil, so an empty page encodes as [] rather than null
	out := make([]api.Notification, 0, len(notifications))
	for _, n := range notifications {
		out = append(out, api.Notification{
			ID:         n.ID,
			TraceID:    n.TraceID,
			EntityType: api.NotificationEntityType(n.EntityType),
			EntityID:   n.EntityID,
			Action:     api.NotificationAction(n.Action),
			Timestamp:  n.Timestamp,
		})
	}
	return out
}

func errInvalidCursor() *xerrors.Error {
	return xerrors.BadRequest(xerrors.WithMessage("invalid cursor parameter (expected non-negative integer)"))
}

func errInvalidLimit() *xerrors.Error {
	return xerrors.BadRequest(xerrors.WithMessage("invalid limit parameter (must be 1-1000)"))
}
