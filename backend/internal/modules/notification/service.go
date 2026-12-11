package notification

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"

	errs "backend/internal/errors"
	"backend/internal/platform/db"
)

// Service owns notification read/dismiss/broadcast business rules. It never
// mutates Inventory, Purchase, Sale, or Ledger tables.
type Service struct {
	repo *Repository
	pub  *publisher // optional realtime hint; nil disables Phase 4 push
}

func NewService(repo *Repository, pub *publisher) *Service {
	return &Service{repo: repo, pub: pub}
}

func (s *Service) List(ctx context.Context, orgID uuid.UUID, userID uuid.UUID, branchIDs []uuid.UUID, f InboxFilter) ([]NotificationDTO, int64, bool, error) {
	if s == nil || s.repo == nil {
		return nil, 0, false, errs.Internal(fmt.Errorf("notification repository is not configured"))
	}
	if orgID == uuid.Nil {
		return nil, 0, false, errs.Validation("organization is required")
	}
	if userID == uuid.Nil {
		return nil, 0, false, errs.Validation("user is required")
	}
	if f.Limit <= 0 {
		f.Limit = 20
	}
	if f.Limit > 100 {
		f.Limit = 100
	}
	return s.repo.List(ctx, orgID, userID, branchIDs, f)
}

func (s *Service) UnreadCount(ctx context.Context, orgID uuid.UUID, userID uuid.UUID) (UnreadCountDTO, error) {
	if s == nil || s.repo == nil {
		return UnreadCountDTO{}, errs.Internal(fmt.Errorf("notification repository is not configured"))
	}
	if orgID == uuid.Nil || userID == uuid.Nil {
		return UnreadCountDTO{}, errs.Validation("organization and user are required")
	}
	return s.repo.UnreadCount(ctx, orgID, userID)
}

func (s *Service) Read(ctx context.Context, orgID uuid.UUID, userID uuid.UUID, notificationID uuid.UUID) error {
	if s == nil || s.repo == nil {
		return errs.Internal(fmt.Errorf("notification repository is not configured"))
	}
	if orgID == uuid.Nil || userID == uuid.Nil || notificationID == uuid.Nil {
		return errs.Validation("organization, user and notification id are required")
	}
	if err := s.repo.MarkRead(ctx, orgID, userID, notificationID); err != nil {
		return mapRepositoryError(err, "notification")
	}
	return nil
}

func (s *Service) ReadAll(ctx context.Context, orgID uuid.UUID, userID uuid.UUID) (ReadAllResponse, error) {
	if s == nil || s.repo == nil {
		return ReadAllResponse{}, errs.Internal(fmt.Errorf("notification repository is not configured"))
	}
	if orgID == uuid.Nil || userID == uuid.Nil {
		return ReadAllResponse{}, errs.Validation("organization and user are required")
	}
	affected, updatedAt, err := s.repo.MarkAllRead(ctx, orgID, userID)
	if err != nil {
		return ReadAllResponse{}, mapRepositoryError(err, "notification")
	}
	return ReadAllResponse{Affected: affected, UpdatedAt: updatedAt}, nil
}

func (s *Service) Dismiss(ctx context.Context, orgID uuid.UUID, userID uuid.UUID, notificationID uuid.UUID) error {
	if s == nil || s.repo == nil {
		return errs.Internal(fmt.Errorf("notification repository is not configured"))
	}
	if orgID == uuid.Nil || userID == uuid.Nil || notificationID == uuid.Nil {
		return errs.Validation("organization, user and notification id are required")
	}
	if err := s.repo.Dismiss(ctx, orgID, userID, notificationID); err != nil {
		return mapRepositoryError(err, "notification")
	}
	return nil
}

func (s *Service) CreateBroadcast(ctx context.Context, orgID uuid.UUID, creatorID uuid.UUID, req BroadcastRequest) (BroadcastResponse, error) {
	if s == nil || s.repo == nil {
		return BroadcastResponse{}, errs.Internal(fmt.Errorf("notification repository is not configured"))
	}
	if orgID == uuid.Nil || creatorID == uuid.Nil {
		return BroadcastResponse{}, errs.Validation("organization and creator are required")
	}
	if !req.Scope.Valid() {
		return BroadcastResponse{}, errs.Validation("scope must be org, branch, role or user")
	}
	switch req.Scope {
	case BroadcastScopeOrg:
		if req.TargetID != nil {
			return BroadcastResponse{}, errs.Validation("target_id must be null for org scope")
		}
	case BroadcastScopeBranch, BroadcastScopeRole, BroadcastScopeUser:
		if req.TargetID == nil || *req.TargetID == uuid.Nil {
			return BroadcastResponse{}, errs.Validation("target_id is required for " + string(req.Scope) + " scope")
		}
	}
	if !req.Priority.Valid() {
		req.Priority = PriorityNormal
	}
	title := strings.TrimSpace(req.Title)
	message := strings.TrimSpace(req.Message)
	if title == "" || len([]rune(title)) > 200 {
		return BroadcastResponse{}, errs.Validation("title must contain 1 to 200 characters")
	}
	if message == "" || len([]rune(message)) > 2000 {
		return BroadcastResponse{}, errs.Validation("message must contain 1 to 2000 characters")
	}
	if containsControl(title) || containsControl(message) {
		return BroadcastResponse{}, errs.Validation("title and message must be plain text")
	}
	if req.Priority == PriorityCritical {
		return BroadcastResponse{}, errs.Validation("critical priority requires a separate category policy")
	}
	if req.ActionURL != nil {
		actionURL, err := validateActionURL(*req.ActionURL)
		if err != nil {
			return BroadcastResponse{}, err
		}
		req.ActionURL = &actionURL
	}
	if req.IdempotencyKey == "" {
		return BroadcastResponse{}, errs.Validation("Idempotency-Key is required")
	}
	req.Title = title
	req.Message = message
	broadcast, err := s.repo.CreateBroadcast(ctx, orgID, creatorID, req)
	if err != nil {
		var appErr *errs.AppError
		if errors.As(err, &appErr) {
			return BroadcastResponse{}, appErr
		}
		return BroadcastResponse{}, errs.DatabaseError(err)
	}
	return BroadcastResponse{ID: broadcast.ID, Status: broadcast.Status}, nil
}

func mapRepositoryError(err error, notFound string) error {
	var appErr *errs.AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	if errors.Is(err, db.ErrNoRows) {
		return errs.NotFound(notFound)
	}
	return errs.DatabaseError(err)
}

func containsControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

var actionPrefix = regexp.MustCompile(`^/[a-zA-Z0-9][a-zA-Z0-9_/-]*$`)

func validateActionURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errs.Validation("action_url must be empty or an internal relative route")
	}
	if !actionPrefix.MatchString(raw) || strings.HasPrefix(raw, "//") || strings.Contains(raw, "\\") ||
		strings.Contains(strings.ToLower(raw), "javascript:") ||
		strings.Contains(strings.ToLower(raw), "data:") ||
		strings.Contains(raw, "..") {
		return "", errs.Validation("action_url must be an internal relative route")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errs.Validation("action_url must be an internal relative route")
	}
	return raw, nil
}

// publishHint fires a best-effort realtime ID hint after a commit. Failure is
// never fatal: polling recovers missed frames.
func (s *Service) publishHint(ctx context.Context, orgID uuid.UUID, userID uuid.UUID, notificationID uuid.UUID) error {
	if s == nil || s.pub == nil {
		return nil
	}
	return s.pub.publishHint(ctx, notificationID.String())
}
