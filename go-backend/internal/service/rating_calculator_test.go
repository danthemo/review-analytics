package service

import (
	"testing"
)

func TestCalculateRatingZeroReviews(t *testing.T) {
	r := CalculateRating(1, 0, 0, 0)
	if r.TotalReviews != 0 {
		t.Fatalf("expected 0 total reviews, got %d", r.TotalReviews)
	}
	if r.FinalRating != 3.0 {
		t.Fatalf("expected 3.0 final rating for 0 reviews, got %f", r.FinalRating)
	}
}

func TestCalculateRatingAllPositive(t *testing.T) {
	// If 100 positive reviews:
	// sentiment = 1.0
	// bayesian = (100/120)*1.0 + (20/120)*0.5 = 0.8333 + 0.0833 = 0.9167
	// rating = 1 + 4*0.9167 = 4.667
	r := CalculateRating(1, 100, 0, 0)
	if r.SentimentScore != 1.0 {
		t.Fatalf("expected 1.0 sentiment score, got %f", r.SentimentScore)
	}
	if r.FinalRating <= 4.0 || r.FinalRating >= 5.0 {
		t.Fatalf("expected rating between 4.0 and 5.0, got %f", r.FinalRating)
	}
}

func TestCalculateRatingMixed(t *testing.T) {
	r := CalculateRating(1, 80, 25, 18)
	if r.TotalReviews != 123 {
		t.Fatalf("expected 123 reviews, got %d", r.TotalReviews)
	}
	if r.SentimentScore < 0.75 || r.SentimentScore > 0.76 {
		t.Fatalf("expected sentiment_score around 0.752, got %f", r.SentimentScore)
	}
	if r.FinalRating < 3.8 || r.FinalRating > 3.9 {
		t.Fatalf("expected final_rating around 3.87, got %f", r.FinalRating)
	}
}
