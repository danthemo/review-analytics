package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-backend/internal/broker"
	"go-backend/internal/collector"
	"go-backend/internal/domain"
	"go-backend/internal/repository"
)

type PipelineService struct {
	repo        repository.Repository
	broker      broker.BrokerClient
	wbCollector *collector.WildberriesCollector
	logger      *slog.Logger
}

func NewPipelineService(
	repo repository.Repository,
	broker broker.BrokerClient,
	wbCollector *collector.WildberriesCollector,
	logger *slog.Logger,
) *PipelineService {
	return &PipelineService{
		repo:        repo,
		broker:      broker,
		wbCollector: wbCollector,
		logger:      logger,
	}
}

// ResolveMarketplaces expands shorthand marketplace names into canonical slice.
func ResolveMarketplaces(raw string) []string {
	m := strings.TrimSpace(strings.ToLower(raw))
	if m == "all" || m == "all_marketplaces" || m == "all-marketplaces" || m == "multi" || m == "" {
		return []string{"wildberries", "ozon", "yandex_market"}
	}
	if m == "wildberries" {
		return []string{"wildberries"}
	}
	if m == "ozon" {
		return []string{"ozon"}
	}
	if m == "yandex" || m == "yandex_market" || m == "yandex-market" {
		return []string{"yandex_market"}
	}
	return []string{m}
}

// CollectReviews gathers reviews from external marketplaces and saves them deduplicated in DB.
func (s *PipelineService) CollectReviews(ctx context.Context, productID int64) (map[string]interface{}, error) {
	prod, err := s.repo.GetProduct(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("fetch product %d: %w", productID, err)
	}
	if prod == nil {
		return nil, fmt.Errorf("product %d not found", productID)
	}

	marketplaces := ResolveMarketplaces(prod.Marketplace)
	s.logger.Info("starting review collection", "product_id", productID, "marketplaces", marketplaces)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var allReviews []domain.NormalizedReview
	completed := []string{}
	failed := make(map[string]string)

	for _, mp := range marketplaces {
		wg.Add(1)
		go func(m string) {
			defer wg.Done()

			var collected []domain.NormalizedReview
			var collectErr error
			resp, pErr := s.broker.PublishParserTask(ctx, domain.ParserTaskRequest{
				Marketplace: m,
				Query:       prod.Title,
				ProductURL:  prod.URL,
			})
			if pErr == nil && resp.Status == "success" && len(resp.Reviews) > 0 {
				collected = resp.Reviews
			} else {
				// If marketplace is wildberries and python-parser returned no reviews or error,
				// fall back to the native Go collector
				if m == "wildberries" {
					s.logger.Info("[COLLECTOR] python-parser for Wildberries returned no reviews or error, trying native Go collector fallback", "parser_err", pErr)
					wbReviews, wbErr := s.wbCollector.Collect(ctx, prod.Title, prod.MarketplaceProductID)
					if wbErr == nil && len(wbReviews) > 0 {
						collected = wbReviews
						collectErr = nil
					} else {
						if pErr != nil {
							collectErr = pErr
						} else if resp != nil && resp.Error != "" {
							collectErr = fmt.Errorf("parser returned failure: %s", resp.Error)
						} else {
							collectErr = wbErr
						}
					}
				} else {
					if pErr != nil {
						collectErr = pErr
					} else if resp != nil && resp.Status == "failed" {
						collectErr = fmt.Errorf("parser returned failure: %s", resp.Error)
					}
				}
			}

			mu.Lock()
			defer mu.Unlock()
			if collectErr != nil {
				s.logger.Warn("[COLLECTOR] Marketplace collection warning/error", "marketplace", m, "error", collectErr)
				failed[m] = collectErr.Error()
			} else {
				completed = append(completed, m)
				allReviews = append(allReviews, collected...)
			}
		}(mp)
	}

	wg.Wait()

	inserted, skipped, err := s.repo.SaveReviewsBulk(ctx, productID, allReviews)
	if err != nil {
		s.logger.Error("failed to save collected reviews in DB", "error", err, "product_id", productID)
		return nil, fmt.Errorf("save reviews: %w", err)
	}

	s.logger.Info("review collection finished",
		"product_id", productID,
		"collected", len(allReviews),
		"inserted", inserted,
		"skipped_duplicates", skipped,
		"failed_marketplaces", len(failed),
	)

	return map[string]interface{}{
		"product_id":             productID,
		"collected":              len(allReviews),
		"saved":                  inserted,
		"skipped_duplicates":     skipped,
		"requested_marketplaces": marketplaces,
		"completed_marketplaces": completed,
		"failed_marketplaces":    failed,
	}, nil
}

// AnalyzeProduct dispatches unanalyzed reviews to python-ml worker and records results.
func (s *PipelineService) AnalyzeProduct(ctx context.Context, productID int64, force bool) (int, int, error) {
	prod, err := s.repo.GetProduct(ctx, productID)
	if err != nil {
		return 0, 0, fmt.Errorf("fetch product %d: %w", productID, err)
	}
	if prod == nil {
		return 0, 0, fmt.Errorf("product %d not found", productID)
	}

	var items []domain.MLReviewItem
	if force {
		items, err = s.repo.GetAllReviewItems(ctx, productID)
	} else {
		items, err = s.repo.GetUnanalyzedReviews(ctx, productID)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("fetch target reviews for analysis: %w", err)
	}

	allReviews, err := s.repo.GetProductReviews(ctx, productID)
	if err != nil {
		return 0, 0, fmt.Errorf("fetch all reviews count: %w", err)
	}

	if len(items) == 0 {
		s.logger.Info("no new reviews to analyze", "product_id", productID)
		// Recalculate rating anyway to ensure consistency
		_, _ = s.CalculateRating(ctx, productID)
		return 0, len(allReviews), nil
	}

	s.logger.Info("dispatching reviews to ML analyzer", "product_id", productID, "count", len(items), "force", force)

	// Process in batches of 50
	batchSize := 50
	analyzedCount := 0

	for i := 0; i < len(items); i += batchSize {
		end := i + batchSize
		if end > len(items) {
			end = len(items)
		}
		batch := items[i:end]

		resp, err := s.broker.PublishMLTask(ctx, domain.MLTaskRequest{
			Reviews: batch,
		})
		if err != nil {
			s.logger.Error("failed to process ML batch", "error", err, "batch_start", i)
			continue
		}

		for _, res := range resp.Results {
			if res.Error != "" {
				s.logger.Warn("individual review analysis error", "review_id", res.ID, "error", res.Error)
				continue
			}
			if err := s.repo.UpsertAnalysis(ctx, res.ID, res.Sentiment, res.Confidence); err != nil {
				s.logger.Error("failed to upsert analysis result", "error", err, "review_id", res.ID)
				continue
			}
			analyzedCount++
		}
	}

	// Update product rating after analysis
	_, err = s.CalculateRating(ctx, productID)
	if err != nil {
		s.logger.Error("recalculating rating failed after analysis", "error", err, "product_id", productID)
	}

	skipped := len(allReviews) - analyzedCount
	if skipped < 0 {
		skipped = 0
	}

	return analyzedCount, skipped, nil
}

// CalculateRating aggregates sentiment counts and recalculates Bayesian rating.
func (s *PipelineService) CalculateRating(ctx context.Context, productID int64) (*domain.Rating, error) {
	pos, neu, neg, _, err := s.repo.GetSentimentCounts(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("get sentiment counts: %w", err)
	}

	rating := CalculateRating(productID, pos, neu, neg)

	if err := s.repo.UpsertRating(ctx, rating); err != nil {
		return nil, fmt.Errorf("save rating: %w", err)
	}

	s.logger.Info("recalculated product rating",
		"product_id", productID,
		"positive", pos,
		"neutral", neu,
		"negative", neg,
		"final_rating", rating.FinalRating,
	)

	return rating, nil
}

// GetProductSummary builds complete summary for /products/{id}/summary.
func (s *PipelineService) GetProductSummary(ctx context.Context, productID int64) (*domain.ProductSummary, error) {
	prod, err := s.repo.GetProduct(ctx, productID)
	if err != nil || prod == nil {
		return nil, fmt.Errorf("product not found")
	}

	reviews, err := s.repo.GetProductReviews(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("fetch reviews: %w", err)
	}

	rating, err := s.repo.GetRating(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("fetch rating: %w", err)
	}

	sentiment := map[string]int{"positive": 0, "neutral": 0, "negative": 0}
	stats := domain.RatingSummaryStats{
		SentimentScore: 0,
		BayesianScore:  0.5,
		FinalRating:    3.0,
	}

	if rating != nil {
		sentiment["positive"] = rating.PositiveCount
		sentiment["neutral"] = rating.NeutralCount
		sentiment["negative"] = rating.NegativeCount
		stats.SentimentScore = rating.SentimentScore
		stats.BayesianScore = rating.BayesianScore
		stats.FinalRating = rating.FinalRating
	} else {
		for _, r := range reviews {
			if r.Sentiment != nil {
				sentiment[*r.Sentiment]++
			}
		}
	}

	return &domain.ProductSummary{
		Product:      *prod,
		ReviewsCount: len(reviews),
		Sentiment:    sentiment,
		Rating:       stats,
	}, nil
}

// ComposeProductCard formats product into the card format required by frontend.
func (s *PipelineService) ComposeProductCard(ctx context.Context, product *domain.Product) (*domain.ProductCard, error) {
	reviews, err := s.repo.GetProductReviews(ctx, product.ID)
	if err != nil {
		return nil, err
	}

	rating, _ := s.repo.GetRating(ctx, product.ID)

	sentimentTotals := map[string]int{"positive": 0, "neutral": 0, "negative": 0}
	var finalRating float64 = 0.0

	if rating != nil {
		sentimentTotals["positive"] = rating.PositiveCount
		sentimentTotals["neutral"] = rating.NeutralCount
		sentimentTotals["negative"] = rating.NegativeCount
		finalRating = round(rating.FinalRating, 2)
	} else {
		for _, r := range reviews {
			if r.Sentiment != nil {
				sentimentTotals[*r.Sentiment]++
			}
		}
		finalRating = round(computeReviewsRating(reviews), 2)
	}

	status := "in_progress"
	if rating != nil && rating.TotalReviews > 0 {
		status = "completed"
	} else if len(reviews) == 0 {
		status = "pending"
	}

	lastAnalyzed := product.UpdatedAt.Format(time.RFC3339)
	if rating != nil && !rating.UpdatedAt.IsZero() {
		lastAnalyzed = rating.UpdatedAt.Format(time.RFC3339)
	}

	return &domain.ProductCard{
		ID:             strconv.FormatInt(product.ID, 10),
		Name:           product.Title,
		Rating:         finalRating,
		ReviewsCount:   len(reviews),
		Status:         status,
		LastAnalyzedAt: lastAnalyzed,
		Sentiment:      sentimentTotals,
	}, nil
}

// GetProductStats creates detailed statistics for graphs on the frontend.
func (s *PipelineService) GetProductStats(ctx context.Context, productID int64) (*domain.ProductStats, error) {
	reviews, err := s.repo.GetProductReviews(ctx, productID)
	if err != nil {
		return nil, err
	}

	rating, _ := s.repo.GetRating(ctx, productID)

	sentimentTotals := map[string]int{"positive": 0, "neutral": 0, "negative": 0}
	var ratingVal float64 = 0.0

	if rating != nil {
		sentimentTotals["positive"] = rating.PositiveCount
		sentimentTotals["neutral"] = rating.NeutralCount
		sentimentTotals["negative"] = rating.NegativeCount
		ratingVal = round(rating.FinalRating, 2)
	} else {
		for _, r := range reviews {
			if r.Sentiment != nil {
				sentimentTotals[*r.Sentiment]++
			}
		}
		ratingVal = round(computeReviewsRating(reviews), 2)
	}

	total := sentimentTotals["positive"] + sentimentTotals["neutral"] + sentimentTotals["negative"]
	percentages := map[string]float64{"positive": 0.0, "neutral": 0.0, "negative": 0.0}
	if total > 0 {
		percentages["positive"] = round((float64(sentimentTotals["positive"])/float64(total))*100, 1)
		percentages["neutral"] = round((float64(sentimentTotals["neutral"])/float64(total))*100, 1)
		percentages["negative"] = round((float64(sentimentTotals["negative"])/float64(total))*100, 1)
	}

	marketplaceStats := buildMarketplaceStats(reviews)

	return &domain.ProductStats{
		ProductID:            strconv.FormatInt(productID, 10),
		Rating:               ratingVal,
		ReviewsCount:         len(reviews),
		Sentiment:            sentimentTotals,
		SentimentPercentages: percentages,
		Marketplaces:         marketplaceStats,
	}, nil
}

// RunFullPipeline executes the end-to-end frontend analyze action.
func (s *PipelineService) RunFullPipeline(ctx context.Context, productName string) (*domain.ProductCard, error) {
	s.logger.Info("running full product analysis pipeline", "name", productName)

	prod, err := s.repo.CreateProduct(ctx, domain.ProductCreate{
		Marketplace: "all",
		Title:       productName,
	})
	if err != nil {
		return nil, fmt.Errorf("create product: %w", err)
	}

	// 1. Collect
	_, colErr := s.CollectReviews(ctx, prod.ID)
	if colErr != nil {
		s.logger.Warn("pipeline: review collection error", "product_id", prod.ID, "error", colErr)
	}

	// 2. Analyze
	_, _, anErr := s.AnalyzeProduct(ctx, prod.ID, false)
	if anErr != nil {
		s.logger.Warn("pipeline: review analysis error", "product_id", prod.ID, "error", anErr)
	}

	// 3. Rate
	_, _ = s.CalculateRating(ctx, prod.ID)

	// 4. Return card
	return s.ComposeProductCard(ctx, prod)
}

func computeReviewsRating(reviews []domain.Review) float64 {
	var ratings []float64
	for _, rev := range reviews {
		if rev.MarketplaceRating != nil {
			ratings = append(ratings, float64(*rev.MarketplaceRating))
		}
	}
	if len(ratings) > 0 {
		sum := 0.0
		for _, v := range ratings {
			sum += v
		}
		return sum / float64(len(ratings))
	}

	var scores []float64
	for _, rev := range reviews {
		if rev.Sentiment != nil {
			switch *rev.Sentiment {
			case "positive":
				scores = append(scores, 5.0)
			case "neutral":
				scores = append(scores, 3.0)
			case "negative":
				scores = append(scores, 1.0)
			}
		}
	}
	if len(scores) == 0 {
		return 0.0
	}
	sum := 0.0
	for _, v := range scores {
		sum += v
	}
	return sum / float64(len(scores))
}

func buildMarketplaceStats(reviews []domain.Review) []domain.MarketplaceStatsEntry {
	grouped := map[string][]domain.Review{
		"Ozon":          {},
		"Wildberries":   {},
		"Яндекс Маркет": {},
	}

	for _, r := range reviews {
		name := normalizeMarketplaceName(r.Source)
		grouped[name] = append(grouped[name], r)
	}

	order := []string{"Ozon", "Wildberries", "Яндекс Маркет"}
	stats := []domain.MarketplaceStatsEntry{}

	for _, name := range order {
		list := grouped[name]
		pos, neu, neg := 0, 0, 0
		for _, r := range list {
			if r.Sentiment != nil {
				switch *r.Sentiment {
				case "positive":
					pos++
				case "neutral":
					neu++
				case "negative":
					neg++
				}
			}
		}

		stats = append(stats, domain.MarketplaceStatsEntry{
			Marketplace:  name,
			ReviewsCount: len(list),
			Rating:       round(computeReviewsRating(list), 2),
			Positive:     pos,
			Neutral:      neu,
			Negative:     neg,
		})
	}

	return stats
}

func normalizeMarketplaceName(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	switch s {
	case "ozon":
		return "Ozon"
	case "wildberries", "wb":
		return "Wildberries"
	case "yandex", "yandex_market", "yandex-market":
		return "Яндекс Маркет"
	}
	return raw
}
