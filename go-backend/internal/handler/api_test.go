package handler

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-backend/internal/broker"
	"go-backend/internal/collector"
	"go-backend/internal/service"
)

func testRouter() http.Handler {
	repo := newMockRepo()
	logger := slog.Default()
	pipeline := service.NewPipelineService(repo, broker.NewFallbackBroker(logger), collector.NewWildberriesCollector(&http.Client{}, logger), logger)
	return NewHandler(repo, pipeline, logger).InitRoutes()
}

func requestJSON(t *testing.T, router http.Handler, method, path, body string, status int, out any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s %s: expected %d, got %d: %s", method, path, status, rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func TestRejectedRequests(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"broken JSON", "POST", "/products", "{", 400},
		{"missing title", "POST", "/products", "{}", 400},
		{"blank name", "POST", "/api/products/analyze", `{"name":"   "}`, 400},
		{"invalid id", "GET", "/products/abc", "", 400},
		{"id overflow", "GET", "/api/products/9223372036854775808", "", 400},
		{"unknown product", "GET", "/api/products/42", "", 404},
		{"missing rating", "GET", "/rating/product/42", "", 404},
		{"invalid reviews", "POST", "/reviews/bulk", `{"reviews":42}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := testRouter()
			var res struct{ Detail string }
			requestJSON(t, router, tc.method, tc.path, tc.body, tc.status, &res)
			if res.Detail == "" {
				t.Fatal("missing error detail")
			}
			var products []any
			requestJSON(t, router, "GET", "/products", "", 200, &products)
			if products == nil || len(products) != 0 {
				t.Fatalf("expected empty catalog: %v", products)
			}
		})
	}
}

func TestReviewImportAndProductDeletion(t *testing.T) {
	router := testRouter()
	var product struct{ ID int64 }
	requestJSON(t, router, "POST", "/products", `{"title":"Mouse"}`, 200, &product)
	if product.ID != 1 {
		t.Fatalf("expected first product ID 1, got %d", product.ID)
	}
	var result struct{ Inserted int }
	requestJSON(t, router, "POST", "/reviews/bulk", `{"product_id":1,"reviews":[{"source":"wb","text":"Nice"},{"source":"ozon","text":"OK"}]}`, 200, &result)
	if result.Inserted != 2 {
		t.Fatalf("inserted: %d", result.Inserted)
	}
	var reviews []struct{ ID, Marketplace, Text, Sentiment string }
	requestJSON(t, router, "GET", "/api/products/1/reviews", "", 200, &reviews)
	if len(reviews) != 2 || reviews[0].Marketplace != "Wildberries" || reviews[1].Marketplace != "Ozon" || reviews[0].ID != "1" || reviews[0].Text != "Nice" || reviews[0].Sentiment != "neutral" {
		t.Fatalf("unexpected reviews: %+v", reviews)
	}
	var response map[string]any
	requestJSON(t, router, "DELETE", "/api/products/1", "", 200, &response)
	requestJSON(t, router, "GET", "/products/1", "", 404, &response)
	requestJSON(t, router, "DELETE", "/api/products/1", "", 404, &response)
}
