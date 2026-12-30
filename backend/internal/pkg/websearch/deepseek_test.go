package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeepSeekProvider_OfficialSearchAPI(t *testing.T) {
	var gotAuth, gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"type": "text",
			"results": [
				{
					"title": "DeepSeek 官方搜索",
					"url": "https://api-docs.deepseek.com/",
					"summary": "官方长摘要（适合模型阅读）",
					"content_summary": "备用摘要",
					"date": "2026-12-01T08:00:00+08:00",
					"rerank_score": 2.4,
					"authority": 3,
					"site_name": "DeepSeek Docs"
				}
			]
		}`))
	}))
	defer srv.Close()

	// Passing /v1 suffix should still normalize cleanly to /v1/tools/search.
	p := NewDeepSeekProvider("sk-ds-test", srv.URL+"/v1", srv.Client())
	require.Equal(t, ProviderTypeDeepSeek, p.Name())

	resp, err := p.Search(context.Background(), SearchRequest{Query: "DeepSeek Search", MaxResults: 6})
	require.NoError(t, err)
	require.Equal(t, "Bearer sk-ds-test", gotAuth)
	require.Equal(t, "/v1/tools/search", gotPath)
	require.Equal(t, "text", gotBody["type"])
	require.Equal(t, "DeepSeek Search", gotBody["query"])
	require.EqualValues(t, 6, gotBody["count"])
	require.Len(t, resp.Results, 1)
	require.Equal(t, "DeepSeek 官方搜索", resp.Results[0].Title)
	require.Equal(t, "官方长摘要（适合模型阅读）", resp.Results[0].Snippet)
	require.Equal(t, "2026-12-01T08:00:00+08:00", resp.Results[0].PageAge)
}

func TestDeepSeekProvider_FallbackToChatCompletionsOn404(t *testing.T) {
	var paths []string
	var fallbackBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/v1/tools/search" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&fallbackBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\n\"choices\": [{\n\"message\": {\n\"content\": \"```json\\n[{\\\"title\\\":\\\"备用结果\\\",\\\"url\\\":\\\"https://example.com/a\\\",\\\"snippet\\\":\\\"来自chat回退\\\",\\\"page_age\\\":\\\"2026-12-30\\\"}]\\n```\"\n}\n}]\n}"))
	}))
	defer srv.Close()

	p := NewDeepSeekProvider("sk-relay", srv.URL, srv.Client())
	resp, err := p.Search(context.Background(), SearchRequest{Query: "2009年飞信", MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, []string{"/v1/tools/search", "/v1/chat/completions"}, paths)
	require.Equal(t, "deepseek-flash", fallbackBody["model"])
	tools, ok := fallbackBody["tools"].([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	tool0, ok := tools[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "deepseek_web_search", tool0["type"])
	require.Len(t, resp.Results, 1)
	require.Equal(t, "备用结果", resp.Results[0].Title)
	require.Equal(t, "https://example.com/a", resp.Results[0].URL)
}

func TestManagerBuildProvider_DeepSeekAndDisabledFlag(t *testing.T) {
	disabled := false
	enabled := true
	mgr := NewManagerWithDefault([]ProviderConfig{
		{Type: ProviderTypeDeepSeek, APIKey: "k1", Enabled: &enabled},
		{Type: ProviderTypeBocha, APIKey: "k2", Enabled: &disabled},
	}, ProviderTypeDeepSeek, nil)

	built := mgr.buildProvider(ProviderConfig{Type: ProviderTypeDeepSeek, APIKey: "k1"}, http.DefaultClient)
	require.Equal(t, ProviderTypeDeepSeek, built.Name())
	require.True(t, mgr.isProviderAvailable(ProviderConfig{Type: ProviderTypeDeepSeek, APIKey: "k1", Enabled: &enabled}))
	require.False(t, mgr.isProviderAvailable(ProviderConfig{Type: ProviderTypeBocha, APIKey: "k2", Enabled: &disabled}))
}
