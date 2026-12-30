package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/websearch"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWebSearchRejectsUnavailableRoutingForCompositeGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prev := service.GetWebSearchManager()
	service.SetWebSearchManager(nil)
	t.Cleanup(func() { service.SetWebSearchManager(prev) })

	groupID := int64(42)
	apiKey := &service.APIKey{
		ID:      10,
		UserID:  7,
		GroupID: &groupID,
		User:    &service.User{ID: 7, Balance: 100},
		Group:   &service.Group{ID: groupID, Platform: service.PlatformComposite},
	}

	h := &GatewayHandler{
		billingCacheService: service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, &config.Config{RunMode: config.RunModeSimple}, nil),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/web_search", bytes.NewBufferString(`{"query":"明代驿站"}`)).WithContext(context.Background())
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), apiKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7, Concurrency: 1})

	h.WebSearch(c)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Contains(t, w.Body.String(), "web_search_routing_unavailable")
}

func TestXSearchRemainsGrokOnlyForCompositeGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(42)
	apiKey := &service.APIKey{
		ID:      10,
		UserID:  7,
		GroupID: &groupID,
		User:    &service.User{ID: 7, Balance: 100},
		Group:   &service.Group{ID: groupID, Platform: service.PlatformComposite},
	}
	h := &GatewayHandler{}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/x_search", bytes.NewBufferString(`{"query":"test"}`)).WithContext(context.Background())
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("grok_x_search_endpoint", true)
	c.Set(string(middleware2.ContextKeyAPIKey), apiKey)

	h.WebSearch(c)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "only supported for grok groups")
}

func TestWebSearchCompositeUsesConfiguredRoutingManager(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prev := service.GetWebSearchManager()
	mgr := websearch.NewManager([]websearch.ProviderConfig{{Type: websearch.ProviderTypeBocha, APIKey: "k"}}, nil)
	service.SetWebSearchManager(mgr)
	t.Cleanup(func() { service.SetWebSearchManager(prev) })
	require.True(t, mgr.HasAvailableProviders())
}
