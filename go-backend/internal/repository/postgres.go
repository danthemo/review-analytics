package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"

	_ "github.com/lib/pq"
	"go-backend/internal/domain"
)

type PostgresRepository struct {
	db     *sql.DB
	logger *slog.Logger
}

func NewPostgresRepository(db *sql.DB, logger *slog.Logger) *PostgresRepository {
	return &PostgresRepository{
		db:     db,
		logger: logger,
	}
}

// InitSchema sets up all required tables, constraints and indexes cleanly in one transaction.
func (r *PostgresRepository) InitSchema(ctx context.Context) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS products (
			id SERIAL PRIMARY KEY,
			marketplace VARCHAR(100) NOT NULL,
			marketplace_product_id VARCHAR(255),
			title VARCHAR(255) NOT NULL,
			url TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);`,
		`CREATE TABLE IF NOT EXISTS reviews (
			id SERIAL PRIMARY KEY,
			product_id INTEGER NOT NULL REFERENCES products(id) ON DELETE CASCADE,
			marketplace_review_id VARCHAR(255),
			dedupe_key VARCHAR(64) NOT NULL,
			text TEXT NOT NULL,
			author VARCHAR(255),
			source VARCHAR(100) NOT NULL,
			marketplace_rating INTEGER,
			published_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CONSTRAINT uq_reviews_product_dedupe_key UNIQUE (product_id, dedupe_key)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_reviews_product_id ON reviews(product_id);`,
		`CREATE INDEX IF NOT EXISTS idx_reviews_source ON reviews(source);`,
		`CREATE TABLE IF NOT EXISTS review_analysis (
			id SERIAL PRIMARY KEY,
			review_id INTEGER UNIQUE NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
			sentiment VARCHAR(20) NOT NULL,
			confidence DOUBLE PRECISION NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_review_analysis_sentiment ON review_analysis(sentiment);`,
		`CREATE TABLE IF NOT EXISTS ratings (
			id SERIAL PRIMARY KEY,
			product_id INTEGER UNIQUE NOT NULL REFERENCES products(id) ON DELETE CASCADE,
			positive_count INTEGER NOT NULL DEFAULT 0,
			neutral_count INTEGER NOT NULL DEFAULT 0,
			negative_count INTEGER NOT NULL DEFAULT 0,
			total_reviews INTEGER NOT NULL DEFAULT 0,
			sentiment_score NUMERIC(10,3) NOT NULL,
			bayesian_score NUMERIC(10,3) NOT NULL,
			final_rating NUMERIC(10,3) NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);`,
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema tx: %w", err)
	}
	defer tx.Rollback()

	for _, q := range queries {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("exec schema query [%s]: %w", q, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema tx: %w", err)
	}

	r.logger.Info("PostgreSQL database schema initialized successfully")
	return nil
}

// CreateProduct inserts a new product.
func (r *PostgresRepository) CreateProduct(ctx context.Context, p domain.ProductCreate) (*domain.Product, error) {
	query := `
		INSERT INTO products (marketplace, marketplace_product_id, title, url, created_at, updated_at)
		VALUES ($1, $2, $3, $4, NOW(), NOW())
		RETURNING id, marketplace, marketplace_product_id, title, url, created_at, updated_at
	`
	var prod domain.Product
	err := r.db.QueryRowContext(ctx, query, p.Marketplace, p.MarketplaceProductID, p.Title, p.URL).
		Scan(&prod.ID, &prod.Marketplace, &prod.MarketplaceProductID, &prod.Title, &prod.URL, &prod.CreatedAt, &prod.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("insert product: %w", err)
	}
	return &prod, nil
}

// GetProduct retrieves a product by its ID.
func (r *PostgresRepository) GetProduct(ctx context.Context, id int64) (*domain.Product, error) {
	query := `
		SELECT id, marketplace, marketplace_product_id, title, url, created_at, updated_at
		FROM products
		WHERE id = $1
	`
	var prod domain.Product
	err := r.db.QueryRowContext(ctx, query, id).
		Scan(&prod.ID, &prod.Marketplace, &prod.MarketplaceProductID, &prod.Title, &prod.URL, &prod.CreatedAt, &prod.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query product: %w", err)
	}
	return &prod, nil
}

// ListProducts returns all products ordered by id descending.
func (r *PostgresRepository) ListProducts(ctx context.Context) ([]domain.Product, error) {
	query := `
		SELECT id, marketplace, marketplace_product_id, title, url, created_at, updated_at
		FROM products
		ORDER BY id DESC
	`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query products list: %w", err)
	}
	defer rows.Close()

	var products []domain.Product
	for rows.Next() {
		var p domain.Product
		if err := rows.Scan(&p.ID, &p.Marketplace, &p.MarketplaceProductID, &p.Title, &p.URL, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan product: %w", err)
		}
		products = append(products, p)
	}
	return products, rows.Err()
}

// DeleteProduct removes a product (cascades to reviews, analysis, rating).
func (r *PostgresRepository) DeleteProduct(ctx context.Context, id int64) error {
	query := `DELETE FROM products WHERE id = $1`
	res, err := r.db.ExecContext(ctx, query, id)
	if err != nil {
		return fmt.Errorf("delete product: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// MakeDedupeKey computes unique hash for a review within a product.
func MakeDedupeKey(productID int64, marketplaceReviewID *string, text string) string {
	var raw string
	if marketplaceReviewID != nil && strings.TrimSpace(*marketplaceReviewID) != "" {
		raw = strings.TrimSpace(*marketplaceReviewID)
	} else {
		h := sha256.Sum256([]byte(strings.TrimSpace(text)))
		raw = hex.EncodeToString(h[:])
	}
	combined := fmt.Sprintf("%d:%s", productID, raw)
	h := sha256.Sum256([]byte(combined))
	return hex.EncodeToString(h[:])
}

// SaveReviewsBulk saves normalized reviews ignoring duplicates.
func (r *PostgresRepository) SaveReviewsBulk(ctx context.Context, productID int64, reviews []domain.NormalizedReview) (int, int, error) {
	if len(reviews) == 0 {
		return 0, 0, nil
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("begin reviews tx: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO reviews (product_id, marketplace_review_id, dedupe_key, text, author, source, marketplace_rating, published_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
		ON CONFLICT (product_id, dedupe_key) DO NOTHING
	`)
	if err != nil {
		return 0, 0, fmt.Errorf("prepare review insert: %w", err)
	}
	defer stmt.Close()

	inserted := 0
	for _, rev := range reviews {
		cleanText := strings.TrimSpace(rev.Text)
		if cleanText == "" {
			continue
		}
		dedupeKey := MakeDedupeKey(productID, rev.MarketplaceReviewID, cleanText)

		res, err := stmt.ExecContext(ctx, productID, rev.MarketplaceReviewID, dedupeKey, cleanText, rev.Author, rev.Source, rev.MarketplaceRating, rev.PublishedAt)
		if err != nil {
			return inserted, 0, fmt.Errorf("exec review insert: %w", err)
		}
		aff, _ := res.RowsAffected()
		if aff > 0 {
			inserted++
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("commit reviews tx: %w", err)
	}

	skipped := len(reviews) - inserted
	return inserted, skipped, nil
}

// GetProductReviews returns all reviews for a product joined with their analysis.
func (r *PostgresRepository) GetProductReviews(ctx context.Context, productID int64) ([]domain.Review, error) {
	query := `
		SELECT r.id, r.product_id, r.marketplace_review_id, r.dedupe_key, r.text, r.author, r.source,
		       r.marketplace_rating, r.published_at, r.created_at, ra.sentiment, ra.confidence
		FROM reviews r
		LEFT JOIN review_analysis ra ON r.id = ra.review_id
		WHERE r.product_id = $1
		ORDER BY r.id ASC
	`
	rows, err := r.db.QueryContext(ctx, query, productID)
	if err != nil {
		return nil, fmt.Errorf("query product reviews: %w", err)
	}
	defer rows.Close()

	var reviews []domain.Review
	for rows.Next() {
		var rev domain.Review
		var sentiment sql.NullString
		var confidence sql.NullFloat64
		if err := rows.Scan(
			&rev.ID, &rev.ProductID, &rev.MarketplaceReviewID, &rev.DedupeKey, &rev.Text,
			&rev.Author, &rev.Source, &rev.MarketplaceRating, &rev.PublishedAt, &rev.CreatedAt,
			&sentiment, &confidence,
		); err != nil {
			return nil, fmt.Errorf("scan review: %w", err)
		}
		if sentiment.Valid {
			rev.Sentiment = &sentiment.String
		}
		if confidence.Valid {
			rev.Confidence = &confidence.Float64
		}
		reviews = append(reviews, rev)
	}
	return reviews, rows.Err()
}

// GetUnanalyzedReviews returns reviews that do not have an entry in review_analysis.
func (r *PostgresRepository) GetUnanalyzedReviews(ctx context.Context, productID int64) ([]domain.MLReviewItem, error) {
	query := `
		SELECT r.id, r.text
		FROM reviews r
		LEFT JOIN review_analysis ra ON r.id = ra.review_id
		WHERE r.product_id = $1 AND ra.id IS NULL
		ORDER BY r.id ASC
	`
	rows, err := r.db.QueryContext(ctx, query, productID)
	if err != nil {
		return nil, fmt.Errorf("query unanalyzed reviews: %w", err)
	}
	defer rows.Close()

	var items []domain.MLReviewItem
	for rows.Next() {
		var item domain.MLReviewItem
		if err := rows.Scan(&item.ID, &item.Text); err != nil {
			return nil, fmt.Errorf("scan unanalyzed review: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// GetAllReviewItems returns all reviews as ML items (for force analysis).
func (r *PostgresRepository) GetAllReviewItems(ctx context.Context, productID int64) ([]domain.MLReviewItem, error) {
	query := `
		SELECT r.id, r.text
		FROM reviews r
		WHERE r.product_id = $1
		ORDER BY r.id ASC
	`
	rows, err := r.db.QueryContext(ctx, query, productID)
	if err != nil {
		return nil, fmt.Errorf("query all review items: %w", err)
	}
	defer rows.Close()

	var items []domain.MLReviewItem
	for rows.Next() {
		var item domain.MLReviewItem
		if err := rows.Scan(&item.ID, &item.Text); err != nil {
			return nil, fmt.Errorf("scan review item: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// UpsertAnalysis saves sentiment classification result for a review.
func (r *PostgresRepository) UpsertAnalysis(ctx context.Context, reviewID int64, sentiment string, confidence float64) error {
	query := `
		INSERT INTO review_analysis (review_id, sentiment, confidence, created_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (review_id) DO UPDATE
		SET sentiment = EXCLUDED.sentiment,
		    confidence = EXCLUDED.confidence,
		    created_at = NOW()
	`
	_, err := r.db.ExecContext(ctx, query, reviewID, sentiment, confidence)
	if err != nil {
		return fmt.Errorf("upsert review_analysis: %w", err)
	}
	return nil
}

// GetSentimentCounts aggregates sentiment classes from review_analysis for a product.
func (r *PostgresRepository) GetSentimentCounts(ctx context.Context, productID int64) (int, int, int, int, error) {
	query := `
		SELECT
			COALESCE(COUNT(*) FILTER (WHERE ra.sentiment = 'positive'), 0) AS positive,
			COALESCE(COUNT(*) FILTER (WHERE ra.sentiment = 'neutral'), 0) AS neutral,
			COALESCE(COUNT(*) FILTER (WHERE ra.sentiment = 'negative'), 0) AS negative,
			COUNT(ra.id) AS total
		FROM reviews r
		JOIN review_analysis ra ON r.id = ra.review_id
		WHERE r.product_id = $1
	`
	var pos, neu, neg, tot int
	err := r.db.QueryRowContext(ctx, query, productID).Scan(&pos, &neu, &neg, &tot)
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("query sentiment counts: %w", err)
	}
	return pos, neu, neg, tot, nil
}

// UpsertRating saves or updates the aggregated rating in ratings table.
func (r *PostgresRepository) UpsertRating(ctx context.Context, rating *domain.Rating) error {
	query := `
		INSERT INTO ratings (product_id, positive_count, neutral_count, negative_count, total_reviews, sentiment_score, bayesian_score, final_rating, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
		ON CONFLICT (product_id) DO UPDATE
		SET positive_count = EXCLUDED.positive_count,
		    neutral_count = EXCLUDED.neutral_count,
		    negative_count = EXCLUDED.negative_count,
		    total_reviews = EXCLUDED.total_reviews,
		    sentiment_score = EXCLUDED.sentiment_score,
		    bayesian_score = EXCLUDED.bayesian_score,
		    final_rating = EXCLUDED.final_rating,
		    updated_at = NOW()
		RETURNING created_at, updated_at
	`
	err := r.db.QueryRowContext(ctx, query,
		rating.ProductID, rating.PositiveCount, rating.NeutralCount, rating.NegativeCount,
		rating.TotalReviews, rating.SentimentScore, rating.BayesianScore, rating.FinalRating,
	).Scan(&rating.CreatedAt, &rating.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert rating: %w", err)
	}
	return nil
}

// GetRating retrieves rating for a product.
func (r *PostgresRepository) GetRating(ctx context.Context, productID int64) (*domain.Rating, error) {
	query := `
		SELECT product_id, positive_count, neutral_count, negative_count, total_reviews,
		       sentiment_score, bayesian_score, final_rating, created_at, updated_at
		FROM ratings
		WHERE product_id = $1
	`
	var rt domain.Rating
	err := r.db.QueryRowContext(ctx, query, productID).Scan(
		&rt.ProductID, &rt.PositiveCount, &rt.NeutralCount, &rt.NegativeCount,
		&rt.TotalReviews, &rt.SentimentScore, &rt.BayesianScore, &rt.FinalRating,
		&rt.CreatedAt, &rt.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get rating: %w", err)
	}
	return &rt, nil
}
