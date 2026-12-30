package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGoogleGeminiProvider_GroundingMetadata(t *testing.T) {
	var gotPath, gotKey string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-goog-api-key")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates": [{
				"content": { "parts": [{ "text": "Google Gemini grounding summary." }] },
				"groundingMetadata": {
					"groundingChunks": [
						{ "web": { "uri": "https://ai.google.dev/gemini-api/docs/grounding", "title": "Gemini Grounding" } },
						{ "web": { "uri": "https://cloud.google.com/vertex-ai", "title": "Vertex AI" } }
					],
					"groundingSupports": [
						{ "segment": { "text": "Grounding returns live cited web pages." }, "groundingChunkIndices": [0] }
					]
				}
			}]
		}`))
	}))
	defer srv.Close()

	p := NewGoogleGeminiProvider("goog-test-key", srv.URL+"/v1beta", srv.Client())
	require.Equal(t, ProviderTypeGoogle, p.Name())

	resp, err := p.Search(context.Background(), SearchRequest{Query: "Gemini grounding", MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, "/v1beta/models/gemini-2.5-flash:generateContent", gotPath)
	require.Equal(t, "goog-test-key", gotKey)
	require.Len(t, resp.Results, 2)
	require.Equal(t, "Gemini Grounding", resp.Results[0].Title)
	require.Equal(t, "https://ai.google.dev/gemini-api/docs/grounding", resp.Results[0].URL)
	require.Equal(t, "Grounding returns live cited web pages.", resp.Results[0].Snippet)
	require.Equal(t, "Google Gemini grounding summary.", resp.Results[1].Snippet)
}

func TestSerperProvider_Search(t *testing.T) {
	var gotPath, gotKey string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("X-API-KEY")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"organic": [
				{ "title": "Serper Result", "link": "https://serper.dev/", "snippet": "Fast Google SERP API", "date": "2026-12-01" }
			]
		}`))
	}))
	defer srv.Close()

	p := NewSerperProvider("serper-test-key", srv.URL+"/search", srv.Client())
	require.Equal(t, ProviderTypeSerper, p.Name())

	resp, err := p.Search(context.Background(), SearchRequest{Query: "serper", MaxResults: 4})
	require.NoError(t, err)
	require.Equal(t, "/search", gotPath)
	require.Equal(t, "serper-test-key", gotKey)
	require.EqualValues(t, 4, gotBody["num"])
	require.Len(t, resp.Results, 1)
	require.Equal(t, "Serper Result", resp.Results[0].Title)
	require.Equal(t, "https://serper.dev/", resp.Results[0].URL)
	require.Equal(t, "2026-12-01", resp.Results[0].PageAge)
}
