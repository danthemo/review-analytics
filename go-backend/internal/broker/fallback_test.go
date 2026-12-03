package broker

import (
	"context"
	"go-backend/internal/domain"
	"log/slog"
	"testing"
)

func TestOfflineAnalysis(t *testing.T) {
	b := NewFallbackBroker(slog.Default())
	req := domain.MLTaskRequest{TaskID: "task", Reviews: []domain.MLReviewItem{{ID: 7, Text: "Отлично"}, {ID: 3, Text: "Ужасно"}, {ID: 9, Text: ""}}}
	res, err := b.PublishMLTask(context.Background(), req)
	if err != nil || res == nil || res.TaskID != req.TaskID || res.Status != "success" || len(res.Results) != 3 {
		t.Fatalf("response: %+v, error: %v", res, err)
	}
	for i, want := range []string{"positive", "negative", "neutral"} {
		got := res.Results[i]
		if got.ID != req.Reviews[i].ID || got.Sentiment != want || got.Confidence < 0 || got.Confidence > 1 {
			t.Fatalf("expected %s, got %+v", want, got)
		}
	}
}

func TestOfflineParserReportsSkippedTask(t *testing.T) {
	res, err := NewFallbackBroker(slog.Default()).PublishParserTask(context.Background(), domain.ParserTaskRequest{TaskID: "parser"})
	if err != nil || res == nil || res.TaskID != "parser" || res.Status != "skipped" || res.Error == "" || len(res.Reviews) != 0 {
		t.Fatalf("response: %+v, error: %v", res, err)
	}
}
