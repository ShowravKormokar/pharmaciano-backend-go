package notification

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"backend/internal/platform/db"
	"backend/internal/platform/outbox"
)

const (
	aiForecastCompletedEvent = "ai.forecast.completed"
	aiForecastFailedEvent    = "ai.forecast.failed"
	aiForecastConsumer       = "notification.ai_forecast.v1"
)

type aiForecastEventPayload struct {
	RunID         uuid.UUID `json:"run_id"`
	RequestedByID uuid.UUID `json:"requested_by_user_id"`
	ForecastType  string    `json:"forecast_type"`
}

type aiForecastNotification struct {
	category string
	title    string
	message  string
	data     map[string]any
}

type aiForecastEventHandler struct {
	db *db.DB
}

// RegisterAIOutboxHandlers registers the approved AI completion events with
// the existing outbox worker. The handler writes the receipt and inbox rows
// using the transaction owned by the outbox consumer.
func RegisterAIOutboxHandlers(registry *outbox.Registry, database *db.DB) error {
	if registry == nil || database == nil {
		return errors.New("notification: outbox registry and database are required")
	}
	handler := &aiForecastEventHandler{db: database}
	for _, eventType := range []string{aiForecastCompletedEvent, aiForecastFailedEvent} {
		if err := registry.Register(eventType, handler.handle); err != nil {
			return fmt.Errorf("notification: register %s handler: %w", eventType, err)
		}
	}
	return nil
}

func (h *aiForecastEventHandler) handle(ctx context.Context, event outbox.Event) error {
	notification, payload, err := buildAIForecastNotification(event)
	if err != nil {
		return outbox.Permanent(err)
	}
	if !h.db.InTransaction(ctx) {
		return errors.New("notification: AI event requires the outbox transaction")
	}

	payloadHash := sha256.Sum256(event.Payload)
	var receiptID uuid.UUID
	err = h.db.FromCtx(ctx).QueryRow(ctx, `
		INSERT INTO notification_event_receipts (
			organization_id, consumer_name, event_id, event_type, result, payload_hash
		)
		VALUES ($1, $2, $3, $4, 'ignored', $5)
		ON CONFLICT (organization_id, consumer_name, event_id) DO NOTHING
		RETURNING event_id`,
		event.OrganizationID, aiForecastConsumer, event.ID, event.EventType,
		hex.EncodeToString(payloadHash[:]),
	).Scan(&receiptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("notification: create AI event receipt: %w", err)
	}

	var eligible bool
	if err := h.db.FromCtx(ctx).QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM users
			WHERE id = $1 AND organization_id = $2
			  AND status = 'active' AND deleted_at IS NULL
		)`,
		payload.RequestedByID, event.OrganizationID,
	).Scan(&eligible); err != nil {
		return fmt.Errorf("notification: resolve AI event recipient: %w", err)
	}
	if !eligible {
		return h.finishReceipt(ctx, event, nil, "suppressed")
	}

	var enabled bool
	if err := h.db.FromCtx(ctx).QueryRow(ctx, `
		SELECT COALESCE((
			SELECT enabled
			FROM notification_preferences
			WHERE organization_id = $1 AND user_id = $2
			  AND category = $3 AND channel = 'in_app'
		), true)`,
		event.OrganizationID, payload.RequestedByID, notification.category,
	).Scan(&enabled); err != nil {
		return fmt.Errorf("notification: resolve AI event preference: %w", err)
	}
	if !enabled {
		return h.finishReceipt(ctx, event, nil, "suppressed")
	}

	data, err := json.Marshal(notification.data)
	if err != nil {
		return fmt.Errorf("notification: encode AI notification data: %w", err)
	}
	notificationID := uuid.New()
	err = h.db.FromCtx(ctx).QueryRow(ctx, `
		INSERT INTO notifications (
			id, organization_id, branch_id, event_id, source_module,
			source_event_type, source_aggregate_type, source_aggregate_id,
			source_aggregate_version, type, priority, title, message, data,
			created_at
		)
		VALUES ($1, $2, $3, $4, 'ai', $5, 'ai_run', $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (organization_id, event_id, type)
			WHERE event_id IS NOT NULL DO NOTHING
		RETURNING id`,
		notificationID, event.OrganizationID, event.BranchID, event.ID,
		event.EventType, payload.RunID, event.AggregateVersion, notification.category,
		map[bool]string{true: "high", false: "normal"}[event.EventType == aiForecastFailedEvent],
		notification.title, notification.message, data, time.Now().UTC(),
	).Scan(&notificationID)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := h.db.FromCtx(ctx).QueryRow(ctx, `
			SELECT id FROM notifications
			WHERE organization_id = $1 AND event_id = $2 AND type = $3`,
			event.OrganizationID, event.ID, notification.category,
		).Scan(&notificationID); err != nil {
			return fmt.Errorf("notification: resolve existing AI notification: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("notification: create AI notification: %w", err)
	}

	if _, err := h.db.FromCtx(ctx).Exec(ctx, `
		INSERT INTO notification_recipients (organization_id, notification_id, user_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (organization_id, notification_id, user_id) DO NOTHING`,
		event.OrganizationID, notificationID, payload.RequestedByID,
	); err != nil {
		return fmt.Errorf("notification: create AI notification recipient: %w", err)
	}
	return h.finishReceipt(ctx, event, &notificationID, "created")
}

func (h *aiForecastEventHandler) finishReceipt(ctx context.Context, event outbox.Event, notificationID *uuid.UUID, result string) error {
	tag, err := h.db.FromCtx(ctx).Exec(ctx, `
		UPDATE notification_event_receipts
		SET result = $1, notification_id = $2
		WHERE organization_id = $3 AND consumer_name = $4 AND event_id = $5`,
		result, notificationID, event.OrganizationID, aiForecastConsumer, event.ID,
	)
	if err != nil {
		return fmt.Errorf("notification: finish AI event receipt: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("notification: AI event receipt disappeared during processing")
	}
	return nil
}

func buildAIForecastNotification(event outbox.Event) (aiForecastNotification, aiForecastEventPayload, error) {
	var result aiForecastNotification
	var payload aiForecastEventPayload
	if event.SourceModule != "ai" || event.SchemaVersion != 1 ||
		event.AggregateType != "ai_run" || event.AggregateID == uuid.Nil ||
		event.AggregateVersion < 1 || event.OrganizationID == uuid.Nil ||
		event.ID == uuid.Nil || event.OccurredAt.IsZero() {
		return result, payload, errors.New("notification: invalid AI forecast event envelope")
	}
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return result, payload, fmt.Errorf("notification: decode AI forecast event: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return result, payload, errors.New("notification: AI forecast event must contain one JSON object")
	}
	if payload.RunID == uuid.Nil || payload.RunID != event.AggregateID ||
		payload.RequestedByID == uuid.Nil {
		return result, payload, errors.New("notification: AI forecast event has invalid run or recipient")
	}
	if !allowedAIForecastType(payload.ForecastType) {
		return result, payload, errors.New("notification: AI forecast event has unsupported forecast type")
	}

	switch event.EventType {
	case aiForecastCompletedEvent:
		result = aiForecastNotification{
			category: "ai.forecast_ready",
			title:    "AI forecast ready",
			message:  "Your requested forecast is ready.",
		}
	case aiForecastFailedEvent:
		result = aiForecastNotification{
			category: "ai.forecast_failed",
			title:    "AI forecast failed",
			message:  "Your requested forecast could not be completed.",
		}
	default:
		return result, payload, errors.New("notification: unsupported AI forecast event type")
	}
	result.data = map[string]any{
		"run_id":        payload.RunID,
		"forecast_type": payload.ForecastType,
	}
	return result, payload, nil
}

func allowedAIForecastType(value string) bool {
	switch value {
	case "demand", "restock", "business_summary", "product_mix":
		return true
	default:
		return false
	}
}
