package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"go-backend/internal/domain"
)

type BrokerClient interface {
	PublishMLTask(ctx context.Context, req domain.MLTaskRequest) (*domain.MLTaskResponse, error)
	PublishParserTask(ctx context.Context, req domain.ParserTaskRequest) (*domain.ParserTaskResponse, error)
	Close() error
}

type RabbitMQBroker struct {
	conn         *amqp.Connection
	ch           *amqp.Channel
	logger       *slog.Logger
	mlQueue      string
	parserQueue  string
	replyQueue   string
	replies      sync.Map // correlation_id -> chan []byte
	mu           sync.Mutex
	isClosed     bool
	disconnected bool
}

func NewRabbitMQBroker(amqpURL string, logger *slog.Logger) (*RabbitMQBroker, error) {
	if amqpURL == "" {
		return nil, fmt.Errorf("empty AMQP URL")
	}

	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		return nil, fmt.Errorf("dial rabbitmq [%s]: %w", amqpURL, err)
	}

	ch, err := conn.Channel()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("open amqp channel: %w", err)
	}

	mlQueue := "tasks.ml"
	parserQueue := "tasks.parser"

	for _, q := range []string{mlQueue, parserQueue} {
		_, err := ch.QueueDeclare(
			q,     // name
			true,  // durable
			false, // delete when unused
			false, // exclusive
			false, // no-wait
			nil,   // arguments
		)
		if err != nil {
			ch.Close()
			conn.Close()
			return nil, fmt.Errorf("declare queue %s: %w", q, err)
		}
	}

	// Declare an exclusive reply queue for RPC
	replyQ, err := ch.QueueDeclare(
		"",    // random name
		false, // durable
		true,  // auto-delete
		true,  // exclusive
		false, // no-wait
		nil,
	)
	if err != nil {
		ch.Close()
		conn.Close()
		return nil, fmt.Errorf("declare reply queue: %w", err)
	}

	b := &RabbitMQBroker{
		conn:        conn,
		ch:          ch,
		logger:      logger,
		mlQueue:     mlQueue,
		parserQueue: parserQueue,
		replyQueue:  replyQ.Name,
	}

	// Start consumer loop for RPC replies
	msgs, err := ch.Consume(
		replyQ.Name,
		"",    // consumer tag
		true,  // auto-ack
		true,  // exclusive
		false, // no-local
		false, // no-wait
		nil,
	)
	if err != nil {
		b.Close()
		return nil, fmt.Errorf("consume reply queue: %w", err)
	}

	go b.listenReplies(msgs)

	logger.Info("RabbitMQ broker connected successfully", "reply_queue", replyQ.Name)
	return b, nil
}

func (b *RabbitMQBroker) listenReplies(msgs <-chan amqp.Delivery) {
	for d := range msgs {
		corrID := d.CorrelationId
		if chVal, ok := b.replies.Load(corrID); ok {
			replyChan := chVal.(chan []byte)
			replyChan <- d.Body
		}
	}
}

func (b *RabbitMQBroker) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.isClosed = true
	if b.ch != nil {
		_ = b.ch.Close()
	}
	if b.conn != nil {
		_ = b.conn.Close()
	}
	return nil
}

func (b *RabbitMQBroker) PublishMLTask(ctx context.Context, req domain.MLTaskRequest) (*domain.MLTaskResponse, error) {
	if req.TaskID == "" {
		req.TaskID = uuid.New().String()
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal ml task: %w", err)
	}

	replyChan := make(chan []byte, 1)
	b.replies.Store(req.TaskID, replyChan)
	defer b.replies.Delete(req.TaskID)

	b.logger.Info("publishing ML analysis task to queue", "queue", b.mlQueue, "task_id", req.TaskID, "reviews_count", len(req.Reviews))

	err = b.ch.PublishWithContext(
		ctx,
		"",        // exchange
		b.mlQueue, // routing key
		false,     // mandatory
		false,     // immediate
		amqp.Publishing{
			ContentType:   "application/json",
			CorrelationId: req.TaskID,
			ReplyTo:       b.replyQueue,
			Body:          body,
			Timestamp:     time.Now().UTC(),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("publish ml task: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case respBytes := <-replyChan:
		var resp domain.MLTaskResponse
		if err := json.Unmarshal(respBytes, &resp); err != nil {
			return nil, fmt.Errorf("decode ml response: %w", err)
		}
		return &resp, nil
	}
}

func (b *RabbitMQBroker) PublishParserTask(ctx context.Context, req domain.ParserTaskRequest) (*domain.ParserTaskResponse, error) {
	if req.TaskID == "" {
		req.TaskID = uuid.New().String()
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal parser task: %w", err)
	}

	replyChan := make(chan []byte, 1)
	b.replies.Store(req.TaskID, replyChan)
	defer b.replies.Delete(req.TaskID)

	b.logger.Info("publishing scraper task to queue", "queue", b.parserQueue, "task_id", req.TaskID, "marketplace", req.Marketplace, "query", req.Query)

	err = b.ch.PublishWithContext(
		ctx,
		"",            // exchange
		b.parserQueue, // routing key
		false,
		false,
		amqp.Publishing{
			ContentType:   "application/json",
			CorrelationId: req.TaskID,
			ReplyTo:       b.replyQueue,
			Body:          body,
			Timestamp:     time.Now().UTC(),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("publish parser task: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case respBytes := <-replyChan:
		var resp domain.ParserTaskResponse
		if err := json.Unmarshal(respBytes, &resp); err != nil {
			return nil, fmt.Errorf("decode parser response: %w", err)
		}
		return &resp, nil
	}
}

// FallbackBroker is used when RabbitMQ is not available or for tests.
type FallbackBroker struct {
	logger *slog.Logger
}

func NewFallbackBroker(logger *slog.Logger) *FallbackBroker {
	return &FallbackBroker{logger: logger}
}

func (f *FallbackBroker) Close() error {
	return nil
}

func (f *FallbackBroker) PublishMLTask(ctx context.Context, req domain.MLTaskRequest) (*domain.MLTaskResponse, error) {
	f.logger.Warn("[BROKER-FALLBACK] RabbitMQ not connected. Running local heuristic sentiment analyzer fallback", "task_id", req.TaskID, "reviews", len(req.Reviews))

	var results []domain.MLReviewResult
	for _, item := range req.Reviews {
		sentiment, confidence := fallbackHeuristicSentiment(item.Text)
		results = append(results, domain.MLReviewResult{
			ID:         item.ID,
			Sentiment:  sentiment,
			Confidence: confidence,
		})
	}

	return &domain.MLTaskResponse{
		TaskID:  req.TaskID,
		Status:  "success",
		Results: results,
	}, nil
}

func (f *FallbackBroker) PublishParserTask(ctx context.Context, req domain.ParserTaskRequest) (*domain.ParserTaskResponse, error) {
	f.logger.Warn("[BROKER-FALLBACK] Scraper worker queue unavailable. Returning empty result", "marketplace", req.Marketplace, "query", req.Query)
	return &domain.ParserTaskResponse{
		TaskID:  req.TaskID,
		Status:  "skipped",
		Reviews: []domain.NormalizedReview{},
		Error:   "Scraper worker queue unavailable in standalone mode",
	}, nil
}

// fallbackHeuristicSentiment performs transparent sentiment scoring on Russian text when running offline.
func fallbackHeuristicSentiment(text string) (string, float64) {
	lower := strings.ToLower(text)

	positiveKeywords := []string{
		"отличн", "хорош", "супер", "рекомендую", "понравил", "быстро", "качеств",
		"красив", "люблю", "топ", "идеальн", "прекрасн", "восторг", "плюс", "5 звезд",
	}
	negativeKeywords := []string{
		"плохо", "ужасн", "сломал", "брак", "разочарован", "не рекомендую", "дефект",
		"подделка", "не работает", "грязн", "обман", "минус", "отвратительн", "возврат",
	}

	posScore := 0
	for _, kw := range positiveKeywords {
		if strings.Contains(lower, kw) {
			posScore++
		}
	}

	negScore := 0
	for _, kw := range negativeKeywords {
		if strings.Contains(lower, kw) {
			negScore++
		}
	}

	if posScore > negScore {
		conf := 0.75 + float64(posScore)*0.05
		if conf > 0.99 {
			conf = 0.99
		}
		return "positive", conf
	} else if negScore > posScore {
		conf := 0.75 + float64(negScore)*0.05
		if conf > 0.99 {
			conf = 0.99
		}
		return "negative", conf
	}

	return "neutral", 0.65
}
