package domain

import (
	"time"
)

// Product represents a product catalog entity.
type Product struct {
	ID                   int64     `json:"id"`
	Marketplace          string    `json:"marketplace"`
	MarketplaceProductID *string   `json:"marketplace_product_id"`
	Title                string    `json:"title"`
	URL                  *string   `json:"url"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// ProductCreate represents the payload to create a new product.
type ProductCreate struct {
	Marketplace          string  `json:"marketplace"`
	Title                string  `json:"title"`
	URL                  *string `json:"url,omitempty"`
	MarketplaceProductID *string `json:"marketplace_product_id,omitempty"`
}

// Review represents a stored review with its optional sentiment analysis.
type Review struct {
	ID                  int64      `json:"id"`
	ProductID           int64      `json:"product_id"`
	MarketplaceReviewID *string    `json:"marketplace_review_id"`
	DedupeKey           string     `json:"dedupe_key"`
	Text                string     `json:"text"`
	Author              *string    `json:"author"`
	Source              string     `json:"source"`
	MarketplaceRating   *int       `json:"marketplace_rating"`
	PublishedAt         *time.Time `json:"published_at"`
	CreatedAt           time.Time  `json:"created_at"`
	Sentiment           *string    `json:"sentiment,omitempty"`
	Confidence          *float64   `json:"confidence,omitempty"`
}

// NormalizedReview represents a review collected from an external marketplace before saving.
type NormalizedReview struct {
	MarketplaceReviewID *string    `json:"marketplace_review_id"`
	Text                string     `json:"text"`
	Author              *string    `json:"author"`
	Source              string     `json:"source"`
	MarketplaceRating   *int       `json:"marketplace_rating"`
	PublishedAt         *time.Time `json:"published_at"`
}

// ReviewAnalysis represents sentiment analysis stored for a review.
type ReviewAnalysis struct {
	ID         int64     `json:"id"`
	ReviewID   int64     `json:"review_id"`
	Sentiment  string    `json:"sentiment"` // "positive", "neutral", "negative"
	Confidence float64   `json:"confidence"`
	CreatedAt  time.Time `json:"created_at"`
}

// Rating represents calculated aggregated ratings for a product.
type Rating struct {
	ProductID      int64     `json:"product_id"`
	PositiveCount  int       `json:"positive_count"`
	NeutralCount   int       `json:"neutral_count"`
	NegativeCount  int       `json:"negative_count"`
	TotalReviews   int       `json:"total_reviews"`
	SentimentScore float64   `json:"sentiment_score"`
	BayesianScore  float64   `json:"bayesian_score"`
	FinalRating    float64   `json:"final_rating"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ProductSummary is the aggregated summary response for a product.
type ProductSummary struct {
	Product      Product            `json:"product"`
	ReviewsCount int                `json:"reviews_count"`
	Sentiment    map[string]int     `json:"sentiment"`
	Rating       RatingSummaryStats `json:"rating"`
}

// RatingSummaryStats contains numeric ratings.
type RatingSummaryStats struct {
	SentimentScore float64 `json:"sentiment_score"`
	BayesianScore  float64 `json:"bayesian_score"`
	FinalRating    float64 `json:"final_rating"`
}

// ProductCard represents the frontend-formatted card view of a product.
type ProductCard struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Rating         float64        `json:"rating"`
	ReviewsCount   int            `json:"reviewsCount"`
	Status         string         `json:"status"` // "pending", "in_progress", "completed"
	LastAnalyzedAt string         `json:"lastAnalyzedAt"`
	Sentiment      map[string]int `json:"sentiment"`
}

// ProductStats represents the frontend detailed statistics for graphs.
type ProductStats struct {
	ProductID            string                  `json:"productId"`
	Rating               float64                 `json:"rating"`
	ReviewsCount         int                     `json:"reviewsCount"`
	Sentiment            map[string]int          `json:"sentiment"`
	SentimentPercentages map[string]float64      `json:"sentimentPercentages"`
	Marketplaces         []MarketplaceStatsEntry `json:"marketplaces"`
}

// MarketplaceStatsEntry represents per-marketplace metrics.
type MarketplaceStatsEntry struct {
	Marketplace  string  `json:"marketplace"`
	ReviewsCount int     `json:"reviewsCount"`
	Rating       float64 `json:"rating"`
	Positive     int     `json:"positive"`
	Neutral      int     `json:"neutral"`
	Negative     int     `json:"negative"`
}

// MLReviewItem is the DTO sent to the ML service.
type MLReviewItem struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

// MLTaskRequest is sent via broker to python-ml.
type MLTaskRequest struct {
	TaskID  string         `json:"task_id"`
	Reviews []MLReviewItem `json:"reviews"`
}

// MLReviewResult is a single result item from python-ml.
type MLReviewResult struct {
	ID         int64   `json:"id"`
	Sentiment  string  `json:"sentiment"`
	Confidence float64 `json:"confidence"`
	Error      string  `json:"error,omitempty"`
}

// MLTaskResponse is received via broker from python-ml.
type MLTaskResponse struct {
	TaskID  string           `json:"task_id"`
	Status  string           `json:"status"`
	Results []MLReviewResult `json:"results"`
	Error   string           `json:"error,omitempty"`
}

// ParserTaskRequest is sent via broker to python-parser.
type ParserTaskRequest struct {
	TaskID      string  `json:"task_id"`
	Marketplace string  `json:"marketplace"`
	Query       string  `json:"query"`
	ProductURL  *string `json:"product_url,omitempty"`
}

// ParserTaskResponse is received via broker from python-parser.
type ParserTaskResponse struct {
	TaskID  string             `json:"task_id"`
	Status  string             `json:"status"`
	Reviews []NormalizedReview `json:"reviews"`
	Error   string             `json:"error,omitempty"`
}
