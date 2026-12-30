package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	deepseekDefaultBaseURL = "https://api.deepseek.com"
	deepseekProviderName   = ProviderTypeDeepSeek
	deepseekMaxResults     = 50
)

// DeepSeekProvider implements web search via DeepSeek's official standalone Search API
// (POST /v1/tools/search) with a compatibility fallback to /v1/chat/completions when an
// endpoint/relay returns HTTP 404 or 405.
type DeepSeekProvider struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

// NewDeepSeekProvider creates a DeepSeek Search provider.
// The caller is responsible for configuring the http.Client with proxy/timeouts.
func NewDeepSeekProvider(apiKey, baseURL string, httpClient *http.Client) *DeepSeekProvider {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &DeepSeekProvider{
		apiKey:     strings.TrimSpace(apiKey),
		baseURL:    normalizeDeepSeekBaseURL(baseURL),
		httpClient: httpClient,
	}
}

func normalizeDeepSeekBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return deepseekDefaultBaseURL
	}
	trimmed = strings.TrimSuffix(trimmed, "/v1")
	return strings.TrimRight(trimmed, "/")
}

func (d *DeepSeekProvider) Name() string { return deepseekProviderName }

func (d *DeepSeekProvider) Search(ctx context.Context, req SearchRequest) (*SearchResponse, error) {
	maxResults := req.MaxResults
	if maxResults <= 0 {
		maxResults = defaultMaxResults
	}
	if maxResults > deepseekMaxResults {
		maxResults = deepseekMaxResults
	}
	base := d.baseURL
	if base == "" {
		base = deepseekDefaultBaseURL
	}

	payload := deepseekSearchRequest{
		Type:  "text",
		Query: req.Query,
		Count: maxResults,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("deepseek: encode request: %w", err)
	}

	endpoint := base + "/v1/tools/search"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("deepseek: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+d.apiKey)

	resp, err := d.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("deepseek: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("deepseek: read body: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return d.searchViaChatFallback(ctx, base, req.Query, maxResults)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("deepseek: status %d: %s", resp.StatusCode, truncateBody(body))
	}

	results, err := parseDeepSeekSearchResponse(body, maxResults)
	if err != nil {
		return nil, err
	}
	return &SearchResponse{Results: results, Query: req.Query}, nil
}

func (d *DeepSeekProvider) searchViaChatFallback(ctx context.Context, base, query string, maxResults int) (*SearchResponse, error) {
	prompt := fmt.Sprintf(
		"请针对以下查询返回最多 %d 条真实可核验的网页来源，只输出 JSON 数组 [{\"title\":\"...\",\"url\":\"https://...\",\"snippet\":\"...\",\"page_age\":\"...\"}]：\n%s",
		maxResults, query,
	)
	chatPayload := map[string]any{
		"model":       "deepseek-flash",
		"stream":      false,
		"temperature": 0.1,
		"tools": []map[string]any{
			{"type": "deepseek_web_search"},
		},
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
	}
	encoded, err := json.Marshal(chatPayload)
	if err != nil {
		return nil, fmt.Errorf("deepseek: encode chat fallback: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("deepseek: build chat fallback: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+d.apiKey)

	resp, err := d.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("deepseek: chat fallback failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("deepseek: read chat fallback body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("deepseek: chat fallback status %d: %s", resp.StatusCode, truncateBody(body))
	}
	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &chatResp); err != nil {
		return nil, fmt.Errorf("deepseek: decode chat fallback: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		return nil, fmt.Errorf("deepseek: chat fallback returned no choices")
	}
	rawJSON := extractJSONArray(chatResp.Choices[0].Message.Content)
	if len(rawJSON) == 0 {
		return nil, fmt.Errorf("deepseek: chat fallback did not return a JSON array")
	}
	var parsed []SearchResult
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		return nil, fmt.Errorf("deepseek: decode chat fallback results: %w", err)
	}
	out := make([]SearchResult, 0, min(len(parsed), maxResults))
	for _, it := range parsed {
		if len(out) >= maxResults {
			break
		}
		it.Title = strings.TrimSpace(it.Title)
		it.URL = strings.TrimSpace(it.URL)
		it.Snippet = strings.TrimSpace(it.Snippet)
		it.PageAge = strings.TrimSpace(it.PageAge)
		if it.Title == "" && it.URL == "" {
			continue
		}
		out = append(out, it)
	}
	return &SearchResponse{Results: out, Query: query}, nil
}

func parseDeepSeekSearchResponse(body []byte, maxResults int) ([]SearchResult, error) {
	var raw deepseekSearchResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("deepseek: decode response: %w", err)
	}
	items := raw.Results
	if len(items) == 0 {
		items = raw.Data
	}
	if len(items) == 0 {
		items = raw.Items
	}
	results := make([]SearchResult, 0, min(len(items), maxResults))
	for _, item := range items {
		if len(results) >= maxResults {
			break
		}
		title := firstNonEmptyString(item.Title, item.Name)
		url := strings.TrimSpace(item.URL)
		if title == "" && url == "" {
			continue
		}
		snippet := firstNonEmptyString(item.Summary, item.ContentSummary, item.Snippet, item.Content)
		pageAge := firstNonEmptyString(item.Date, item.PublishedAt, item.PageAge)
		results = append(results, SearchResult{
			URL:     url,
			Title:   title,
			Snippet: snippet,
			PageAge: pageAge,
		})
	}
	return results, nil
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func extractJSONArray(s string) []byte {
	start := strings.IndexByte(s, '[')
	end := strings.LastIndexByte(s, ']')
	if start < 0 || end <= start {
		return nil
	}
	return []byte(s[start : end+1])
}

type deepseekSearchRequest struct {
	Type  string `json:"type"`
	Query string `json:"query"`
	Count int    `json:"count"`
}

type deepseekSearchItem struct {
	Title          string  `json:"title"`
	Name           string  `json:"name"`
	URL            string  `json:"url"`
	Snippet        string  `json:"snippet"`
	Summary        string  `json:"summary"`
	ContentSummary string  `json:"content_summary"`
	Content        string  `json:"content"`
	PublishedAt    string  `json:"published_at"`
	Date           string  `json:"date"`
	PageAge        string  `json:"page_age"`
	RerankScore    float64 `json:"rerank_score"`
	Authority      int     `json:"authority"`
	SiteName       string  `json:"site_name"`
}

type deepseekSearchResponse struct {
	Type    string               `json:"type"`
	Results []deepseekSearchItem `json:"results"`
	Data    []deepseekSearchItem `json:"data"`
	Items   []deepseekSearchItem `json:"items"`
}
