package handler

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"go-backend/internal/domain"
	"go-backend/internal/repository"
	"go-backend/internal/service"
)

type Handler struct {
	repo     repository.Repository
	pipeline *service.PipelineService
	logger   *slog.Logger
}

func NewHandler(repo repository.Repository, pipeline *service.PipelineService, logger *slog.Logger) *Handler {
	return &Handler{
		repo:     repo,
		pipeline: pipeline,
		logger:   logger,
	}
}

func (h *Handler) InitRoutes() http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	r.Get("/health", h.handleHealth)

	// Direct REST API (as per README specifications)
	r.Route("/products", func(r chi.Router) {
		r.Post("/", h.handleCreateProduct)
		r.Get("/", h.handleListProducts)
		r.Route("/{id}", func(r chi.Router) {
			r.Get("/", h.handleGetProduct)
			r.Delete("/", h.handleDeleteProduct)
			r.Post("/collect", h.handleCollectReviews)
			r.Post("/analyze", h.handleAnalyzeProduct)
			r.Post("/rating", h.handleCalculateRating)
			r.Get("/summary", h.handleGetSummary)
			r.Get("/reviews", h.handleGetProductReviewsDirect)
		})
	})

	// Frontend-specific API routes (/api/*)
	r.Route("/api/products", func(r chi.Router) {
		r.Get("/", h.handleListProductsFrontend)
		r.Post("/analyze", h.handleCreateAndAnalyzeFrontend)
		r.Route("/{id}", func(r chi.Router) {
			r.Get("/", h.handleGetProductFrontend)
			r.Post("/refresh", h.handleRefreshProductFrontend)
			r.Delete("/", h.handleDeleteProductFrontend)
			r.Get("/reviews", h.handleGetReviewsFrontend)
			r.Get("/stats", h.handleGetStatsFrontend)
		})
	})

	// Backward compatibility alias routes
	r.Post("/reviews/bulk", h.handleReviewsBulk)
	r.Post("/rating/product/{id}", h.handleCalculateRating)
	r.Get("/rating/product/{id}", h.handleGetRatingLegacy)
	r.Post("/collect", h.handleCollectDirect)

	return r
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "go-backend",
		"version": "1.26.5",
	})
}

// -------------------------------------------------------------
// Direct REST API Handlers
// -------------------------------------------------------------

func (h *Handler) handleCreateProduct(w http.ResponseWriter, r *http.Request) {
	var input domain.ProductCreate
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	if strings.TrimSpace(input.Title) == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	if strings.TrimSpace(input.Marketplace) == "" {
		input.Marketplace = "all"
	}

	prod, err := h.repo.CreateProduct(r.Context(), input)
	if err != nil {
		h.logger.Error("create product failed", "error", err)
		writeError(w, http.StatusInternalServerError, "Failed to create product")
		return
	}

	writeJSON(w, http.StatusOK, prod)
}

func (h *Handler) handleGetProduct(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	prod, err := h.repo.GetProduct(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if prod == nil {
		writeError(w, http.StatusNotFound, "Product not found")
		return
	}

	writeJSON(w, http.StatusOK, prod)
}

func (h *Handler) handleListProducts(w http.ResponseWriter, r *http.Request) {
	products, err := h.repo.ListProducts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if products == nil {
		products = []domain.Product{}
	}
	writeJSON(w, http.StatusOK, products)
}

func (h *Handler) handleDeleteProduct(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	if err := h.repo.DeleteProduct(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "Product not found or delete failed")
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":     "deleted",
		"product_id": id,
	})
}

func (h *Handler) handleCollectReviews(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	res, err := h.pipeline.CollectReviews(r.Context(), id)
	if err != nil {
		h.logger.Error("collect reviews failed", "error", err, "product_id", id)
		writeError(w, http.StatusBadGateway, fmt.Sprintf("Collection error: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleAnalyzeProduct(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	force := r.URL.Query().Get("force") == "true"
	analyzed, skipped, err := h.pipeline.AnalyzeProduct(r.Context(), id, force)
	if err != nil {
		h.logger.Error("analyze product failed", "error", err, "product_id", id)
		writeError(w, http.StatusBadGateway, fmt.Sprintf("Analysis error: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"product_id": id,
		"analyzed":   analyzed,
		"skipped":    skipped,
		"status":     "completed",
	})
}

func (h *Handler) handleCalculateRating(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	rating, err := h.pipeline.CalculateRating(r.Context(), id)
	if err != nil {
		h.logger.Error("calculate rating failed", "error", err, "product_id", id)
		writeError(w, http.StatusInternalServerError, "Calculation error")
		return
	}

	writeJSON(w, http.StatusOK, rating)
}

func (h *Handler) handleGetSummary(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	summary, err := h.pipeline.GetProductSummary(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "Product summary not found")
		return
	}

	writeJSON(w, http.StatusOK, summary)
}

func (h *Handler) handleGetProductReviewsDirect(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	reviews, err := h.repo.GetProductReviews(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if reviews == nil {
		reviews = []domain.Review{}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"product_id": id,
		"count":      len(reviews),
		"reviews":    reviews,
	})
}

// -------------------------------------------------------------
// Frontend API Handlers (/api/products/*)
// -------------------------------------------------------------

func (h *Handler) handleListProductsFrontend(w http.ResponseWriter, r *http.Request) {
	products, err := h.repo.ListProducts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Database error")
		return
	}

	cards := make([]*domain.ProductCard, 0, len(products))
	for _, p := range products {
		card, err := h.pipeline.ComposeProductCard(r.Context(), &p)
		if err != nil {
			h.logger.Warn("compose product card failed", "product_id", p.ID, "error", err)
			continue
		}
		cards = append(cards, card)
	}

	writeJSON(w, http.StatusOK, cards)
}

func (h *Handler) handleCreateAndAnalyzeFrontend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON input")
		return
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "Product name is required")
		return
	}

	card, err := h.pipeline.RunFullPipeline(r.Context(), name)
	if err != nil {
		h.logger.Error("frontend run full pipeline failed", "name", name, "error", err)
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("Pipeline execution failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, card)
}

func (h *Handler) handleGetProductFrontend(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	prod, err := h.repo.GetProduct(r.Context(), id)
	if err != nil || prod == nil {
		writeError(w, http.StatusNotFound, "Product not found")
		return
	}

	card, err := h.pipeline.ComposeProductCard(r.Context(), prod)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to compose product card")
		return
	}

	writeJSON(w, http.StatusOK, card)
}

func (h *Handler) handleRefreshProductFrontend(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	prod, err := h.repo.GetProduct(r.Context(), id)
	if err != nil || prod == nil {
		writeError(w, http.StatusNotFound, "Product not found")
		return
	}

	// 1. Collect new reviews
	_, _ = h.pipeline.CollectReviews(r.Context(), id)

	// 2. Analyze
	_, _, _ = h.pipeline.AnalyzeProduct(r.Context(), id, true)

	// 3. Rate
	_, _ = h.pipeline.CalculateRating(r.Context(), id)

	// 4. Return updated card
	card, err := h.pipeline.ComposeProductCard(r.Context(), prod)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to compose card")
		return
	}

	writeJSON(w, http.StatusOK, card)
}

func (h *Handler) handleDeleteProductFrontend(w http.ResponseWriter, r *http.Request) {
	h.handleDeleteProduct(w, r)
}

func (h *Handler) handleGetReviewsFrontend(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	reviews, err := h.repo.GetProductReviews(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Database error")
		return
	}

	type FrontendReview struct {
		ID          string   `json:"id"`
		Marketplace string   `json:"marketplace"`
		Text        string   `json:"text"`
		Sentiment   string   `json:"sentiment"`
		Confidence  *float64 `json:"confidence"`
		CreatedAt   string   `json:"createdAt"`
	}

	items := make([]FrontendReview, 0, len(reviews))
	for _, rev := range reviews {
		sentiment := "neutral"
		if rev.Sentiment != nil {
			sentiment = *rev.Sentiment
		}

		dateStr := rev.CreatedAt.Format("2006-01-02T15:04:05Z07:00")
		if rev.PublishedAt != nil {
			dateStr = rev.PublishedAt.Format("2006-01-02T15:04:05Z07:00")
		}

		marketplace := rev.Source
		switch strings.ToLower(marketplace) {
		case "wildberries", "wb":
			marketplace = "Wildberries"
		case "ozon":
			marketplace = "Ozon"
		case "yandex", "yandex_market", "yandex-market":
			marketplace = "Яндекс Маркет"
		}

		items = append(items, FrontendReview{
			ID:          strconv.FormatInt(rev.ID, 10),
			Marketplace: marketplace,
			Text:        rev.Text,
			Sentiment:   sentiment,
			Confidence:  rev.Confidence,
			CreatedAt:   dateStr,
		})
	}

	writeJSON(w, http.StatusOK, items)
}

func (h *Handler) handleGetStatsFrontend(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	stats, err := h.pipeline.GetProductStats(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "Stats not found")
		return
	}

	writeJSON(w, http.StatusOK, stats)
}

// -------------------------------------------------------------
// Legacy Backward-Compatibility Handlers
// -------------------------------------------------------------

func (h *Handler) handleReviewsBulk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProductID int64                     `json:"product_id"`
		Reviews   []domain.NormalizedReview `json:"reviews"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON input")
		return
	}

	inserted, skipped, err := h.repo.SaveReviewsBulk(r.Context(), body.ProductID, body.Reviews)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"product_id":         body.ProductID,
		"inserted":           inserted,
		"skipped_duplicates": skipped,
	})
}

func (h *Handler) handleGetRatingLegacy(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid product ID")
		return
	}

	rating, err := h.repo.GetRating(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if rating == nil {
		writeError(w, http.StatusNotFound, "Rating not found")
		return
	}

	writeJSON(w, http.StatusOK, rating)
}

func (h *Handler) handleCollectDirect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProductID int64 `json:"product_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	res, err := h.pipeline.CollectReviews(r.Context(), req.ProductID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, res)
}

// -------------------------------------------------------------
// Helpers
// -------------------------------------------------------------

func parseID(val string) (int64, error) {
	return strconv.ParseInt(val, 10, 64)
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}
