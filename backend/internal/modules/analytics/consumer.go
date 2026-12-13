package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"backend/internal/platform/db"
	"backend/internal/platform/outbox"
	"backend/internal/platform/telemetry"
)

const (
	SaleCompletedEventType = "sale.completed"
	SaleReturnedEventType  = "sale.returned"
	SaleVoidedEventType    = "sale.voided"

	salesConsumerName = "analytics_sales_daily"
	salesProjectionV1 = 1
)

type saleProjectionPayload struct {
	SaleID          uuid.UUID `json:"sale_id"`
	OperationID     uuid.UUID `json:"operation_id"`
	SoldAt          time.Time `json:"sold_at"`
	CurrencyCode    string    `json:"currency_code"`
	GrossMinor      int64     `json:"gross_minor"`
	DiscountMinor   int64     `json:"discount_minor"`
	TaxMinor        int64     `json:"tax_minor"`
	NetMinor        int64     `json:"net_minor"`
	ReturnMinor     int64     `json:"return_minor"`
	UnitsSold       int64     `json:"units_sold"`
	SourceOperation string    `json:"source_operation"`
}

func RegisterSalesHandlers(
	registry *outbox.Registry,
	database *db.DB,
	metrics *telemetry.Metrics,
	timezone string,
) error {
	if registry == nil {
		return fmt.Errorf("analytics: outbox registry is required")
	}
	if database == nil {
		return fmt.Errorf("analytics: database is required")
	}
	if timezone == "" {
		timezone = "Asia/Dhaka"
	}
	consumer := NewSalesProjectionConsumer(database, metrics, timezone)
	if err := registry.Register(SaleCompletedEventType, consumer.Handle); err != nil {
		return err
	}
	if err := registry.Register(SaleReturnedEventType, consumer.Handle); err != nil {
		return err
	}
	if err := registry.Register(SaleVoidedEventType, consumer.Handle); err != nil {
		return err
	}
	return nil
}

type SalesProjectionConsumer struct {
	db       *db.DB
	metrics  *telemetry.Metrics
	timezone string
}

func NewSalesProjectionConsumer(database *db.DB, metrics *telemetry.Metrics, timezone string) *SalesProjectionConsumer {
	if timezone == "" {
		timezone = "Asia/Dhaka"
	}
	return &SalesProjectionConsumer{db: database, metrics: metrics, timezone: timezone}
}

func (c *SalesProjectionConsumer) Handle(ctx context.Context, event outbox.Event) error {
	if c == nil || c.db == nil {
		return outbox.Permanent(fmt.Errorf("analytics: sales consumer database is not configured"))
	}
	if event.SchemaVersion != 1 {
		return outbox.Permanent(fmt.Errorf("analytics: unsupported sale event schema version %d", event.SchemaVersion))
	}
	if event.OrganizationID == uuid.Nil || event.AggregateID == uuid.Nil || event.BranchID == nil {
		return outbox.Permanent(fmt.Errorf("analytics: sale event requires tenant, aggregate and branch scope"))
	}
	if event.EventType != SaleCompletedEventType &&
		event.EventType != SaleReturnedEventType &&
		event.EventType != SaleVoidedEventType {
		return outbox.Permanent(fmt.Errorf("analytics: unsupported sale event type %q", event.EventType))
	}

	var payload saleProjectionPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return outbox.Permanent(fmt.Errorf("analytics: invalid sale event payload: %w", err))
	}
	if payload.SaleID == uuid.Nil || payload.OperationID == uuid.Nil ||
		payload.SoldAt.IsZero() || payload.CurrencyCode != "BDT" ||
		payload.GrossMinor < 0 || payload.DiscountMinor < 0 ||
		payload.TaxMinor < 0 || payload.NetMinor < 0 ||
		payload.ReturnMinor < 0 || payload.UnitsSold < 0 {
		return outbox.Permanent(fmt.Errorf("analytics: sale event payload failed invariants"))
	}

	loc, err := time.LoadLocation(c.timezone)
	if err != nil {
		return outbox.Permanent(fmt.Errorf("analytics: invalid business timezone %q", c.timezone))
	}
	businessDate := dateOnly(payload.SoldAt.In(loc))

	saleCountDelta := int64(1)
	grossDelta := payload.GrossMinor
	discountDelta := payload.DiscountMinor
	taxDelta := payload.TaxMinor
	netDelta := payload.NetMinor
	returnDelta := payload.ReturnMinor
	unitsDelta := payload.UnitsSold
	if event.EventType == SaleReturnedEventType {
		saleCountDelta = 0
		grossDelta = 0
		discountDelta = 0
		taxDelta = 0
		netDelta = -payload.NetMinor
		returnDelta = payload.ReturnMinor
		unitsDelta = -payload.UnitsSold
	} else if event.EventType == SaleVoidedEventType {
		saleCountDelta = -1
		grossDelta = -payload.GrossMinor
		discountDelta = -payload.DiscountMinor
		taxDelta = -payload.TaxMinor
		netDelta = -payload.NetMinor
		returnDelta = -payload.ReturnMinor
		unitsDelta = -payload.UnitsSold
	}

	const insertContribution = `
		INSERT INTO analytics_sales_daily_contribution (
			organization_id, branch_id, business_date, currency, event_id,
			source_module, aggregate_type, aggregate_id, aggregate_version,
			source_operation_id, occurred_at,
			completed_sale_count_delta, gross_sales_delta, discount_total_delta,
			tax_total_delta, net_sales_delta, return_total_delta, units_sold_delta
		) VALUES (
			$1,$2,$3::date,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18
		)
		ON CONFLICT (event_id) DO NOTHING`
	tag, err := c.db.FromCtx(ctx).Exec(ctx, insertContribution,
		event.OrganizationID, *event.BranchID, businessDate, payload.CurrencyCode, event.ID,
		event.SourceModule, event.AggregateType, event.AggregateID, event.AggregateVersion,
		payload.OperationID, event.OccurredAt,
		saleCountDelta, grossDelta, discountDelta, taxDelta, netDelta, returnDelta, unitsDelta,
	)
	if err != nil {
		return fmt.Errorf("analytics: insert sales contribution: %w", err)
	}
	if tag.RowsAffected() == 0 {
		c.observeCompleted(event.EventType)
		return nil
	}

	const upsertProjection = `
		INSERT INTO analytics_sales_daily (
			organization_id, branch_id, business_date, currency,
			completed_sale_count, gross_sales, discount_total, tax_total,
			net_sales, return_total, units_sold,
			projection_version, source_status, data_as_of, source_watermark
		) VALUES (
			$1,$2,$3::date,$4,$5,$6,$7,$8,$9,$10,$11,$12,'current',$13,$14
		)
		ON CONFLICT (organization_id, branch_id, business_date, currency) DO UPDATE SET
			completed_sale_count = analytics_sales_daily.completed_sale_count + EXCLUDED.completed_sale_count,
			gross_sales = analytics_sales_daily.gross_sales + EXCLUDED.gross_sales,
			discount_total = analytics_sales_daily.discount_total + EXCLUDED.discount_total,
			tax_total = analytics_sales_daily.tax_total + EXCLUDED.tax_total,
			net_sales = analytics_sales_daily.net_sales + EXCLUDED.net_sales,
			return_total = analytics_sales_daily.return_total + EXCLUDED.return_total,
			units_sold = analytics_sales_daily.units_sold + EXCLUDED.units_sold,
			projection_version = GREATEST(analytics_sales_daily.projection_version, EXCLUDED.projection_version),
			source_status = CASE
				WHEN analytics_sales_daily.source_status = 'degraded' THEN 'degraded'
				WHEN analytics_sales_daily.source_status = 'rebuilding' THEN 'rebuilding'
				ELSE EXCLUDED.source_status
			END,
			data_as_of = GREATEST(analytics_sales_daily.data_as_of, EXCLUDED.data_as_of),
			source_watermark = CASE
				WHEN analytics_sales_daily.source_watermark IS NULL THEN EXCLUDED.source_watermark
				WHEN EXCLUDED.source_watermark > analytics_sales_daily.source_watermark THEN EXCLUDED.source_watermark
				ELSE analytics_sales_daily.source_watermark
			END,
			updated_at = now()`
	if _, err := c.db.FromCtx(ctx).Exec(ctx, upsertProjection,
		event.OrganizationID, *event.BranchID, businessDate, payload.CurrencyCode,
		saleCountDelta, grossDelta, discountDelta, taxDelta, netDelta, returnDelta, unitsDelta,
		salesProjectionV1, event.OccurredAt, event.ID.String(),
	); err != nil {
		return fmt.Errorf("analytics: apply sales projection: %w", err)
	}

	const upsertCheckpoint = `
		INSERT INTO analytics_projection_checkpoints (
			consumer_name, organization_id, projection_name, schema_version,
			source_cursor, source_sequence, watermark, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,now())
		ON CONFLICT (organization_id, consumer_name, projection_name) DO UPDATE SET
			schema_version = EXCLUDED.schema_version,
			source_cursor = EXCLUDED.source_cursor,
			source_sequence = GREATEST(analytics_projection_checkpoints.source_sequence, EXCLUDED.source_sequence),
			watermark = GREATEST(analytics_projection_checkpoints.watermark, EXCLUDED.watermark),
			updated_at = now()`
	if _, err := c.db.FromCtx(ctx).Exec(ctx, upsertCheckpoint,
		salesConsumerName, event.OrganizationID, salesConsumerName,
		salesProjectionV1, event.ID.String(), event.AggregateVersion, event.OccurredAt,
	); err != nil {
		return fmt.Errorf("analytics: update sales checkpoint: %w", err)
	}
	c.observeCompleted(event.EventType)
	return nil
}

func (c *SalesProjectionConsumer) observeCompleted(eventType string) {
	if c == nil || c.metrics == nil {
		return
	}
	c.metrics.AnalyticsProjectionEvents.WithLabelValues(salesConsumerName, "completed").Inc()
}
