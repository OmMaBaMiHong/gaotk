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
	googleGeminiDefaultBaseURL = "https://generativelanguage.googleapis.com"
	googleGeminiModelPath      = "/v1beta/models/gemini-2.5-flash:generateContent"
	serperDefaultBaseURL       = "https://google.serper.dev"
)

// GoogleGeminiProvider implements web search via Gemini Grounding with Google Search.
type GoogleGeminiProvider struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

// NewGoogleGeminiProvider creates a Google Gemini Search grounding provider.
func NewGoogleGeminiProvider(apiKey, baseURL string, httpClient *http.Client) *GoogleGeminiProvider {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &GoogleGeminiProvider{
		apiKey:     strings.TrimSpace(apiKey),
		baseURL:    normalizeGoogleGeminiBaseURL(baseURL),
		httpClient: httpClient,
	}
}

func normalizeGoogleGeminiBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return googleGeminiDefaultBaseURL
	}
	trimmed = strings.TrimSuffix(trimmed, "/v1beta")
	return strings.TrimRight(trimmed, "/")
}

func (g *GoogleGeminiProvider) Name() string { return ProviderTypeGoogle }

func (g *GoogleGeminiProvider) Search(ctx context.Context, req SearchRequest) (*SearchResponse, error) {
	maxResults := req.MaxResults
	if maxResults <= 0 {
		maxResults = defaultMaxResults
	}
	if maxResults > 20 {
		maxResults = 20
	}
	base := g.baseURL
	if base == "" {
		base = googleGeminiDefaultBaseURL
	}

	payload := map[string]any{
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": req.Query}},
			},
		},
		"tools": []map[string]any{
			{"google_search": map[string]any{}},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("google: encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+googleGeminiModelPath, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("google: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", g.apiKey)

	resp, err := g.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("google: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("google: read body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("google: status %d: %s", resp.StatusCode, truncateBody(body))
	}

	results, err := parseGoogleGeminiResponse(body, maxResults)
	if err != nil {
		return nil, err
	}
	return &SearchResponse{Results: results, Query: req.Query}, nil
}

func parseGoogleGeminiResponse(body []byte, maxResults int) ([]SearchResult, error) {
	var raw struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			GroundingMetadata struct {
				GroundingChunks []struct {
					Web struct {
						URI   string `json:"uri"`
						Title string `json:"title"`
					} `json:"web"`
				} `json:"groundingChunks"`
				GroundingSupports []struct {
					Segment struct {
						Text string `json:"text"`
					} `json:"segment"`
					GroundingChunkIndices []int `json:"groundingChunkIndices"`
				} `json:"groundingSupports"`
			} `json:"groundingMetadata"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("google: decode response: %w", err)
	}
	if len(raw.Candidates) == 0 {
		return nil, fmt.Errorf("google: empty candidates")
	}
	cand := raw.Candidates[0]
	snippetsByChunk := make(map[int][]string)
	for _, sup := range cand.GroundingMetadata.GroundingSupports {
		seg := strings.TrimSpace(sup.Segment.Text)
		if seg == "" {
			continue
		}
		for _, idx := range sup.GroundingChunkIndices {
			snippetsByChunk[idx] = append(snippetsByChunk[idx], seg)
		}
	}

	fallbackText := ""
	var textParts []string
	for _, p := range cand.Content.Parts {
		if t := strings.TrimSpace(p.Text); t != "" {
			textParts = append(textParts, t)
		}
	}
	if len(textParts) > 0 {
		fallbackText = strings.Join(textParts, " ")
		if r := []rune(fallbackText); len(r) > 260 {
			fallbackText = string(r[:260])
		}
	}

	results := make([]SearchResult, 0, len(cand.GroundingMetadata.GroundingChunks))
	for i, ch := range cand.GroundingMetadata.GroundingChunks {
		if len(results) >= maxResults {
			break
		}
		u := strings.TrimSpace(ch.Web.URI)
		title := strings.TrimSpace(ch.Web.Title)
		if u == "" && title == "" {
			continue
		}
		snippet := strings.Join(snippetsByChunk[i], " ")
		if snippet == "" {
			snippet = fallbackText
		}
		results = append(results, SearchResult{
			URL:     u,
			Title:   title,
			Snippet: snippet,
		})
	}
	return results, nil
}

// SerperProvider implements Google SERP JSON search via Serper.dev (POST /search).
type SerperProvider struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

// NewSerperProvider creates a Serper Google Search provider.
func NewSerperProvider(apiKey, baseURL string, httpClient *http.Client) *SerperProvider {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &SerperProvider{
		apiKey:     strings.TrimSpace(apiKey),
		baseURL:    normalizeSerperBaseURL(baseURL),
		httpClient: httpClient,
	}
}

func normalizeSerperBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return serperDefaultBaseURL
	}
	trimmed = strings.TrimSuffix(trimmed, "/search")
	return strings.TrimRight(trimmed, "/")
}

func (s *SerperProvider) Name() string { return ProviderTypeSerper }

func (s *SerperProvider) Search(ctx context.Context, req SearchRequest) (*SearchResponse, error) {
	maxResults := req.MaxResults
	if maxResults <= 0 {
		maxResults = defaultMaxResults
	}
	if maxResults > 20 {
		maxResults = 20
	}
	base := s.baseURL
	if base == "" {
		base = serperDefaultBaseURL
	}

	payload := map[string]any{
		"q":   req.Query,
		"num": maxResults,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("serper: encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/search", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("serper: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-API-KEY", s.apiKey)

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("serper: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("serper: read body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("serper: status %d: %s", resp.StatusCode, truncateBody(body))
	}

	var raw struct {
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
			Date    string `json:"date"`
		} `json:"organic"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("serper: decode response: %w", err)
	}
	results := make([]SearchResult, 0, min(len(raw.Organic), maxResults))
	for _, it := range raw.Organic {
		if len(results) >= maxResults {
			break
		}
		if strings.TrimSpace(it.Link) == "" && strings.TrimSpace(it.Title) == "" {
			continue
		}
		results = append(results, SearchResult{
			URL:     strings.TrimSpace(it.Link),
			Title:   strings.TrimSpace(it.Title),
			Snippet: strings.TrimSpace(it.Snippet),
			PageAge: strings.TrimSpace(it.Date),
		})
	}
	return &SearchResponse{Results: results, Query: req.Query}, nil
}
