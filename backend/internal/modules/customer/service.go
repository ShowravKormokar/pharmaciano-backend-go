package customer

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	appctx "backend/internal/common/context"
	errs "backend/internal/errors"
	"backend/internal/platform/db"
	"backend/pkg/pagination"
)

// Service holds the customer module's business logic: tenant binding,
// branch-visibility enforcement, and mapping of raw driver errors to domain errors.
type Service struct {
	repo *Repository
	db   *db.DB
}

// NewService assembles the service.
func NewService(repo *Repository, database *db.DB) *Service {
	return &Service{repo: repo, db: database}
}

func mapReadErr(err error) error {
	if errors.Is(err, ErrNotFound) || errors.Is(err, pgx.ErrNoRows) {
		return errs.NotFound("customer")
	}
	return errs.DatabaseError(err)
}

func mapWriteErr(err error) error {
	if errors.Is(err, ErrDuplicateCode) {
		return errs.Conflict("customer code already exists")
	}
	if errors.Is(err, ErrConflict) {
		return errs.Conflict("customer was modified by another request")
	}
	if err != nil && strings.Contains(err.Error(), "23505") {
		if strings.Contains(err.Error(), "code") {
			return errs.Conflict("customer code already exists")
		}
		return errs.AlreadyExists("customer")
	}
	return errs.DatabaseError(err)
}

func normalizePhone(v *string) *string {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(*v)
	s = strings.Join(strings.Fields(s), "")
	if s == "" {
		return nil
	}
	return &s
}

func normalizeEmail(v *string) *string {
	if v == nil {
		return nil
	}
	s := strings.ToLower(strings.TrimSpace(*v))
	if s == "" {
		return nil
	}
	return &s
}

func trimOptional(v *string, max int) *string {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return nil
	}
	if len(s) > max {
		s = s[:max]
	}
	return &s
}

// Create creates a customer with initial branch visibility.
func (s *Service) Create(ctx context.Context, req *CreateCustomerRequest) (*Customer, error) {
	orgID := appctx.OrgID(ctx)
	actorID := appctx.UserID(ctx)
	if orgID == uuid.Nil || actorID == uuid.Nil {
		return nil, errs.Forbidden("authenticated organization and actor context required")
	}

	assigned, orgWide := appctx.BranchScope(ctx)
	for _, id := range req.BranchIDs {
		if uuid.Nil == id {
			return nil, errs.Validation("invalid branch visibility")
		}
		if !orgWide {
			allowed := false
			for _, assignedID := range assigned {
				if id == assignedID {
					allowed = true
					break
				}
			}
			if !allowed {
				return nil, errs.Forbidden("branch is outside the caller's authorized scope")
			}
		}
	}

	c := &Customer{
		OrganizationID: orgID,
		Name:           strings.TrimSpace(req.Name),
		Phone:          normalizePhone(req.Phone),
		Email:          normalizeEmail(req.Email),
		Address:        trimOptional(req.Address, 255),
		City:           trimOptional(req.City, 100),
		IsActive:       true,
	}

	var out *Customer
	err := s.db.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.ValidateBranchIDs(ctx, orgID, req.BranchIDs); err != nil {
			if errors.Is(err, ErrForbidden) {
				return errs.Forbidden("one or more branches are outside the organization")
			}
			return errs.DatabaseError(err)
		}
		code, err := s.repo.NextCode(ctx, orgID)
		if err != nil {
			return mapWriteErr(err)
		}
		c.Code = &code
		created, err := s.repo.Insert(ctx, c)
		if err != nil {
			return mapWriteErr(err)
		}
		if err := s.repo.AddBranchVisibility(ctx, orgID, created.ID, req.BranchIDs, &actorID); err != nil {
			return errs.DatabaseError(err)
		}
		out = created
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Get returns a customer if visible to caller's branch set.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*Customer, error) {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	if orgID == uuid.Nil {
		return nil, errs.Forbidden("organization context required")
	}

	c, err := s.repo.FindByID(ctx, orgID, id)
	if err != nil {
		return nil, mapReadErr(err)
	}

	_, orgWide := appctx.BranchScope(ctx)
	if !orgWide {
		visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
		if err != nil {
			return nil, errs.DatabaseError(err)
		}
		if !visible {
			return nil, errs.NotFound("customer")
		}
	}

	return c, nil
}

// List returns customers visible to caller's branch set.
func (s *Service) List(ctx context.Context, q *ListCustomersQuery) ([]*Customer, pagination.Meta, error) {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	if q.MinDue != nil {
		return nil, pagination.Meta{}, errs.Forbidden("min_due is ledger-owned and requires a ledger:something scoped query")
	}
	_, orgWide := appctx.BranchScope(ctx)
	if !orgWide && q.BranchID != nil {
		allowed := false
		for _, id := range branchIDs {
			if id == *q.BranchID {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, pagination.Meta{}, errs.Forbidden("branch is outside the caller's authorized scope")
		}
		branchIDs = []uuid.UUID{*q.BranchID}
	} else if orgWide && q.BranchID != nil {
		if err := s.repo.ValidateBranchIDs(ctx, orgID, []uuid.UUID{*q.BranchID}); err != nil {
			return nil, pagination.Meta{}, errs.Forbidden("branch is outside the organization")
		}
		branchIDs = []uuid.UUID{*q.BranchID}
	}

	q.Offset.Normalize()
	customers, total, err := s.repo.List(ctx, orgID, branchIDs, q.Q, q.IsActive, q.Offset)
	if err != nil {
		return nil, pagination.Meta{}, errs.DatabaseError(err)
	}
	return customers, pagination.BuildOffsetMeta(q.Offset, total), nil
}

// Update updates allow-listed fields if visible.
func (s *Service) Update(ctx context.Context, id uuid.UUID, req *UpdateCustomerRequest) (*Customer, error) {
	if req.IsEmpty() {
		return s.Get(ctx, id)
	}

	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	_, orgWide := appctx.BranchScope(ctx)

	var out *Customer
	err := s.db.WithTx(ctx, func(ctx context.Context) error {
		c, err := s.repo.FindByIDForUpdate(ctx, orgID, id)
		if err != nil {
			return mapReadErr(err)
		}
		if !orgWide {
			visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
			if err != nil {
				return errs.DatabaseError(err)
			}
			if !visible {
				return errs.NotFound("customer")
			}
		}
		c.Version = req.ExpectedVersion

		if req.Name != nil {
			c.Name = strings.TrimSpace(*req.Name)
		}
		if req.Phone != nil {
			c.Phone = normalizePhone(req.Phone)
		}
		if req.Email != nil {
			c.Email = normalizeEmail(req.Email)
		}
		if req.Address != nil {
			c.Address = trimOptional(req.Address, 255)
		}
		if req.City != nil {
			c.City = trimOptional(req.City, 100)
		}

		saved, err := s.repo.Update(ctx, orgID, c)
		if err != nil {
			return mapWriteErr(err)
		}
		out = saved
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Archive soft-deletes a customer.
func (s *Service) Archive(ctx context.Context, id uuid.UUID, req *ArchiveRequest) error {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	_, orgWide := appctx.BranchScope(ctx)

	return s.db.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.repo.FindByIDForUpdate(ctx, orgID, id); err != nil {
			return mapReadErr(err)
		}
		if !orgWide {
			visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
			if err != nil {
				return errs.DatabaseError(err)
			}
			if !visible {
				return errs.NotFound("customer")
			}
		}

		ok, err := s.repo.SoftDelete(ctx, orgID, id)
		if err != nil {
			return mapWriteErr(err)
		}
		if !ok {
			return errs.NotFound("customer")
		}
		return nil
	})
}

// AddConsent appends consent evidence.
func (s *Service) AddConsent(ctx context.Context, id uuid.UUID, req *ConsentRequest) (*ConsentItem, error) {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	actorID := appctx.UserID(ctx)
	_, orgWide := appctx.BranchScope(ctx)

	var out *ConsentItem
	err := s.db.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.repo.FindByIDForUpdate(ctx, orgID, id); err != nil {
			return mapReadErr(err)
		}
		if !orgWide {
			visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
			if err != nil {
				return errs.DatabaseError(err)
			}
			if !visible {
				return errs.NotFound("customer")
			}
		}

		item, err := s.repo.InsertConsent(ctx, orgID, id, req.Purpose, req.Channel, req.Decision, &actorID, req.Evidence, req.ExpiresAt)
		if err != nil {
			return errs.DatabaseError(err)
		}
		out = item
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListConsents returns consent history.
func (s *Service) ListConsents(ctx context.Context, id uuid.UUID) ([]*ConsentItem, error) {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	_, orgWide := appctx.BranchScope(ctx)

	if _, err := s.repo.FindByID(ctx, orgID, id); err != nil {
		return nil, mapReadErr(err)
	}
	if !orgWide {
		visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
		if err != nil {
			return nil, errs.DatabaseError(err)
		}
		if !visible {
			return nil, errs.NotFound("customer")
		}
	}

	items, err := s.repo.ListConsents(ctx, orgID, id, 50)
	if err != nil {
		return nil, errs.DatabaseError(err)
	}
	return items, nil
}

// GetBranchVisibility returns branch visibility.
func (s *Service) GetBranchVisibility(ctx context.Context, id uuid.UUID) ([]BranchVisibilityItem, error) {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	_, orgWide := appctx.BranchScope(ctx)

	if _, err := s.repo.FindByID(ctx, orgID, id); err != nil {
		return nil, mapReadErr(err)
	}
	if !orgWide {
		visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
		if err != nil {
			return nil, errs.DatabaseError(err)
		}
		if !visible {
			return nil, errs.NotFound("customer")
		}
	}

	bids, err := s.repo.GetBranchVisibility(ctx, orgID, id)
	if err != nil {
		return nil, errs.DatabaseError(err)
	}

	items := make([]BranchVisibilityItem, 0, len(bids))
	for _, bid := range bids {
		items = append(items, BranchVisibilityItem{BranchID: bid})
	}
	return items, nil
}

// GrantBranchVisibility grants visibility to branches.
func (s *Service) GrantBranchVisibility(ctx context.Context, id uuid.UUID, req *GrantBranchVisibilityRequest) error {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	actorID := appctx.UserID(ctx)
	assigned, orgWide := appctx.BranchScope(ctx)
	if !orgWide {
		for _, id := range req.BranchIDs {
			allowed := false
			for _, assignedID := range assigned {
				if id == assignedID {
					allowed = true
					break
				}
			}
			if !allowed {
				return errs.Forbidden("branch is outside the caller's authorized scope")
			}
		}
	}

	return s.db.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.repo.FindByIDForUpdate(ctx, orgID, id); err != nil {
			return mapReadErr(err)
		}
		// Caller must have visibility to the customer to grant visibility
		if !orgWide {
			visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
			if err != nil {
				return errs.DatabaseError(err)
			}
			if !visible {
				return errs.NotFound("customer")
			}
		}
		if err := s.repo.ValidateBranchIDs(ctx, orgID, req.BranchIDs); err != nil {
			if errors.Is(err, ErrForbidden) {
				return errs.Forbidden("one or more branches are outside the organization")
			}
			return errs.DatabaseError(err)
		}

		if err := s.repo.AddBranchVisibility(ctx, orgID, id, req.BranchIDs, &actorID); err != nil {
			return errs.DatabaseError(err)
		}
		return nil
	})
}

// RevokeBranchVisibility revokes visibility.
func (s *Service) RevokeBranchVisibility(ctx context.Context, id uuid.UUID, req *RevokeBranchVisibilityRequest) error {
	orgID := appctx.OrgID(ctx)
	branchIDs := appctx.BranchIDs(ctx)
	assigned, orgWide := appctx.BranchScope(ctx)
	if !orgWide {
		for _, id := range req.BranchIDs {
			allowed := false
			for _, assignedID := range assigned {
				if id == assignedID {
					allowed = true
					break
				}
			}
			if !allowed {
				return errs.Forbidden("branch is outside the caller's authorized scope")
			}
		}
	}

	return s.db.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.repo.FindByIDForUpdate(ctx, orgID, id); err != nil {
			return mapReadErr(err)
		}
		if !orgWide {
			visible, err := s.repo.HasBranchVisibility(ctx, orgID, id, branchIDs)
			if err != nil {
				return errs.DatabaseError(err)
			}
			if !visible {
				return errs.NotFound("customer")
			}
		}
		if err := s.repo.ValidateBranchIDs(ctx, orgID, req.BranchIDs); err != nil {
			if errors.Is(err, ErrForbidden) {
				return errs.Forbidden("one or more branches are outside the organization")
			}
			return errs.DatabaseError(err)
		}

		if err := s.repo.RemoveBranchVisibility(ctx, orgID, id, req.BranchIDs); err != nil {
			return errs.DatabaseError(err)
		}
		return nil
	})
}
