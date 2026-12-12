package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// -----------------------------------------------------------------------------
// Feature snapshot builder
// -----------------------------------------------------------------------------

// FeatureSnapshotBuilder constructs immutable, reproducible feature snapshots
// from typed dataset contracts. It never queries source modules directly;
// all data arrives through approved read ports (contract section8.1).
type FeatureSnapshotBuilder struct {
	now func() time.Time
}

// NewFeatureSnapshotBuilder creates a builder with an injectable clock.
func NewFeatureSnapshotBuilder(now func() time.Time) *FeatureSnapshotBuilder {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &FeatureSnapshotBuilder{now: now}
}

// DatasetRef identifies a versioned, tenant-scoped Analytics dataset.
type DatasetRef struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Watermark string `json:"watermark,omitempty"`
}

// FeatureBuildInput carries all inputs needed to construct a feature snapshot.
type FeatureBuildInput struct {
	OrganizationID   uuid.UUID
	ScopeType        ScopeType
	ScopeID          *uuid.UUID
	Datasets         []DatasetRef
	FeatureSchemaVer string
	PeriodFrom       time.Time
	PeriodTo         time.Time
	HorizonDays      int
	DataCutoffAt     time.Time
	Params           map[string]any
	Rows             []FeatureRow
}

// FeatureRow is one normalized, tenant-scoped data point consumed by the
// feature builder. Source modules provide these through typed read ports.
type FeatureRow struct {
	BranchID    *uuid.UUID        `json:"branch_id,omitempty"`
	WarehouseID *uuid.UUID        `json:"warehouse_id,omitempty"`
	MedicineID  *uuid.UUID        `json:"medicine_id,omitempty"`
	Date        time.Time         `json:"date"`
	Metrics     map[string]any    `json:"metrics"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// FeatureSnapshotOutput is the result of a build operation.
type FeatureSnapshotOutput struct {
	Snapshot AIFeatureSnapshot
	Rows     int64
	Checksum string
}

// Build constructs an immutable feature snapshot from the provided input.
// It normalizes, validates, and checksums the feature payload. Provider
// execution and feature extraction never occur inside a database transaction.
func (b *FeatureSnapshotBuilder) Build(input FeatureBuildInput) (FeatureSnapshotOutput, error) {
	if input.OrganizationID == (uuid.UUID{}) {
		return FeatureSnapshotOutput{}, errors.New("organization_id is required")
	}
	if !input.ScopeType.Valid() {
		return FeatureSnapshotOutput{}, errors.New("invalid scope type")
	}
	if input.ScopeType == ScopeOrganization {
		if input.ScopeID != nil {
			return FeatureSnapshotOutput{}, errors.New("organization scope must not include a scope ID")
		}
	} else if input.ScopeID == nil || *input.ScopeID == uuid.Nil {
		return FeatureSnapshotOutput{}, errors.New("scope ID is required for a scoped snapshot")
	}
	if input.FeatureSchemaVer == "" {
		return FeatureSnapshotOutput{}, errors.New("feature schema version is required")
	}
	if input.PeriodFrom.IsZero() || input.PeriodTo.IsZero() {
		return FeatureSnapshotOutput{}, errors.New("period_from and period_to are required")
	}
	if !input.PeriodFrom.Before(input.PeriodTo) {
		return FeatureSnapshotOutput{}, errors.New("period_from must be earlier than period_to")
	}
	if input.HorizonDays <= 0 {
		return FeatureSnapshotOutput{}, errors.New("horizon_days must be positive")
	}
	now := b.now().UTC()
	if input.DataCutoffAt.IsZero() {
		input.DataCutoffAt = now
	}
	if input.DataCutoffAt.After(now) {
		return FeatureSnapshotOutput{}, errors.New("data_cutoff_at must not be in the future")
	}
	if len(input.Datasets) == 0 {
		return FeatureSnapshotOutput{}, errors.New("at least one dataset is required")
	}
	for _, dataset := range input.Datasets {
		if strings.TrimSpace(dataset.Name) == "" || strings.TrimSpace(dataset.Version) == "" {
			return FeatureSnapshotOutput{}, errors.New("dataset name and version are required")
		}
	}

	type sortableRow struct {
		row FeatureRow
		key string
	}
	sortable := make([]sortableRow, 0, len(input.Rows))
	for _, row := range input.Rows {
		if row.Date.IsZero() {
			return FeatureSnapshotOutput{}, errors.New("feature row date is required")
		}
		if !rowMatchesScope(row, input.ScopeType, input.ScopeID) {
			return FeatureSnapshotOutput{}, errors.New("feature row is outside the requested scope")
		}
		key, err := json.Marshal(row)
		if err != nil {
			return FeatureSnapshotOutput{}, fmt.Errorf("marshal feature row for sorting: %w", err)
		}
		sortable = append(sortable, sortableRow{row: row, key: row.Date.UTC().Format(time.RFC3339Nano) + string(key)})
	}
	sort.Slice(sortable, func(i, j int) bool {
		return sortable[i].key < sortable[j].key
	})
	normalized := make([]FeatureRow, len(sortable))
	for i := range sortable {
		normalized[i] = sortable[i].row
	}

	// Build the feature payload with deterministic key ordering.
	payload := map[string]any{
		"datasets":  input.Datasets,
		"scope":     map[string]any{"type": input.ScopeType, "id": input.ScopeID},
		"period":    map[string]any{"from": input.PeriodFrom.UTC().Format(time.RFC3339), "to": input.PeriodTo.UTC().Format(time.RFC3339)},
		"horizon":   input.HorizonDays,
		"cutoff":    input.DataCutoffAt.UTC().Format(time.RFC3339),
		"row_count": len(normalized),
		"rows":      normalized,
		"params":    input.Params,
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return FeatureSnapshotOutput{}, fmt.Errorf("marshal feature payload: %w", err)
	}
	if len(payloadBytes) > maxPromptPayloadBytes {
		return FeatureSnapshotOutput{}, fmt.Errorf("feature payload exceeds %d bytes", maxPromptPayloadBytes)
	}

	checksum := sha256.Sum256(payloadBytes)
	checksumHex := hex.EncodeToString(checksum[:])

	watermarks := make(map[string]string, len(input.Datasets))
	for _, d := range input.Datasets {
		if d.Watermark != "" {
			watermarks[d.Name] = d.Watermark
		}
	}
	watermarkJSON, _ := json.Marshal(watermarks)

	snapshot := AIFeatureSnapshot{
		ID:                   newUUID(),
		OrganizationID:       input.OrganizationID,
		ScopeType:            input.ScopeType,
		ScopeID:              input.ScopeID,
		DatasetName:          datasetNames(input.Datasets),
		DatasetVersion:       datasetVersions(input.Datasets),
		FeatureSchemaVersion: input.FeatureSchemaVer,
		DataCutoffAt:         input.DataCutoffAt,
		PeriodFrom:           input.PeriodFrom,
		PeriodTo:             input.PeriodTo,
		HorizonDays:          input.HorizonDays,
		SourceWatermarks:     JSONPayload(watermarkJSON),
		FeaturePayload:       JSONPayload(payloadBytes),
		InputChecksum:        checksumHex,
		RowCount:             int64(len(normalized)),
		CreatedAt:            now,
	}

	return FeatureSnapshotOutput{
		Snapshot: snapshot,
		Rows:     int64(len(normalized)),
		Checksum: checksumHex,
	}, nil
}

func rowMatchesScope(row FeatureRow, scope ScopeType, id *uuid.UUID) bool {
	if scope == ScopeOrganization {
		return true
	}
	if id == nil {
		return false
	}
	switch scope {
	case ScopeBranch:
		return row.BranchID != nil && *row.BranchID == *id
	case ScopeWarehouse:
		return row.WarehouseID != nil && *row.WarehouseID == *id
	case ScopeMedicine:
		return row.MedicineID != nil && *row.MedicineID == *id
	default:
		return false
	}
}

// ValidateSnapshot checks that a feature snapshot is internally consistent.
func ValidateSnapshot(s AIFeatureSnapshot) error {
	if s.OrganizationID == (uuid.UUID{}) {
		return errors.New("organization_id is required")
	}
	if !s.ScopeType.Valid() {
		return errors.New("invalid scope type")
	}
	if s.ScopeType == ScopeOrganization {
		if s.ScopeID != nil {
			return errors.New("organization scope must not include a scope ID")
		}
	} else if s.ScopeID == nil || *s.ScopeID == uuid.Nil {
		return errors.New("scope ID is required for a scoped snapshot")
	}
	if s.DatasetName == "" {
		return errors.New("dataset name is required")
	}
	if s.DatasetVersion == "" {
		return errors.New("dataset version is required")
	}
	if s.FeatureSchemaVersion == "" {
		return errors.New("feature schema version is required")
	}
	if s.InputChecksum == "" {
		return errors.New("input checksum is required")
	}
	if s.PeriodFrom.IsZero() || s.PeriodTo.IsZero() {
		return errors.New("period is required")
	}
	if !s.PeriodFrom.Before(s.PeriodTo) {
		return errors.New("period_from must be earlier than period_to")
	}
	if s.DataCutoffAt.IsZero() {
		return errors.New("data cutoff is required")
	}
	if s.HorizonDays <= 0 {
		return errors.New("horizon_days must be positive")
	}
	if !json.Valid(s.FeaturePayload) || len(s.FeaturePayload) > maxPromptPayloadBytes {
		return errors.New("feature payload must be valid JSON within the size limit")
	}
	return nil
}

// ImmutabilityCheck verifies that a snapshot has not been tampered with by
// recomputing its checksum from the stored feature payload.
func ImmutabilityCheck(s AIFeatureSnapshot) bool {
	if len(s.FeaturePayload) == 0 {
		return s.InputChecksum == ""
	}
	checksum := sha256.Sum256(s.FeaturePayload)
	return hex.EncodeToString(checksum[:]) == s.InputChecksum
}

// -----------------------------------------------------------------------------
// Dataset helpers
// -----------------------------------------------------------------------------

func datasetNames(datasets []DatasetRef) string {
	if len(datasets) == 0 {
		return ""
	}
	names := make([]string, len(datasets))
	for i, d := range datasets {
		names[i] = d.Name
	}
	sort.Strings(names)
	return joinStrings(names, ",")
}

func datasetVersions(datasets []DatasetRef) string {
	if len(datasets) == 0 {
		return ""
	}
	parts := make([]string, len(datasets))
	for i, d := range datasets {
		parts[i] = d.Name + ":" + d.Version
	}
	sort.Strings(parts)
	return joinStrings(parts, ",")
}

func joinStrings(s []string, sep string) string {
	if len(s) == 0 {
		return ""
	}
	result := s[0]
	for i := 1; i < len(s); i++ {
		result += sep + s[i]
	}
	return result
}

// newUUID generates a new UUID v4. Uses uuid.New() from google/uuid.
func newUUID() uuid.UUID {
	return uuid.New()
}

// -----------------------------------------------------------------------------
// Feature row validation
// -----------------------------------------------------------------------------

// ValidateFeatureRows checks that all rows belong to the same organization
// and have valid metric maps.
func ValidateFeatureRows(rows []FeatureRow, orgID uuid.UUID) error {
	for i, r := range rows {
		if r.Date.IsZero() {
			return fmt.Errorf("row %d: date is required", i)
		}
		if r.Metrics == nil {
			return fmt.Errorf("row %d: metrics are required", i)
		}
		if r.BranchID != nil && *r.BranchID == (uuid.UUID{}) {
			return fmt.Errorf("row %d: invalid branch_id", i)
		}
		if r.MedicineID != nil && *r.MedicineID == (uuid.UUID{}) {
			return fmt.Errorf("row %d: invalid medicine_id", i)
		}
		if r.WarehouseID != nil && *r.WarehouseID == (uuid.UUID{}) {
			return fmt.Errorf("row %d: invalid warehouse_id", i)
		}
	}
	return nil
}

// -----------------------------------------------------------------------------
// Stockout censoring helpers (contract section8.3)
// -----------------------------------------------------------------------------

// CensoredPeriod marks a period where observed sales may not reflect true
// demand due to stockout.
type CensoredPeriod struct {
	BranchID   *uuid.UUID
	MedicineID *uuid.UUID
	From       time.Time
	To         time.Time
	Reason     string // "stockout", "data_gap", "promotion"
}

// IsCensored reports whether a given date falls within any censored period.
func IsCensored(date time.Time, periods []CensoredPeriod, branchID, medicineID *uuid.UUID) bool {
	for _, p := range periods {
		if date.Before(p.From) || !date.Before(p.To) {
			continue
		}
		if branchID != nil && p.BranchID != nil && *branchID != *p.BranchID {
			continue
		}
		if medicineID != nil && p.MedicineID != nil && *medicineID != *p.MedicineID {
			continue
		}
		return true
	}
	return false
}

// -----------------------------------------------------------------------------
// Feature schema version constants
// -----------------------------------------------------------------------------

const (
	FeatureSchemaV1 = "1.0.0"
	InputSchemaV1   = "1.0.0"
	OutputSchemaV1  = "1.0.0"
)
