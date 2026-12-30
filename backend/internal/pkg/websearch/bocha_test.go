package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBochaProviderSearch(t *testing.T) {
	var gotAuth string
	var gotReq bochaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"webPages": map[string]any{
					"value": []map[string]any{
						{
							"name":          "明代驿站考据",
							"url":           "https://example.org/ming",
							"snippet":       "简短摘要",
							"summary":       "完整摘要内容",
							"datePublished": "2026-01-02",
						},
						{
							"name":          "驿递制度",
							"url":           "https://example.org/post",
							"snippet":       "回退到 snippet",
							"datePublished": "2026-01-03",
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	provider := NewBochaProvider("bocha-secret", srv.Client())
	provider.endpoint = srv.URL

	resp, err := provider.Search(context.Background(), SearchRequest{Query: "明代驿站", MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, "Bearer bocha-secret", gotAuth)
	require.Equal(t, "明代驿站", gotReq.Query)
	require.True(t, gotReq.Summary)
	require.Equal(t, 5, gotReq.Count)
	require.Len(t, resp.Results, 2)
	require.Equal(t, "完整摘要内容", resp.Results[0].Snippet)
	require.Equal(t, "2026-01-02", resp.Results[0].PageAge)
	require.Equal(t, "回退到 snippet", resp.Results[1].Snippet)
}

func TestBochaProviderHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	provider := NewBochaProvider("bad-key", srv.Client())
	provider.endpoint = srv.URL

	_, err := provider.Search(context.Background(), SearchRequest{Query: "test"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "401")
}

func TestManagerBochaBuildAndFailover(t *testing.T) {
	mgr := NewManager([]ProviderConfig{
		{Type: ProviderTypeBocha, APIKey: "k1"},
		{Type: ProviderTypeTavily, APIKey: "k2"},
	}, nil)
	require.True(t, mgr.HasAvailableProviders())
	built := mgr.buildProvider(ProviderConfig{Type: ProviderTypeBocha, APIKey: "k1"}, http.DefaultClient)
	require.Equal(t, ProviderTypeBocha, built.Name())
}

func TestManagerPreferredProviderFailover(t *testing.T) {
	bochaCalls := 0
	bochaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bochaCalls++
		http.Error(w, "upstream error", http.StatusInternalServerError)
	}))
	defer bochaSrv.Close()

	tavilyCalls := 0
	tavilySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tavilyCalls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"url": "https://example.org/tavily", "title": "Tavily hit", "content": "failover ok"},
			},
		})
	}))
	defer tavilySrv.Close()

	prevBocha, prevTavily := defaultBochaEndpoint, defaultTavilyEndpoint
	defaultBochaEndpoint = bochaSrv.URL
	defaultTavilyEndpoint = tavilySrv.URL
	t.Cleanup(func() {
		defaultBochaEndpoint = prevBocha
		defaultTavilyEndpoint = prevTavily
	})

	mgr := NewManager([]ProviderConfig{
		{Type: ProviderTypeTavily, APIKey: "tk"},
		{Type: ProviderTypeBocha, APIKey: "bk"},
	}, nil)

	resp, used, err := mgr.SearchWithBestProvider(context.Background(), SearchRequest{
		Query:             "明代驿站",
		MaxResults:        3,
		PreferredProvider: ProviderTypeBocha,
	})
	require.NoError(t, err)
	require.Equal(t, 1, bochaCalls, "preferred provider must be attempted first")
	require.Equal(t, 1, tavilyCalls, "manager must fail over to next available provider")
	require.Equal(t, ProviderTypeTavily, used)
	require.Len(t, resp.Results, 1)
	require.Equal(t, "Tavily hit", resp.Results[0].Title)
}
