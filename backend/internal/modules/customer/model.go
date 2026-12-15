package customer

import (
	"backend/internal/common"

	"github.com/google/uuid"
)

// Customer represents a minimal customer identity owned by an organization.
// Financial fields and loyalty balances are intentionally absent from the
// customer storage model; those facts are owned by Ledger and the loyalty subsystem.
type Customer struct {
	common.BaseModel
	OrganizationID uuid.UUID `db:"organization_id" json:"organization_id"`
	Version        int64     `db:"version" json:"version"`

	Code     *string `db:"code"           json:"code,omitempty"` // auto-generated
	Name     string  `db:"name"           json:"name"`
	Phone    *string `db:"phone"          json:"phone,omitempty"`
	Email    *string `db:"email"          json:"email,omitempty"`
	Address  *string `db:"address"        json:"address,omitempty"`
	City     *string `db:"city"           json:"city,omitempty"`
	IsActive bool    `db:"is_active"      json:"is_active"`
}
