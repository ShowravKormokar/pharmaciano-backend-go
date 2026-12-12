package ai

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"backend/internal/common/constants"
	appctx "backend/internal/common/context"
	"backend/internal/common/httpx"
	errs "backend/internal/errors"
	"backend/internal/middleware"
	"backend/internal/platform/db"
	"backend/internal/platform/outbox"
)

type Handler struct {
	svc *Service
	log *zap.Logger
}

func New(database *db.DB, v interface{}, log *zap.Logger) *Handler {
	return NewWithOutbox(database, nil, v, log)
}

func NewWithOutbox(database *db.DB, eventStore *outbox.Store, v interface{}, log *zap.Logger) *Handler {
	repo := NewRepository(database)
	svc := NewServiceWithOutbox(repo, eventStore, log)
	return NewHandler(svc, log)
}

func NewHandler(svc *Service, log *zap.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, mw *middleware.Middleware) {
	g := rg.Group("/ai")
	read := func(handler gin.HandlerFunc) []gin.HandlerFunc {
		return append([]gin.HandlerFunc{mw.RateLimit("auth_read")},
			append(mw.Protected(constants.ModuleAI, constants.ActionView), handler)...)
	}
	review := func(handler gin.HandlerFunc) []gin.HandlerFunc {
		return append([]gin.HandlerFunc{mw.RateLimit("auth_write")},
			append(mw.Protected(constants.ModuleAI, constants.ActionUpdate),
				append([]gin.HandlerFunc{mw.Audit()}, handler)...)...)
	}
	g.GET("/runs", read(h.ListRuns)...)
	g.GET("/runs/:id", read(h.GetRun)...)
	g.GET("/runs/:id/forecasts", read(h.ListForecasts)...)
	g.GET("/recommendations/:id", read(h.GetRecommendation)...)
	g.POST("/recommendations/:id/review", review(h.ReviewRecommendation)...)
}

func (h *Handler) GetRun(c *gin.Context) {
	principal, ok := aiPrincipal(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, h.log, errs.Validation("id must be a valid UUID"))
		return
	}
	run, err := h.svc.GetRun(c.Request.Context(), principal.OrgID, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(c, h.log, errs.NotFound("AI run"))
			return
		}
		httpx.Error(c, h.log, errs.Internal(err))
		return
	}
	c.JSON(http.StatusOK, runStatusResponse(run))
}

func (h *Handler) ListRuns(c *gin.Context) {
	principal, ok := aiPrincipal(c)
	if !ok {
		return
	}
	runs, err := h.svc.ListRuns(c.Request.Context(), principal.OrgID, nil, nil, 20)
	if err != nil {
		httpx.Error(c, h.log, errs.Internal(err))
		return
	}
	response := make([]RunStatusResponse, 0, len(runs))
	for i := range runs {
		response = append(response, runStatusResponse(&runs[i]))
	}
	c.JSON(http.StatusOK, response)
}

func runStatusResponse(run *AIRun) RunStatusResponse {
	progress := 0
	switch run.Status {
	case RunStatusPreparingFeatures:
		progress = 20
	case RunStatusRunning, RunStatusCancelRequested:
		progress = 50
	case RunStatusValidating:
		progress = 80
	case RunStatusSucceeded, RunStatusSucceededFallback, RunStatusFailed,
		RunStatusCancelled, RunStatusExpired:
		progress = 100
	}
	return RunStatusResponse{
		RunID: run.ID, Status: run.Status, ForecastType: run.ForecastType,
		CreatedAt: run.CreatedAt, Progress: progress, AttemptCount: run.AttemptCount,
		StartedAt: run.StartedAt, FinishedAt: run.FinishedAt,
		ErrorCode: run.ErrorCode, ErrorMessage: run.ErrorMessageSafe,
		EstimatedCostMicros: run.EstimatedCostMicros,
		ActualCostMicros:    run.ActualCostMicros,
		InputTokens:         run.InputTokens, OutputTokens: run.OutputTokens,
	}
}

func (h *Handler) ListForecasts(c *gin.Context) {
	principal, ok := aiPrincipal(c)
	if !ok {
		return
	}
	runID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, h.log, errs.Validation("id must be a valid UUID"))
		return
	}
	run, err := h.svc.GetRun(c.Request.Context(), principal.OrgID, runID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(c, h.log, errs.NotFound("AI run"))
			return
		}
		httpx.Error(c, h.log, errs.Internal(err))
		return
	}
	if run.Status != RunStatusSucceeded && run.Status != RunStatusSucceededFallback {
		httpx.Error(c, h.log, errs.Conflict("forecast results are not available for this run"))
		return
	}
	forecasts, err := h.svc.ListForecastsByRun(c.Request.Context(), principal.OrgID, runID)
	if err != nil {
		httpx.Error(c, h.log, errs.Internal(err))
		return
	}
	response := make([]ForecastPointResponse, 0, len(forecasts))
	for i := range forecasts {
		response = append(response, forecastPointResponse(&forecasts[i]))
	}
	c.JSON(http.StatusOK, response)
}

func forecastPointResponse(forecast *AIForecast) ForecastPointResponse {
	response := ForecastPointResponse{
		BranchID: forecast.BranchID, WarehouseID: forecast.WarehouseID,
		MedicineID:     forecast.MedicineID,
		ForecastDate:   forecast.ForecastDate.UTC().Format("2006-01-02"),
		PredictedUnits: string(forecast.PredictedUnits), UnitCode: forecast.UnitCode,
		ConfidenceMethod: forecast.ConfidenceMethod, CurrencyCode: forecast.CurrencyCode,
	}
	if forecast.LowerBound != nil {
		value := string(*forecast.LowerBound)
		response.LowerBound = &value
	}
	if forecast.UpperBound != nil {
		value := string(*forecast.UpperBound)
		response.UpperBound = &value
	}
	if forecast.ConfidenceLevel != nil {
		value := string(*forecast.ConfidenceLevel)
		response.ConfidenceLevel = &value
	}
	if forecast.PredictedRevenue != nil {
		value := string(*forecast.PredictedRevenue)
		response.PredictedRevenue = &value
	}
	return response
}

func (h *Handler) ReviewRecommendation(c *gin.Context) {
	principal, ok := aiPrincipal(c)
	if !ok {
		return
	}
	recID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, h.log, errs.Validation("id must be a valid UUID"))
		return
	}
	var body struct {
		Decision ReviewDecisionType `json:"decision"`
		Reason   string             `json:"reason"`
		Version  int64              `json:"version"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		httpx.Error(c, h.log, errs.Validation("invalid review request"))
		return
	}
	if !body.Decision.Valid() || body.Version <= 0 ||
		(body.Decision == ReviewDecisionReject && strings.TrimSpace(body.Reason) == "") {
		httpx.Error(c, h.log, errs.Validation("decision, positive version, and rejection reason are required"))
		return
	}
	if err := h.svc.ReviewRecommendation(c.Request.Context(), principal.OrgID, recID, principal.UserID, body.Decision, body.Reason, body.Version); err != nil {
		var appErr *errs.AppError
		if errors.As(err, &appErr) {
			httpx.Error(c, h.log, appErr)
			return
		}
		httpx.Error(c, h.log, errs.Internal(err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *Handler) GetRecommendation(c *gin.Context) {
	principal, ok := aiPrincipal(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, h.log, errs.Validation("id must be a valid UUID"))
		return
	}
	rec, err := h.svc.GetRecommendation(c.Request.Context(), principal.OrgID, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(c, h.log, errs.NotFound("AI recommendation"))
			return
		}
		httpx.Error(c, h.log, errs.Internal(err))
		return
	}
	c.JSON(http.StatusOK, rec)
}

func aiPrincipal(c *gin.Context) (appctx.Principal, bool) {
	principal, ok := appctx.CurrentPrincipal(c.Request.Context())
	if !ok {
		httpx.Error(c, nil, errs.Unauthenticated())
		return appctx.Principal{}, false
	}
	if principal.OrgID == uuid.Nil || principal.UserID == uuid.Nil {
		httpx.Error(c, nil, errs.Unauthenticated())
		return appctx.Principal{}, false
	}
	return principal, true
}
