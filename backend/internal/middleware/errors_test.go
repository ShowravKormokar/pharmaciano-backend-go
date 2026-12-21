package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"backend/internal/common/constants"
	appctx "backend/internal/common/context"
	errs "backend/internal/errors"
)

func TestAbortErrorPreserves5xxStatusAndHidesDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mw := New(nil, nil, nil)
	engine := gin.New()
	engine.GET("/", func(c *gin.Context) {
		mw.abortError(c, errs.New(errs.CodeServiceUnavailable, "private backend detail"))
	})

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}

	var body struct {
		Success bool `json:"success"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Error.Code != string(errs.CodeInternal) || body.Error.Message != "internal server error" {
		t.Fatalf("unexpected generic error response: %+v", body)
	}
}

func TestSuperAdminOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		role       string
		wantStatus int
	}{
		{role: constants.RoleSuperAdmin, wantStatus: http.StatusNoContent},
		{role: constants.RoleAdmin, wantStatus: http.StatusForbidden},
	} {
		t.Run(tc.role, func(t *testing.T) {
			ctx := appctx.WithPrincipal(httptest.NewRequest(http.MethodPost, "/", nil).Context(), appctx.Principal{
				UserID:   uuid.New(),
				RoleName: tc.role,
			})
			request := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
			recorder := httptest.NewRecorder()
			router := gin.New()
			router.Use((&Middleware{log: zap.NewNop()}).SuperAdminOnly())
			router.POST("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
			router.ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
		})
	}
}
