package supplier

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"backend/internal/middleware"
)

func TestRegisterRoutesMountsSupplierContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	h := &Handler{}
	h.RegisterRoutes(engine.Group("/api/v1"), middleware.New(nil, nil, nil))

	routes := map[string]bool{}
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = true
	}

	for _, route := range []string{
		"POST /api/v1/suppliers",
		"GET /api/v1/suppliers",
		"GET /api/v1/suppliers/:id",
		"PATCH /api/v1/suppliers/:id",
		"DELETE /api/v1/suppliers/:id",
	} {
		if !routes[route] {
			t.Errorf("missing supplier route %s", route)
		}
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/suppliers/not-a-uuid", nil)
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	if response.Code == http.StatusNotFound {
		t.Fatal("supplier detail route was not mounted")
	}
}
