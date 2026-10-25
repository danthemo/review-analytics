package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"go-backend/internal/broker"
	"go-backend/internal/collector"
	"go-backend/internal/domain"
	"go-backend/internal/service"
)

type mockRepo struct {
	products map[int64]domain.Product
	reviews  map[int64][]domain.Review
	ratings  map[int64]domain.Rating
	nextID   int64
}

func newMockRepo() *mockRepo {
	return &mockRepo{
		products: make(map[int64]domain.Product),
		reviews:  make(map[int64][]domain.Review),
		ratings:  make(map[int64]domain.Rating),
		nextID:   1,
	}
}

func (m *mockRepo) CreateProduct(ctx context.Context, p domain.ProductCreate) (*domain.Product, error) {
	prod := domain.Product{
		ID:                   m.nextID,
		Marketplace:          p.Marketplace,
		MarketplaceProductID: p.MarketplaceProductID,
		Title:                p.Title,
		URL:                  p.URL,
		CreatedAt:            time.Now(),
		UpdatedAt:            time.Now(),
	}
	m.products[m.nextID] = prod
	m.nextID++
	return &prod, nil
}

func (m *mockRepo) GetProduct(ctx context.Context, id int64) (*domain.Product, error) {
	p, ok := m.products[id]
	if !ok {
		return nil, nil
	}
	return &p, nil
}

func (m *mockRepo) ListProducts(ctx context.Context) ([]domain.Product, error) {
	var list []domain.Product
	for _, p := range m.products {
		list = append(list, p)
	}
	return list, nil
}

func (m *mockRepo) DeleteProduct(ctx context.Context, id int64) error {
	if _, ok := m.products[id]; !ok {
		return fmt.Errorf("not found")
	}
	delete(m.products, id)
	delete(m.reviews, id)
	delete(m.ratings, id)
	return nil
}

func (m *mockRepo) SaveReviewsBulk(ctx context.Context, productID int64, reviews []domain.NormalizedReview) (int, int, error) {
	var stored []domain.Review
	for i, r := range reviews {
		stored = append(stored, domain.Review{
			ID:                int64(i + 1),
			ProductID:         productID,
			Text:              r.Text,
			Source:            r.Source,
			MarketplaceRating: r.MarketplaceRating,
			CreatedAt:         time.Now(),
		})
	}
	m.reviews[productID] = stored
	return len(reviews), 0, nil
}

func (m *mockRepo) GetProductReviews(ctx context.Context, productID int64) ([]domain.Review, error) {
	return m.reviews[productID], nil
}

func (m *mockRepo) GetUnanalyzedReviews(ctx context.Context, productID int64) ([]domain.MLReviewItem, error) {
	return nil, nil
}

func (m *mockRepo) GetAllReviewItems(ctx context.Context, productID int64) ([]domain.MLReviewItem, error) {
	return nil, nil
}

func (m *mockRepo) UpsertAnalysis(ctx context.Context, reviewID int64, sentiment string, confidence float64) error {
	return nil
}

func (m *mockRepo) UpsertRating(ctx context.Context, rating *domain.Rating) error {
	m.ratings[rating.ProductID] = *rating
	return nil
}

func (m *mockRepo) GetRating(ctx context.Context, productID int64) (*domain.Rating, error) {
	r, ok := m.ratings[productID]
	if !ok {
		return nil, nil
	}
	return &r, nil
}

func (m *mockRepo) GetSentimentCounts(ctx context.Context, productID int64) (int, int, int, int, error) {
	return 5, 2, 1, 8, nil
}

func TestHealthEndpoint(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	repo := newMockRepo()
	brk := broker.NewFallbackBroker(logger)
	wb := collector.NewWildberriesCollector(&http.Client{}, logger)
	pipe := service.NewPipelineService(repo, brk, wb, logger)
	h := NewHandler(repo, pipe, logger)
	router := h.InitRoutes()

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var res map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if res["status"] != "ok" {
		t.Fatalf("expected status 'ok', got %s", res["status"])
	}
}

func TestProductLifecycle(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	repo := newMockRepo()
	brk := broker.NewFallbackBroker(logger)
	wb := collector.NewWildberriesCollector(&http.Client{}, logger)
	pipe := service.NewPipelineService(repo, brk, wb, logger)
	h := NewHandler(repo, pipe, logger)
	router := h.InitRoutes()

	// 1. Create Product
	createBody := map[string]string{"title": "Test Wireless Mouse", "marketplace": "all"}
	bodyBytes, _ := json.Marshal(createBody)
	req := httptest.NewRequest(http.MethodPost, "/products", bytes.NewReader(bodyBytes))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("create product failed, status: %d, body: %s", rec.Code, rec.Body.String())
	}

	var created domain.Product
	_ = json.NewDecoder(rec.Body).Decode(&created)
	if created.ID == 0 || created.Title != "Test Wireless Mouse" {
		t.Fatalf("unexpected created product: %+v", created)
	}

	// 2. Get Product
	reqGet := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/products/%d", created.ID), nil)
	recGet := httptest.NewRecorder()
	router.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("get product failed, status: %d", recGet.Code)
	}

	// 3. Frontend List
	reqList := httptest.NewRequest(http.MethodGet, "/api/products", nil)
	recList := httptest.NewRecorder()
	router.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("list products frontend failed, status: %d", recList.Code)
	}
	var cards []domain.ProductCard
	_ = json.NewDecoder(recList.Body).Decode(&cards)
	if len(cards) != 1 {
		t.Fatalf("expected 1 card, got %d", len(cards))
	}
}
