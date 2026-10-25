package repository

import (
	"context"
	"go-backend/internal/domain"
)

// Repository aggregates data access interfaces.
type Repository interface {
	// Product operations
	CreateProduct(ctx context.Context, p domain.ProductCreate) (*domain.Product, error)
	GetProduct(ctx context.Context, id int64) (*domain.Product, error)
	ListProducts(ctx context.Context) ([]domain.Product, error)
	DeleteProduct(ctx context.Context, id int64) error

	// Review operations
	SaveReviewsBulk(ctx context.Context, productID int64, reviews []domain.NormalizedReview) (inserted int, skipped int, err error)
	GetProductReviews(ctx context.Context, productID int64) ([]domain.Review, error)
	GetUnanalyzedReviews(ctx context.Context, productID int64) ([]domain.MLReviewItem, error)
	GetAllReviewItems(ctx context.Context, productID int64) ([]domain.MLReviewItem, error)
	UpsertAnalysis(ctx context.Context, reviewID int64, sentiment string, confidence float64) error

	// Rating operations
	UpsertRating(ctx context.Context, rating *domain.Rating) error
	GetRating(ctx context.Context, productID int64) (*domain.Rating, error)
	GetSentimentCounts(ctx context.Context, productID int64) (positive, neutral, negative, total int, err error)
}
