package service

import "testing"

func TestRatingBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		p, n, b                     int
		sentiment, bayesian, rating float64
	}{
		{"single positive", 1, 0, 0, 1, .524, 3.095},
		{"all negative", 0, 0, 100, 0, .083, 1.333},
		{"neutral only", 0, 30, 0, .5, .5, 3},
		{"balanced", 10, 4, 10, .5, .5, 3},
		{"large positive sample", 100000, 0, 0, 1, 1, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := CalculateRating(27, tc.p, tc.n, tc.b)
			if r.ProductID != 27 || r.TotalReviews != tc.p+tc.n+tc.b || r.PositiveCount != tc.p || r.NeutralCount != tc.n || r.NegativeCount != tc.b || r.SentimentScore != tc.sentiment || r.BayesianScore != tc.bayesian || r.FinalRating != tc.rating {
				t.Fatalf("unexpected rating: %+v", r)
			}
		})
	}
}
