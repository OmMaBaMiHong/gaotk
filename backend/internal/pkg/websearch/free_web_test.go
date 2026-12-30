package websearch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFreeWebProvider_BingRSS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/search", r.URL.Path)
		require.Equal(t, "rss", r.URL.Query().Get("format"))
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0"><channel><title>Bing</title>
<item>
  <title>DeepSeek &amp; AI</title>
  <link>https://www.deepseek.com/</link>
  <description>&lt;b&gt;Official&lt;/b&gt; DeepSeek API docs</description>
  <pubDate>Wed, 30 Dec 2026 03:08:00 GMT</pubDate>
</item>
<item>
  <title>Second</title>
  <link>https://example.com/2</link>
  <description>Second snippet</description>
</item>
</channel></rss>`))
	}))
	defer srv.Close()

	p := NewFreeWebProvider(srv.URL, srv.Client())
	require.Equal(t, ProviderTypeDuckDuckGo, p.Name())

	resp, err := p.Search(context.Background(), SearchRequest{Query: "DeepSeek", MaxResults: 1})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	require.Equal(t, "DeepSeek & AI", resp.Results[0].Title)
	require.Equal(t, "https://www.deepseek.com/", resp.Results[0].URL)
	require.Equal(t, "Official DeepSeek API docs", resp.Results[0].Snippet)
	require.Equal(t, "Wed, 30 Dec 2026 03:08:00 GMT", resp.Results[0].PageAge)
}

func TestFreeWebProvider_DuckDuckGoLiteFailover(t *testing.T) {
	bingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer bingSrv.Close()

	ddgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, r.ParseForm())
		require.Equal(t, "DeepSeek V4", r.PostFormValue("q"))
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><table>
<tr><td><a rel="nofollow" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fapi-docs.deepseek.com%2Fguides%2Fsearch%2F" class='result-link'>Web Search | DeepSeek API Docs</a></td></tr>
<tr><td class='result-snippet'>Search API returns <b>structured</b> JSON results.</td></tr>
</table></body></html>`))
	}))
	defer ddgSrv.Close()

	p := NewFreeWebProvider(bingSrv.URL, ddgSrv.Client())
	p.ddgURL = ddgSrv.URL + "/lite/"

	resp, err := p.Search(context.Background(), SearchRequest{Query: "DeepSeek V4", MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	require.Equal(t, "Web Search | DeepSeek API Docs", resp.Results[0].Title)
	require.Equal(t, "https://api-docs.deepseek.com/guides/search/", resp.Results[0].URL)
	require.Equal(t, "Search API returns structured JSON results.", resp.Results[0].Snippet)
}
