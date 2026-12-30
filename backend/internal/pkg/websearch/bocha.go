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
	bochaSearchEndpoint = "https://api.bochaai.com/v1/web-search"
	bochaProviderName   = ProviderTypeBocha
)

var defaultBochaEndpoint = bochaSearchEndpoint

// BochaProvider implements web search via the Bocha AI Web Search API.
type BochaProvider struct {
	apiKey     string
	endpoint   string
	httpClient *http.Client
}

// NewBochaProvider creates a Bocha AI Search provider.
// The caller is responsible for configuring the http.Client with proxy/timeouts.
func NewBochaProvider(apiKey string, httpClient *http.Client) *BochaProvider {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &BochaProvider{
		apiKey:     apiKey,
		endpoint:   defaultBochaEndpoint,
		httpClient: httpClient,
	}
}

func (b *BochaProvider) Name() string { return bochaProviderName }

func (b *BochaProvider) Search(ctx context.Context, req SearchRequest) (*SearchResponse, error) {
	maxResults := req.MaxResults
	if maxResults <= 0 {
		maxResults = defaultMaxResults
	}

	payload := bochaRequest{
		Query:   req.Query,
		Summary: true,
		Count:   maxResults,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("bocha: encode request: %w", err)
	}

	endpoint := b.endpoint
	if endpoint == "" {
		endpoint = bochaSearchEndpoint
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("bocha: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+b.apiKey)

	resp, err := b.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("bocha: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("bocha: read body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bocha: status %d: %s", resp.StatusCode, truncateBody(body))
	}

	var raw bochaResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("bocha: decode response: %w", err)
	}

	pages := raw.Data.WebPages.Value
	if len(pages) == 0 {
		pages = raw.WebPages.Value
	}
	results := make([]SearchResult, 0, len(pages))
	for _, item := range pages {
		snippet := strings.TrimSpace(item.Summary)
		if snippet == "" {
			snippet = strings.TrimSpace(item.Snippet)
		}
		results = append(results, SearchResult{
			URL:     strings.TrimSpace(item.URL),
			Title:   strings.TrimSpace(item.Name),
			Snippet: snippet,
			PageAge: strings.TrimSpace(item.DatePublished),
		})
	}
	return &SearchResponse{Results: results, Query: req.Query}, nil
}

type bochaRequest struct {
	Query   string `json:"query"`
	Summary bool   `json:"summary"`
	Count   int    `json:"count"`
}

type bochaWebPage struct {
	Name          string `json:"name"`
	URL           string `json:"url"`
	Snippet       string `json:"snippet"`
	Summary       string `json:"summary"`
	DatePublished string `json:"datePublished"`
}

type bochaWebPages struct {
	Value []bochaWebPage `json:"value"`
}

type bochaResponse struct {
	Data struct {
		WebPages bochaWebPages `json:"webPages"`
	} `json:"data"`
	WebPages bochaWebPages `json:"webPages"`
}
