package websearch

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	freeWebDefaultBingBaseURL = "https://www.bing.com"
	freeWebDefaultDDGLiteURL  = "https://lite.duckduckgo.com/lite/"
	freeWebBrowserUserAgent   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	reHTMLTag     = regexp.MustCompile(`<[^>]+>`)
	reDDGLink     = regexp.MustCompile(`(?is)<a[^>]*href=["']([^"']+)["'][^>]*class=["'][^"']*result-link[^"']*["'][^>]*>(.*?)</a>`)
	reDDGSnippet  = regexp.MustCompile(`(?is)<td[^>]*class=["'][^"']*result-snippet[^"']*["'][^>]*>(.*?)</td>`)
	reMultiSpaces = regexp.MustCompile(`\s+`)
)

// FreeWebProvider implements keyless live internet search using Bing RSS primary
// with automatic failover to DuckDuckGo Lite HTML.
type FreeWebProvider struct {
	baseURL    string
	ddgURL     string
	httpClient *http.Client
}

// NewFreeWebProvider creates a zero-key live web search provider.
func NewFreeWebProvider(baseURL string, httpClient *http.Client) *FreeWebProvider {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	ddgURL := freeWebDefaultDDGLiteURL
	if trimmed != "" && strings.Contains(strings.ToLower(trimmed), "duckduckgo.com") {
		if strings.HasSuffix(trimmed, "/lite") {
			ddgURL = trimmed + "/"
		} else if !strings.Contains(trimmed, "/lite") {
			ddgURL = trimmed + "/lite/"
		} else {
			ddgURL = trimmed
		}
	}
	return &FreeWebProvider{
		baseURL:    trimmed,
		ddgURL:     ddgURL,
		httpClient: httpClient,
	}
}

func (f *FreeWebProvider) Name() string { return ProviderTypeDuckDuckGo }

func (f *FreeWebProvider) Search(ctx context.Context, req SearchRequest) (*SearchResponse, error) {
	maxResults := req.MaxResults
	if maxResults <= 0 {
		maxResults = defaultMaxResults
	}
	if maxResults > 20 {
		maxResults = 20
	}

	if strings.Contains(strings.ToLower(f.baseURL), "duckduckgo.com") {
		results, err := f.searchDuckDuckGoLite(ctx, req.Query, maxResults)
		if err != nil {
			return nil, err
		}
		return &SearchResponse{Results: results, Query: req.Query}, nil
	}

	bingResults, bingErr := f.searchBingRSS(ctx, req.Query, maxResults)
	if bingErr == nil && len(bingResults) > 0 {
		return &SearchResponse{Results: bingResults, Query: req.Query}, nil
	}

	ddgResults, ddgErr := f.searchDuckDuckGoLite(ctx, req.Query, maxResults)
	if ddgErr == nil && len(ddgResults) > 0 {
		return &SearchResponse{Results: ddgResults, Query: req.Query}, nil
	}
	if bingErr != nil && ddgErr != nil {
		return nil, fmt.Errorf("duckduckgo: bing rss (%v) and ddg lite (%v) failed", bingErr, ddgErr)
	}
	if bingErr != nil {
		return nil, fmt.Errorf("duckduckgo: bing rss failed: %w", bingErr)
	}
	if ddgErr != nil {
		return nil, fmt.Errorf("duckduckgo: ddg lite failed: %w", ddgErr)
	}
	return &SearchResponse{Results: nil, Query: req.Query}, nil
}

func (f *FreeWebProvider) searchBingRSS(ctx context.Context, query string, maxResults int) ([]SearchResult, error) {
	base := f.baseURL
	if base == "" {
		base = freeWebDefaultBingBaseURL
	}
	endpoint := base + "/search?q=" + url.QueryEscape(query) + "&format=rss"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("bing rss build request: %w", err)
	}
	httpReq.Header.Set("User-Agent", freeWebBrowserUserAgent)
	httpReq.Header.Set("Accept", "application/rss+xml, application/xml, text/xml, */*")

	resp, err := f.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("bing rss request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("bing rss read body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bing rss status %d", resp.StatusCode)
	}

	var rss struct {
		Channel struct {
			Items []struct {
				Title       string `xml:"title"`
				Link        string `xml:"link"`
				Description string `xml:"description"`
				PubDate     string `xml:"pubDate"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(body, &rss); err != nil {
		return nil, fmt.Errorf("bing rss decode xml: %w", err)
	}
	out := make([]SearchResult, 0, min(len(rss.Channel.Items), maxResults))
	for _, item := range rss.Channel.Items {
		if len(out) >= maxResults {
			break
		}
		link := strings.TrimSpace(item.Link)
		title := cleanFreeWebText(item.Title)
		if link == "" && title == "" {
			continue
		}
		out = append(out, SearchResult{
			URL:     link,
			Title:   title,
			Snippet: cleanFreeWebText(item.Description),
			PageAge: strings.TrimSpace(item.PubDate),
		})
	}
	return out, nil
}

func (f *FreeWebProvider) searchDuckDuckGoLite(ctx context.Context, query string, maxResults int) ([]SearchResult, error) {
	form := url.Values{}
	form.Set("q", query)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, f.ddgURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("ddg lite build request: %w", err)
	}
	httpReq.Header.Set("User-Agent", freeWebBrowserUserAgent)
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "text/html")

	resp, err := f.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("ddg lite request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("ddg lite read body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ddg lite status %d", resp.StatusCode)
	}

	page := string(body)
	links := reDDGLink.FindAllStringSubmatch(page, -1)
	snippets := reDDGSnippet.FindAllStringSubmatch(page, -1)
	out := make([]SearchResult, 0, min(len(links), maxResults))
	for i, match := range links {
		if len(out) >= maxResults {
			break
		}
		rawHref := html.UnescapeString(strings.TrimSpace(match[1]))
		finalURL := unwrapDDGRedirect(rawHref)
		title := cleanFreeWebText(match[2])
		if finalURL == "" && title == "" {
			continue
		}
		snippet := ""
		if i < len(snippets) {
			snippet = cleanFreeWebText(snippets[i][1])
		}
		out = append(out, SearchResult{
			URL:     finalURL,
			Title:   title,
			Snippet: snippet,
		})
	}
	return out, nil
}

func unwrapDDGRedirect(raw string) string {
	target := raw
	if strings.HasPrefix(target, "//") {
		target = "https:" + target
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return raw
	}
	if uddg := parsed.Query().Get("uddg"); uddg != "" {
		return uddg
	}
	return target
}

func cleanFreeWebText(raw string) string {
	stripped := reHTMLTag.ReplaceAllString(raw, " ")
	unescaped := html.UnescapeString(stripped)
	return strings.TrimSpace(reMultiSpaces.ReplaceAllString(unescaped, " "))
}
