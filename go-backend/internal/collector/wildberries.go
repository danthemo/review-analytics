package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go-backend/internal/domain"
)

type WildberriesCollector struct {
	client *http.Client
	logger *slog.Logger
}

func NewWildberriesCollector(client *http.Client, logger *slog.Logger) *WildberriesCollector {
	return &WildberriesCollector{
		client: client,
		logger: logger,
	}
}

func (c *WildberriesCollector) Collect(ctx context.Context, query string, marketplaceProductID *string) ([]domain.NormalizedReview, error) {
	var root int64
	var err error

	if marketplaceProductID != nil && strings.TrimSpace(*marketplaceProductID) != "" {
		root, err = strconv.ParseInt(strings.TrimSpace(*marketplaceProductID), 10, 64)
	}

	if err != nil || root == 0 {
		cleanQuery := strings.TrimSpace(query)
		if cleanQuery == "" {
			return nil, fmt.Errorf("wildberries collection requires a query or valid marketplace_product_id")
		}
		c.logger.Info("resolving Wildberries product root from query", "query", cleanQuery)
		root, err = c.resolveWBRoot(ctx, cleanQuery)
		if err != nil {
			return nil, fmt.Errorf("resolve WB product root: %w", err)
		}
	}

	feedbacksURL := fmt.Sprintf("https://feedbacks1.wb.ru/feedbacks/v2/%d", root)
	c.logger.Info("fetching Wildberries reviews", "root_id", root, "url", feedbacksURL)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, feedbacksURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create feedbacks request: %w", err)
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	httpReq.Header.Set("Accept", "application/json, text/plain, */*")
	httpReq.Header.Set("Referer", "https://www.wildberries.ru/")

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("execute feedbacks request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("feedbacks endpoint returned status %d", resp.StatusCode)
	}

	var payload struct {
		Data struct {
			Feedbacks []map[string]interface{} `json:"feedbacks"`
		} `json:"data"`
		Feedbacks []map[string]interface{} `json:"feedbacks"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode feedbacks response: %w", err)
	}

	items := payload.Data.Feedbacks
	if len(items) == 0 {
		items = payload.Feedbacks
	}

	var reviews []domain.NormalizedReview
	for _, item := range items {
		text, ok := item["text"].(string)
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}

		var authorStr *string
		if userName, ok := item["userName"].(string); ok && userName != "" {
			authorStr = &userName
		} else if author, ok := item["author"].(string); ok && author != "" {
			authorStr = &author
		} else if wbDetails, ok := item["wbUserDetails"].(map[string]interface{}); ok {
			if name, ok := wbDetails["name"].(string); ok && name != "" {
				authorStr = &name
			}
		}

		var reviewIDStr *string
		if idVal := item["id"]; idVal != nil {
			switch v := idVal.(type) {
			case string:
				reviewIDStr = &v
			case float64:
				s := strconv.FormatInt(int64(v), 10)
				reviewIDStr = &s
			}
		}

		var rating *int
		for _, key := range []string{"productValuation", "productRating", "valuation"} {
			if rVal, ok := item[key].(float64); ok {
				val := int(rVal)
				rating = &val
				break
			}
		}

		var published *time.Time
		for _, key := range []string{"createdDate", "createdAt", "publishedAt"} {
			if pVal, ok := item[key].(string); ok && pVal != "" {
				if t, err := time.Parse(time.RFC3339, strings.Replace(pVal, "Z", "+00:00", 1)); err == nil {
					published = &t
					break
				}
			}
		}

		reviews = append(reviews, domain.NormalizedReview{
			MarketplaceReviewID: reviewIDStr,
			Text:                strings.TrimSpace(text),
			Author:              authorStr,
			Source:              "wildberries",
			MarketplaceRating:   rating,
			PublishedAt:         published,
		})
	}

	c.logger.Info("Wildberries collection finished", "collected", len(reviews), "root_id", root)
	return reviews, nil
}

func (c *WildberriesCollector) resolveWBRoot(ctx context.Context, query string) (int64, error) {
	searchURL, err := url.Parse("https://u-search.wb.ru/exactmatch/ru/common/v18/search")
	if err != nil {
		return 0, err
	}

	params := url.Values{}
	params.Set("ab_testid", "catboost_exp_2")
	params.Set("appType", "1")
	params.Set("curr", "rub")
	params.Set("dest", "1259570983")
	params.Set("hide_vflags", "4294967296")
	params.Set("inheritFilters", "false")
	params.Set("lang", "ru")
	params.Set("locale", "ru")
	params.Set("resultset", "catalog")
	params.Set("sort", "popular")
	params.Set("spp", "30")
	params.Set("suppressSpellcheck", "false")
	params.Set("query", query)
	searchURL.RawQuery = params.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, searchURL.String(), nil)
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	httpReq.Header.Set("Accept", "application/json, text/plain, */*")
	httpReq.Header.Set("Referer", "https://www.wildberries.ru/")

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return 0, fmt.Errorf("search request error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("search returned status %d", resp.StatusCode)
	}

	var payload struct {
		Data struct {
			Products []struct {
				ID   int64 `json:"id"`
				Root int64 `json:"root"`
			} `json:"products"`
		} `json:"data"`
		Products []struct {
			ID   int64 `json:"id"`
			Root int64 `json:"root"`
		} `json:"products"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return 0, fmt.Errorf("decode search response: %w", err)
	}

	products := payload.Data.Products
	if len(products) == 0 {
		products = payload.Products
	}
	if len(products) == 0 {
		return 0, fmt.Errorf("no products found for WB query '%s'", query)
	}

	root := products[0].Root
	if root == 0 {
		root = products[0].ID
	}
	return root, nil
}
