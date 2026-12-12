package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

type demandForecastPoint struct {
	ForecastDate     string  `json:"forecast_date"`
	PredictedUnits   string  `json:"predicted_units"`
	LowerBound       string  `json:"lower_bound"`
	UpperBound       string  `json:"upper_bound"`
	ConfidenceLevel  *string `json:"confidence_level,omitempty"`
	ConfidenceMethod string  `json:"confidence_method"`
	UnitCode         string  `json:"unit_code"`
}

var (
	forecastDecimalPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]{1,6})?$`)
	unitCodePattern        = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
)

func validateDemandForecast(content []byte, run *AIRun) ([]AIForecast, error) {
	if run == nil {
		return nil, errors.New("run is required")
	}
	normalized, err := NewPromptOutputValidator(64 * 1024).Validate(content)
	if err != nil {
		return nil, fmt.Errorf("invalid forecast JSON: %w", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(normalized))
	decoder.DisallowUnknownFields()
	var points []demandForecastPoint
	if err := decoder.Decode(&points); err != nil {
		return nil, fmt.Errorf("invalid demand forecast schema: %w", err)
	}
	if run.HorizonDays <= 0 || len(points) != run.HorizonDays {
		return nil, errors.New("forecast point count does not match the requested horizon")
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return nil, err
	}

	branchID, warehouseID, medicineID, err := forecastDimensions(run)
	if err != nil {
		return nil, err
	}
	firstDate := time.Date(run.PeriodTo.UTC().Year(), run.PeriodTo.UTC().Month(),
		run.PeriodTo.UTC().Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	endDate := firstDate.AddDate(0, 0, run.HorizonDays)
	seenDates := make(map[string]struct{}, len(points))
	forecasts := make([]AIForecast, 0, len(points))
	for _, point := range points {
		date, err := time.Parse("2006-01-02", point.ForecastDate)
		if err != nil || date.Before(firstDate) || !date.Before(endDate) {
			return nil, fmt.Errorf("forecast date %q is outside the requested horizon", point.ForecastDate)
		}
		if _, exists := seenDates[point.ForecastDate]; exists {
			return nil, fmt.Errorf("forecast date %q is duplicated", point.ForecastDate)
		}
		seenDates[point.ForecastDate] = struct{}{}

		predicted, err := parseForecastDecimal(point.PredictedUnits, 6)
		if err != nil {
			return nil, fmt.Errorf("predicted_units: %w", err)
		}
		lower, err := parseForecastDecimal(point.LowerBound, 6)
		if err != nil {
			return nil, fmt.Errorf("lower_bound: %w", err)
		}
		upper, err := parseForecastDecimal(point.UpperBound, 6)
		if err != nil {
			return nil, fmt.Errorf("upper_bound: %w", err)
		}
		if lower.Cmp(predicted) > 0 || predicted.Cmp(upper) > 0 {
			return nil, errors.New("forecast bounds must satisfy lower_bound <= predicted_units <= upper_bound")
		}
		if strings.TrimSpace(point.ConfidenceMethod) == "" || len(point.ConfidenceMethod) > 100 {
			return nil, errors.New("confidence_method is required and must be at most 100 characters")
		}
		if !unitCodePattern.MatchString(point.UnitCode) {
			return nil, errors.New("unit_code must be a bounded identifier")
		}

		var confidence *Decimal
		if point.ConfidenceLevel != nil {
			value, err := parseForecastDecimal(*point.ConfidenceLevel, 4)
			if err != nil || value.Cmp(big.NewRat(1, 1)) > 0 {
				return nil, errors.New("confidence_level must be between 0 and 1")
			}
			parsed := Decimal(*point.ConfidenceLevel)
			confidence = &parsed
		}
		predictedValue := Decimal(point.PredictedUnits)
		lowerValue := Decimal(point.LowerBound)
		upperValue := Decimal(point.UpperBound)
		method := point.ConfidenceMethod
		forecasts = append(forecasts, AIForecast{
			ID: uuid.New(), OrganizationID: run.OrganizationID, RunID: run.ID,
			BranchID: branchID, WarehouseID: warehouseID, MedicineID: medicineID,
			ForecastDate: date.UTC(), PredictedUnits: predictedValue,
			LowerBound: &lowerValue, UpperBound: &upperValue,
			ConfidenceLevel: confidence, ConfidenceMethod: &method,
			UnitCode: point.UnitCode, CreatedAt: time.Now().UTC(),
		})
	}
	return forecasts, nil
}

func forecastDimensions(run *AIRun) (*uuid.UUID, *uuid.UUID, *uuid.UUID, error) {
	if run.RequestedScopeType == ScopeOrganization {
		if run.RequestedScopeID != nil {
			return nil, nil, nil, errors.New("organization forecast must not specify a scope ID")
		}
		return nil, nil, nil, nil
	}
	if run.RequestedScopeID == nil || *run.RequestedScopeID == uuid.Nil {
		return nil, nil, nil, errors.New("scope ID is required for a scoped forecast")
	}
	switch run.RequestedScopeType {
	case ScopeBranch:
		return run.RequestedScopeID, nil, nil, nil
	case ScopeWarehouse:
		return nil, run.RequestedScopeID, nil, nil
	case ScopeMedicine:
		return nil, nil, run.RequestedScopeID, nil
	default:
		return nil, nil, nil, errors.New("unsupported forecast scope")
	}
}

func parseForecastDecimal(value string, maxScale int) (*big.Rat, error) {
	if !forecastDecimalPattern.MatchString(value) {
		return nil, errors.New("must be a non-negative decimal with at most six fractional digits")
	}
	integerDigits := len(value)
	if dot := strings.IndexByte(value, '.'); dot >= 0 {
		integerDigits = dot
	}
	if integerDigits > 14 {
		return nil, errors.New("must fit the database precision limit")
	}
	if dot := strings.IndexByte(value, '.'); dot >= 0 && len(value)-dot-1 > maxScale {
		return nil, fmt.Errorf("must have at most %d fractional digits", maxScale)
	}
	result, ok := new(big.Rat).SetString(value)
	if !ok {
		return nil, errors.New("must be a valid decimal")
	}
	return result, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var trailing any
	err := decoder.Decode(&trailing)
	if err == nil {
		return errors.New("provider output must contain a single JSON value")
	}
	if err != io.EOF {
		return fmt.Errorf("invalid trailing provider output: %w", err)
	}
	return nil
}
