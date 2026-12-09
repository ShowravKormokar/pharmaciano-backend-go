package ai

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"backend/internal/middleware"
	"backend/internal/platform/db"
)

type Handler struct {
	svc *Service
	log *zap.Logger
}

func New(database *db.DB, v interface{}, log *zap.Logger) *Handler {
	repo := NewRepository(database)
	svc := NewService(repo, log)
	return NewHandler(svc, log)
}

func NewHandler(svc *Service, log *zap.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, mw *middleware.Middleware) {
	g := rg.Group("/ai")
	g.GET("/runs", h.ListRuns)
	g.POST("/runs", h.CreateRun)
	g.GET("/runs/:org_id/:id", h.GetRun)
	g.GET("/recommendations/:org_id/:id", h.GetRecommendation)
	g.POST("/recommendations/:org_id/:id/review", h.ReviewRecommendation)
}

func (h *Handler) CreateRun(c *gin.Context) {
	var run AIRun
	if err := c.ShouldBindJSON(&run); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.svc.CreateRun(c.Request.Context(), &run); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, run)
}

func (h *Handler) GetRun(c *gin.Context) {
	orgID, _ := uuid.Parse(c.Param("org_id"))
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	run, err := h.svc.GetRun(c.Request.Context(), orgID, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) ListRuns(c *gin.Context) {
	orgID, _ := uuid.Parse(c.Param("org_id"))
	runs, err := h.svc.ListRuns(c.Request.Context(), orgID, nil, nil, 20)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, runs)
}

func (h *Handler) ReviewRecommendation(c *gin.Context) {
	orgID, _ := uuid.Parse(c.Param("org_id"))
	recID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var body struct {
		ReviewerID uuid.UUID         `json:"reviewer_id"`
		Decision   ReviewDecisionType `json:"decision"`
		Reason     string            `json:"reason"`
		Version    int64             `json:"version"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.svc.ReviewRecommendation(c.Request.Context(), orgID, recID, body.ReviewerID, body.Decision, body.Reason, body.Version); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *Handler) GetRecommendation(c *gin.Context) {
	orgID, _ := uuid.Parse(c.Param("org_id"))
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	rec, err := h.svc.GetRecommendation(c.Request.Context(), orgID, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, rec)
}
