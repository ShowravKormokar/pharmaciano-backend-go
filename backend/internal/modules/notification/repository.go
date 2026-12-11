package notification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"backend/internal/common"
	appctx "backend/internal/common/context"
	errs "backend/internal/errors"
	"backend/internal/platform/db"
	"backend/pkg/pagination"

	"github.com/jackc/pgx/v5/pgconn"
)

var ErrNotFound = errors.New("notification: not found or not owned")

type Repository struct {
	db          *db.DB
	cursorCodec *pagination.CursorCodec
}

func NewRepository(database *db.DB, cursorCodec *pagination.CursorCodec) *Repository {
	return &Repository{db: database, cursorCodec: cursorCodec}
}

func (r *Repository) Ping(ctx context.Context) error {
	return r.db.Ping(ctx)
}

func (r *Repository) List(ctx context.Context, orgID uuid.UUID, userID uuid.UUID, branchIDs []uuid.UUID, f InboxFilter) ([]NotificationDTO, int64, bool, error) {
	if orgID == uuid.Nil || userID == uuid.Nil {
		return nil, 0, false, errs.Validation("organization and user are required")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	args := []any{orgID, userID}
	where := []string{"r.organization_id = $1", "r.user_id = $2"}
	argN := 2

	if f.IsRead != nil {
		if *f.IsRead {
			where = append(where, "r.read_at IS NOT NULL")
		} else {
			where = append(where, "r.read_at IS NULL")
		}
	}
	where = append(where, "r.dismissed_at IS NULL")
	if f.Type != "" {
		argN++
		args = append(args, f.Type)
		where = append(where, "n.type = $"+strconv.Itoa(argN))
	}
	if f.Priority != "" {
		if !f.Priority.Valid() {
			return nil, 0, false, errs.Validation("priority must be low, normal, high or critical")
		}
		argN++
		args = append(args, string(f.Priority))
		where = append(where, "n.priority = $"+strconv.Itoa(argN))
	}
	if f.From != nil {
		argN++
		args = append(args, *f.From)
		where = append(where, "n.created_at >= $"+strconv.Itoa(argN))
	}
	if f.To != nil {
		argN++
		args = append(args, *f.To)
		where = append(where, "n.created_at < $"+strconv.Itoa(argN))
	}
	branchPredicate, args := branchVisibilityPredicate("n", branchIDs, args)
	where = append(where, branchPredicate)
	argN = len(args)
	argN++
	args = append(args, time.Now().UTC())
	where = append(where, "(n.expires_at IS NULL OR n.expires_at > $"+strconv.Itoa(argN)+")")
	countArgs := append([]any(nil), args...)
	countWhere := append([]string(nil), where...)

	var cursor *pagination.Cursor
	if f.Cursor != "" {
		decoded, err := r.cursorCodec.Decode(f.Cursor)
		if err != nil || decoded.CreatedAt.IsZero() || decoded.ID == uuid.Nil {
			return nil, 0, false, errs.Validation("invalid pagination cursor")
		}
		// Handler provides a canonical sort key. Do not allow a cursor from a
		// different principal, scope, or filter to be reused.
		if err := decoded.ValidateSortKey(inboxSortKeyForRepository(orgID, userID, branchIDs, f)); err != nil {
			return nil, 0, false, errs.Validation("invalid pagination cursor")
		}
		cursor = &decoded
	}
	if cursor != nil {
		argN++
		args = append(args, cursor.CreatedAt)
		argN++
		args = append(args, cursor.ID)
		where = append(where, "(n.created_at, n.id) < ($"+strconv.Itoa(argN-1)+", $"+strconv.Itoa(argN)+")")
	}

	var total int64
	countQuery := `
		SELECT COUNT(*)
		FROM notification_recipients AS r
		JOIN notifications AS n ON n.id = r.notification_id AND n.organization_id = r.organization_id
		WHERE ` + strings.Join(countWhere, " AND ")
	if err := r.db.ReadFromCtx(ctx).QueryRow(ctx, countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, false, errs.DatabaseError(err)
	}

	query := `
		SELECT n.id, n.type, n.priority, n.title, n.message, n.data, n.action_url,
		       n.branch_id, n.created_at, n.expires_at,
		       r.read_at, r.dismissed_at
		FROM notification_recipients AS r
		JOIN notifications AS n ON n.id = r.notification_id AND n.organization_id = r.organization_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY n.created_at DESC, n.id DESC
		LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, limit+1)

	rows, err := r.db.ReadFromCtx(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, 0, false, errs.DatabaseError(err)
	}
	defer rows.Close()

	items := make([]NotificationDTO, 0, limit)
	for rows.Next() {
		var item NotificationDTO
		var branchID *uuid.UUID
		var readAt, dismissedAt *time.Time
		var data []byte
		var actionURL *string
		if err := rows.Scan(
			&item.ID, &item.Type, &item.Priority, &item.Title, &item.Message,
			&data, &actionURL, &branchID, &item.CreatedAt, &item.ExpiresAt,
			&readAt, &dismissedAt,
		); err != nil {
			return nil, 0, false, errs.DatabaseError(err)
		}
		if branchID != nil {
			item.BranchID = branchID
		}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &item.Data); err != nil {
				return nil, 0, false, errs.DatabaseError(err)
			}
		}
		item.ActionURL = actionURL
		item.ReadAt = readAt
		item.DismissedAt = dismissedAt
		item.Priority = Priority(item.Priority)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, errs.DatabaseError(err)
	}

	hasMore := false
	if len(items) > limit {
		hasMore = true
		items = items[:len(items)-1]
	}
	return items, total, hasMore, nil
}

func (r *Repository) UnreadCount(ctx context.Context, orgID uuid.UUID, userID uuid.UUID) (UnreadCountDTO, error) {
	if orgID == uuid.Nil || userID == uuid.Nil {
		return UnreadCountDTO{}, errs.Validation("organization and user are required")
	}
	branchIDs := appctx.BranchIDs(ctx)
	args := []any{orgID, userID, time.Now().UTC()}
	branchPredicate, args := branchVisibilityPredicate("n", branchIDs, args)
	query := `
		SELECT COUNT(*), COALESCE(MAX(n.created_at), MAX(r.created_at), '1970-01-01'::timestamptz)
		FROM notification_recipients AS r
		JOIN notifications AS n ON n.id = r.notification_id AND n.organization_id = r.organization_id
		WHERE r.organization_id = $1 AND r.user_id = $2
		  AND r.read_at IS NULL AND r.dismissed_at IS NULL
		  AND (n.expires_at IS NULL OR n.expires_at > $3)
		  AND ` + branchPredicate
	var count int64
	var updatedAt time.Time
	err := r.db.ReadFromCtx(ctx).QueryRow(ctx, query, args...).Scan(&count, &updatedAt)
	if err != nil {
		return UnreadCountDTO{}, errs.DatabaseError(err)
	}
	return UnreadCountDTO{Count: count, UpdatedAt: updatedAt}, nil
}

func (r *Repository) MarkRead(ctx context.Context, orgID uuid.UUID, userID uuid.UUID, notificationID uuid.UUID) error {
	if orgID == uuid.Nil || userID == uuid.Nil || notificationID == uuid.Nil {
		return errs.Validation("organization, user and notification id are required")
	}
	now := time.Now().UTC()
	args := []any{orgID, userID, notificationID, now}
	branchIDs := appctx.BranchIDs(ctx)
	branchPredicate, args := branchVisibilityPredicate("n", branchIDs, args)
	query := `
		UPDATE notification_recipients AS r
		SET read_at = COALESCE(r.read_at, $4)
		FROM notifications AS n
		WHERE n.id = r.notification_id
		  AND n.organization_id = r.organization_id
		  AND n.organization_id = $1
		  AND r.user_id = $2
		  AND r.notification_id = $3
		  AND r.dismissed_at IS NULL
		  AND (n.expires_at IS NULL OR n.expires_at > $4)
		  AND ` + branchPredicate
	tag, err := r.db.FromCtx(ctx).Exec(ctx, query, args...)
	if err != nil {
		return errs.DatabaseError(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.NotFound("notification")
	}
	return nil
}

func (r *Repository) MarkAllRead(ctx context.Context, orgID uuid.UUID, userID uuid.UUID) (int64, time.Time, error) {
	if orgID == uuid.Nil || userID == uuid.Nil {
		return 0, time.Time{}, errs.Validation("organization and user are required")
	}
	now := time.Now().UTC()
	var affected int64
	branchIDs := appctx.BranchIDs(ctx)
	const batchSize = 500
	for {
		batchAffected := int64(0)
		err := r.db.WithTx(ctx, func(txCtx context.Context) error {
			args := []any{orgID, userID, now, batchSize}
			branchPredicate, args := branchVisibilityPredicate("n", branchIDs, args)
			query := `
				WITH candidates AS (
					SELECT r.id
					FROM notification_recipients AS r
					JOIN notifications AS n
					  ON n.id = r.notification_id AND n.organization_id = r.organization_id
					WHERE r.organization_id = $1 AND r.user_id = $2
					  AND r.read_at IS NULL AND r.dismissed_at IS NULL
					  AND (n.expires_at IS NULL OR n.expires_at > $3)
					  AND ` + branchPredicate + `
					ORDER BY r.created_at, r.id
					LIMIT $4
					FOR UPDATE OF r
				), updated AS (
					UPDATE notification_recipients AS r
					SET read_at = COALESCE(r.read_at, $3)
					FROM candidates AS c
					WHERE r.id = c.id
					RETURNING r.id
				)
				SELECT count(*) FROM updated`
			return r.db.FromCtx(txCtx).QueryRow(txCtx, query, args...).Scan(&batchAffected)
		})
		if err != nil {
			return affected, time.Time{}, errs.DatabaseError(err)
		}
		affected += batchAffected
		if batchAffected < batchSize {
			break
		}
	}
	return affected, now, nil
}

func (r *Repository) Dismiss(ctx context.Context, orgID uuid.UUID, userID uuid.UUID, notificationID uuid.UUID) error {
	if orgID == uuid.Nil || userID == uuid.Nil || notificationID == uuid.Nil {
		return errs.Validation("organization, user and notification id are required")
	}
	now := time.Now().UTC()
	args := []any{orgID, userID, notificationID, now}
	branchIDs := appctx.BranchIDs(ctx)
	branchPredicate, args := branchVisibilityPredicate("n", branchIDs, args)
	query := `
		UPDATE notification_recipients AS r
		SET dismissed_at = COALESCE(r.dismissed_at, $4)
		FROM notifications AS n
		WHERE n.id = r.notification_id
		  AND n.organization_id = r.organization_id
		  AND n.organization_id = $1
		  AND r.user_id = $2
		  AND r.notification_id = $3
		  AND ` + branchPredicate
	tag, err := r.db.FromCtx(ctx).Exec(ctx, query, args...)
	if err != nil {
		return errs.DatabaseError(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.NotFound("notification")
	}
	return nil
}

func (r *Repository) CreateBroadcast(ctx context.Context, orgID uuid.UUID, creatorID uuid.UUID, req BroadcastRequest) (*NotificationBroadcast, error) {
	if orgID == uuid.Nil || creatorID == uuid.Nil {
		return nil, errs.Validation("organization and creator are required")
	}
	if !req.Scope.Valid() {
		return nil, errs.Validation("scope must be org, branch, role or user")
	}
	switch req.Scope {
	case BroadcastScopeOrg:
		if req.TargetID != nil {
			return nil, errs.Validation("target_id must be null for org scope")
		}
	case BroadcastScopeBranch, BroadcastScopeRole, BroadcastScopeUser:
		if req.TargetID == nil || *req.TargetID == uuid.Nil {
			return nil, errs.Validation("target_id is required for " + string(req.Scope) + " scope")
		}
	}
	if !req.Priority.Valid() {
		req.Priority = PriorityNormal
	}
	if req.Title == "" || req.Message == "" {
		return nil, errs.Validation("title and message are required")
	}
	id := uuid.New()
	now := time.Now().UTC()
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if idempotencyKey == "" {
		return nil, errs.Validation("Idempotency-Key is required")
	}
	normalized := struct {
		Scope     BroadcastScope `json:"scope"`
		TargetID  *uuid.UUID     `json:"target_id"`
		Title     string         `json:"title"`
		Message   string         `json:"message"`
		Priority  Priority       `json:"priority"`
		ActionURL *string        `json:"action_url"`
	}{req.Scope, req.TargetID, req.Title, req.Message, req.Priority, req.ActionURL}
	normalizedJSON, err := json.Marshal(normalized)
	if err != nil {
		return nil, errs.Internal(fmt.Errorf("normalize broadcast request: %w", err))
	}
	reqHash := sha256.Sum256(normalizedJSON)
	hash := hex.EncodeToString(reqHash[:])

	var broadcast NotificationBroadcast
	const query = `
		INSERT INTO notification_broadcasts (
			id, organization_id, creator_user_id, scope, target_id, title, message,
			priority, action_url, status, requested_at, idempotency_key, request_hash,
			created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14)
		RETURNING
			id, organization_id, creator_user_id, scope, target_id, title, message,
			priority, action_url, status, requested_at, started_at, finished_at,
			audience_count, inserted_count, suppressed_count, failed_count,
			idempotency_key, request_hash, failure_code, created_at, updated_at
	`
	err = r.db.FromCtx(ctx).QueryRow(ctx, query,
		id, orgID, creatorID, string(req.Scope), req.TargetID, req.Title, req.Message,
		string(req.Priority), req.ActionURL, BroadcastStatusPending, now,
		idempotencyKey, hash, now,
	).Scan(
		&broadcast.ID, &broadcast.OrganizationID, &broadcast.CreatorUserID,
		&broadcast.Scope, &broadcast.TargetID, &broadcast.Title, &broadcast.Message,
		&broadcast.Priority, &broadcast.ActionURL, &broadcast.Status, &broadcast.RequestedAt,
		&broadcast.StartedAt, &broadcast.FinishedAt, &broadcast.AudienceCount,
		&broadcast.InsertedCount, &broadcast.SuppressedCount, &broadcast.FailedCount,
		&broadcast.IdempotencyKey, &broadcast.RequestHash, &broadcast.FailureCode,
		&broadcast.CreatedAt, &broadcast.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			const existingQuery = `
				SELECT id, organization_id, creator_user_id, scope, target_id, title, message,
				       priority, action_url, status, requested_at, started_at, finished_at,
				       audience_count, inserted_count, suppressed_count, failed_count,
				       idempotency_key, request_hash, failure_code, created_at, updated_at
				FROM notification_broadcasts
				WHERE organization_id = $1 AND idempotency_key = $2`
			if scanErr := r.db.FromCtx(ctx).QueryRow(ctx, existingQuery, orgID, idempotencyKey).Scan(
				&broadcast.ID, &broadcast.OrganizationID, &broadcast.CreatorUserID,
				&broadcast.Scope, &broadcast.TargetID, &broadcast.Title, &broadcast.Message,
				&broadcast.Priority, &broadcast.ActionURL, &broadcast.Status, &broadcast.RequestedAt,
				&broadcast.StartedAt, &broadcast.FinishedAt, &broadcast.AudienceCount,
				&broadcast.InsertedCount, &broadcast.SuppressedCount, &broadcast.FailedCount,
				&broadcast.IdempotencyKey, &broadcast.RequestHash, &broadcast.FailureCode,
				&broadcast.CreatedAt, &broadcast.UpdatedAt,
			); scanErr == nil {
				if broadcast.RequestHash != hash {
					return nil, errs.New(errs.CodeIdempotencyConflict, "the same Idempotency-Key was used with a different broadcast")
				}
				broadcast.BaseModel = common.BaseModel{ID: broadcast.ID, CreatedAt: broadcast.CreatedAt, UpdatedAt: broadcast.UpdatedAt}
				return &broadcast, nil
			}
		}
		return nil, errs.DatabaseError(err)
	}
	broadcast.BaseModel = common.BaseModel{
		ID:        broadcast.ID,
		CreatedAt: broadcast.CreatedAt,
		UpdatedAt: broadcast.UpdatedAt,
	}
	return &broadcast, nil
}

func branchVisibilityPredicate(alias string, branchIDs []uuid.UUID, args []any) (string, []any) {
	if len(branchIDs) == 0 {
		return "TRUE", args
	}
	args = append(args, branchIDs)
	return "(" + alias + ".branch_id IS NULL OR " + alias + ".branch_id = ANY($" +
		strconv.Itoa(len(args)) + "::uuid[]))", args
}

func inboxSortKeyForRepository(orgID uuid.UUID, userID uuid.UUID, branchIDs []uuid.UUID, f InboxFilter) string {
	branchParts := make([]string, 0, len(branchIDs))
	for _, id := range branchIDs {
		branchParts = append(branchParts, id.String())
	}
	isRead := ""
	if f.IsRead != nil {
		if *f.IsRead {
			isRead = "true"
		} else {
			isRead = "false"
		}
	}
	from, to := "", ""
	if f.From != nil {
		from = f.From.UTC().Format(time.RFC3339Nano)
	}
	if f.To != nil {
		to = f.To.UTC().Format(time.RFC3339Nano)
	}
	return "notifications:inbox:v1:" + strings.Join([]string{
		orgID.String(), userID.String(), strings.Join(branchParts, ","),
		isRead, f.Type, string(f.Priority), from, to,
	}, ":")
}
