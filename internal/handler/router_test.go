package handler

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"warehouse-backend/docs"
)

func TestDocumentationAndCORS(t *testing.T) {
	router := New(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), []string{"http://localhost:3000"})
	for _, path := range []string{"/docs", "/openapi.yaml", "/docs/assets/swagger-ui-bundle.js", "/docs/assets/swagger-ui.css"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || response.Body.Len() == 0 {
			t.Fatalf("%s = %d, %d bytes", path, response.Code, response.Body.Len())
		}
		if path == "/openapi.yaml" && !bytes.Equal(response.Body.Bytes(), docs.OpenAPI) {
			t.Fatal("embedded OpenAPI response differs from the client contract")
		}
		if path == "/docs" && !strings.Contains(response.Body.String(), "url: \"/openapi.yaml\"") {
			t.Fatal("Swagger UI must load the local API contract")
		}
	}
	for origin, expected := range map[string]string{"http://localhost:3000": "http://localhost:3000", "http://other.test": ""} {
		request := httptest.NewRequest(http.MethodOptions, "/api/v1/tasks", nil)
		request.Header.Set("Origin", origin)
		request.Header.Set("Access-Control-Request-Method", "POST")
		request.Header.Set("Access-Control-Request-Headers", "Content-Type")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusNoContent || response.Header().Get("Access-Control-Allow-Origin") != expected {
			t.Errorf("preflight for %q = %d, %v", origin, response.Code, response.Header())
		}
	}
}
