package service

import (
	"math"
	"go-backend/internal/domain"
)

const (
	DefaultM = 20.0 // Prior weight parameter
	DefaultC = 0.5  // Prior sentiment mean
)

// CalculateRating computes sentiment_score, bayesian_score, and final_rating.
func CalculateRating(productID int64, positive, neutral, negative int) *domain.Rating {
	total := positive + neutral + negative
	if total == 0 {
		return &domain.Rating{
			ProductID:      productID,
			PositiveCount:  0,
			NeutralCount:   0,
			NegativeCount:  0,
			TotalReviews:   0,
			SentimentScore: 0.0,
			BayesianScore:  round(DefaultC, 3),
			FinalRating:    round(1.0+4.0*DefaultC, 3), // 3.0
		}
	}

	sentimentScore := (float64(positive) + 0.5*float64(neutral)) / float64(total)
	t := float64(total)
	bayesianScore := (t/(t+DefaultM))*sentimentScore + (DefaultM/(t+DefaultM))*DefaultC
	finalRating := 1.0 + 4.0*bayesianScore

	return &domain.Rating{
		ProductID:      productID,
		PositiveCount:  positive,
		NeutralCount:   neutral,
		NegativeCount:  negative,
		TotalReviews:   total,
		SentimentScore: round(sentimentScore, 3),
		BayesianScore:  round(bayesianScore, 3),
		FinalRating:    round(finalRating, 3),
	}
}

func round(val float64, precision int) float64 {
	p := math.Pow(10, float64(precision))
	return math.Round(val*p) / p
}
