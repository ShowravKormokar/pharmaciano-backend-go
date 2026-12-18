package supplier

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/google/uuid"

	appctx "backend/internal/common/context"
	errs "backend/internal/errors"
	"backend/internal/platform/db"
	"backend/pkg/pagination"
)

// Service holds the supplier business logic: tenant binding, code uniqueness
// translation, credit-term null semantics and branch/delegation guards.
// It is the only layer that maps raw driver errors to domain *errs.AppError values.
type Service struct {
	repo   *Repository
	db     *db.DB
	mapper *Mapper
}

// NewService assembles the service from its repository and the shared database
// handle.
func NewService(repo *Repository, database *db.DB) *Service {
	return &Service{repo: repo, db: database, mapper: NewMapper()}
}

// Create inserts a supplier under the caller's organization.
//
// organization_id is taken from the trusted authenticated context, never the
// body (contract §6). Opening/current balances are not accepted from the
// payload and are not set here — they are Ledger-owned.
func (s *Service) Create(ctx context.Context, req *CreateSupplierRequest) (*SupplierResponse, error) {
	orgID := appctx.OrgID(ctx)

	if orgID == uuid.Nil {
		return nil, errs.Forbidden("organization scope is required")
	}
	if err := validateCreditTerms(req.CreditLimit, req.CreditPeriodDays); err != nil {
		return nil, errs.Validation(err.Error())
	}

	sup := s.mapper.ToModel(req)
	sup.OrganizationID = orgID

	var out *Supplier
	err := s.db.WithTx(ctx, func(ctx context.Context) error {
		created, err := s.repo.Insert(ctx, sup)
		if err != nil {
			return mapWriteErr(err)
		}
		out = created
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.mapper.ToResponse(out), nil
}

// Get returns one supplier in the caller's organization, or NotFound.
// Cross-tenant reads are indistinguishable from missing.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*SupplierResponse, error) {
	orgID := appctx.OrgID(ctx)
	if orgID == uuid.Nil {
		return nil, errs.Forbidden("organization scope is required")
	}
	sup, err := s.repo.FindByID(ctx, orgID, id)
	if err != nil {
		return nil, mapReadErr(err)
	}
	return s.mapper.ToResponse(sup), nil
}

// List returns a filtered, paginated page of the caller's suppliers plus meta.
// Org-scoped only (contract §4.5).
func (s *Service) List(ctx context.Context, q *ListSuppliersQuery) ([]ListItem, pagination.Meta, error) {
	orgID := appctx.OrgID(ctx)
	if orgID == uuid.Nil {
		return nil, pagination.Meta{}, errs.Forbidden("organization scope is required")
	}
	q.Offset.Normalize()
	filter := ListFilter{City: q.City, IsActive: q.IsActive, Q: q.NormalizedQ()}

	items, total, err := s.repo.List(ctx, orgID, filter, q.Offset)
	if err != nil {
		return nil, pagination.Meta{}, errs.DatabaseError(err)
	}
	return items, pagination.BuildOffsetMeta(q.Offset, total), nil
}

// Update applies a partial change. An empty request degrades to a read.
// Code is immutable; balances and organization_id cannot be patched.
// Runs under a row lock to avoid lost updates.
func (s *Service) Update(ctx context.Context, id uuid.UUID, req *UpdateSupplierRequest) (*SupplierResponse, error) {
	orgID := appctx.OrgID(ctx)
	if orgID == uuid.Nil {
		return nil, errs.Forbidden("organization scope is required")
	}
	if err := validateNullableStrings(req); err != nil {
		return nil, errs.Validation(err.Error())
	}
	if err := validateCreditTerms(req.CreditLimit, req.CreditPeriodDays); err != nil {
		return nil, errs.Validation(err.Error())
	}
	if req.IsEmpty() {
		return s.Get(ctx, id)
	}

	var out *Supplier
	err := s.db.WithTx(ctx, func(ctx context.Context) error {
		current, err := s.repo.FindByIDForUpdate(ctx, orgID, id)
		if err != nil {
			return mapReadErr(err)
		}
		s.mapper.ApplyPatch(current, req)
		saved, err := s.repo.Update(ctx, current)
		if err != nil {
			return mapWriteErr(err)
		}
		out = saved
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.mapper.ToResponse(out), nil
}

// Delete archives/inactivates a supplier (soft-delete). Never physical delete.
// Purchases and inventory rows reference suppliers; preserving identity is
// required (contract §13).
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	orgID := appctx.OrgID(ctx)
	if orgID == uuid.Nil {
		return errs.Forbidden("organization scope is required")
	}
	err := s.db.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.repo.FindByIDForUpdate(ctx, orgID, id); err != nil {
			return mapReadErr(err)
		}
		ok, err := s.repo.SoftDelete(ctx, orgID, id)
		if err != nil {
			return mapWriteErr(err)
		}
		if !ok {
			return errs.NotFound("supplier")
		}
		return nil
	})
	return err
}

// mapReadErr maps a repository read error: missing row → NotFound, else DB error.
func mapReadErr(err error) error {
	if errors.Is(err, db.ErrNoRows) {
		return errs.NotFound("supplier")
	}
	return errs.DatabaseError(err)
}

// mapWriteErr maps a repository write error: a unique violation (duplicate code)
// → AlreadyExists; a missing row on UPDATE ... RETURNING → NotFound; anything
// else → DatabaseError.
func validateCreditTerms(creditLimit *float64, creditPeriodDays *int) error {
	if creditLimit != nil {
		if math.IsNaN(*creditLimit) || math.IsInf(*creditLimit, 0) || *creditLimit < 0 {
			return errors.New("credit_limit must be finite and non-negative")
		}
		rounded := math.Round(*creditLimit*10000) / 10000
		if rounded > 99999999999.9999 {
			return errors.New("credit_limit exceeds NUMERIC(15,4)")
		}
	}
	if creditPeriodDays != nil && *creditPeriodDays < 0 {
		return errors.New("credit_period_days must be non-negative")
	}
	return nil
}

func validateNullableStrings(req *UpdateSupplierRequest) error {
	fields := []struct {
		name  string
		value OptionalNullableString
		limit int
	}{
		{"contact_person", req.ContactPerson, 120},
		{"phone", req.Phone, 30},
		{"email", req.Email, 255},
		{"address", req.Address, 500},
		{"city", req.City, 100},
		{"country", req.Country, 100},
		{"drug_license_no", req.DrugLicenseNo, 80},
		{"tin", req.TIN, 80},
	}
	for _, field := range fields {
		if !field.value.Set || field.value.Value == nil {
			continue
		}
		if strings.TrimSpace(*field.value.Value) == "" {
			return errors.New(field.name + " must not be blank when provided")
		}
		if len(*field.value.Value) > field.limit {
			return errors.New(field.name + " exceeds maximum length")
		}
	}
	return nil
}

func mapWriteErr(err error) error {
	switch {
	case errors.Is(err, db.ErrNoRows):
		return errs.NotFound("supplier")
	case db.IsUniqueVilation(err):
		return errs.AlreadyExists("supplier code")
	default:
		return errs.DatabaseError(err)
	}
}
