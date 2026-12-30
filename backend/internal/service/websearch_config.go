package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/websearch"
	"golang.org/x/sync/singleflight"
)

// WebSearchEmulationConfig holds the global web search emulation configuration.
type WebSearchEmulationConfig struct {
	Enabled               bool                      `json:"enabled"`
	DefaultProvider       string                    `json:"default_provider,omitempty"`
	ActiveDefaultProvider string                    `json:"active_default_provider,omitempty"` // read-only: resolved primary vendor
	Providers             []WebSearchProviderConfig `json:"providers"`
}

func isWebSearchProviderUsable(p WebSearchProviderConfig) bool {
	if p.Enabled != nil && !*p.Enabled {
		return false
	}
	if !websearch.ProviderRequiresAPIKey(p.Type) {
		return true
	}
	return strings.TrimSpace(p.APIKey) != "" || p.APIKeyConfigured
}

// ResolvedDefaultProvider returns the effective primary provider type.
// Prefers DefaultProvider when it matches a usable keyed provider (or duckduckgo explicitly
// when no keyed provider is usable); falls back to the first usable keyed provider,
// then the first usable keyless provider, then the first enabled provider.
func (c *WebSearchEmulationConfig) ResolvedDefaultProvider() string {
	if c == nil || len(c.Providers) == 0 {
		return ""
	}
	isEnabled := func(p WebSearchProviderConfig) bool {
		return p.Enabled == nil || *p.Enabled
	}
	def := strings.ToLower(strings.TrimSpace(c.DefaultProvider))
	if def != "" {
		for _, p := range c.Providers {
			if strings.EqualFold(p.Type, def) && isWebSearchProviderUsable(p) && websearch.ProviderRequiresAPIKey(p.Type) {
				return p.Type
			}
		}
	}
	for _, p := range c.Providers {
		if isWebSearchProviderUsable(p) && websearch.ProviderRequiresAPIKey(p.Type) {
			return p.Type
		}
	}
	if def == websearch.ProviderTypeDuckDuckGo {
		for _, p := range c.Providers {
			if p.Type == websearch.ProviderTypeDuckDuckGo && isWebSearchProviderUsable(p) {
				return p.Type
			}
		}
	}
	for _, p := range c.Providers {
		if isWebSearchProviderUsable(p) {
			return p.Type
		}
	}
	if def != "" {
		for _, p := range c.Providers {
			if strings.EqualFold(p.Type, def) && isEnabled(p) {
				return p.Type
			}
		}
	}
	for _, p := range c.Providers {
		if isEnabled(p) {
			return p.Type
		}
	}
	return c.Providers[0].Type
}

// normalizeAndSeedWebSearchConfig fills default base URLs on every provider and seeds
// DeepSeek Search (placeholder for key) + free keyless public search (Bing/DuckDuckGo)
// when no usable provider is configured yet.
func normalizeAndSeedWebSearchConfig(cfg *WebSearchEmulationConfig) *WebSearchEmulationConfig {
	if cfg == nil {
		cfg = &WebSearchEmulationConfig{}
	}
	hasUsable := false
	hasDDG := false
	hasDeepSeek := false
	hasKeyedBocha := false
	for i := range cfg.Providers {
		if strings.TrimSpace(cfg.Providers[i].BaseURL) == "" {
			cfg.Providers[i].BaseURL = websearch.DefaultBaseURL(cfg.Providers[i].Type)
		}
		if cfg.Providers[i].Type == websearch.ProviderTypeDuckDuckGo {
			hasDDG = true
		}
		if cfg.Providers[i].Type == websearch.ProviderTypeDeepSeek {
			hasDeepSeek = true
		}
		if cfg.Providers[i].Type == websearch.ProviderTypeBocha && (strings.TrimSpace(cfg.Providers[i].APIKey) != "" || cfg.Providers[i].APIKeyConfigured) {
			hasKeyedBocha = true
		}
		if isWebSearchProviderUsable(cfg.Providers[i]) {
			hasUsable = true
		}
	}
	if !hasUsable && !hasDDG {
		cfg.Enabled = true
		if !hasDeepSeek {
			cfg.Providers = append([]WebSearchProviderConfig{{
				Type:    websearch.ProviderTypeDeepSeek,
				Name:    "DeepSeek Search",
				BaseURL: websearch.DefaultBaseURL(websearch.ProviderTypeDeepSeek),
			}}, cfg.Providers...)
		}
		if cfg.DefaultProvider == "" || (cfg.DefaultProvider == websearch.ProviderTypeBocha && !hasKeyedBocha) {
			cfg.DefaultProvider = websearch.ProviderTypeDeepSeek
		}
		cfg.Providers = append(cfg.Providers, WebSearchProviderConfig{
			Type:    websearch.ProviderTypeDuckDuckGo,
			Name:    "免费公网搜索 (Bing / DuckDuckGo)",
			BaseURL: websearch.DefaultBaseURL(websearch.ProviderTypeDuckDuckGo),
		})
	}
	return cfg
}

// WebSearchProviderConfig describes a single search provider (DeepSeek, Bocha, Brave, Tavily, Exa or SearchApi).
type WebSearchProviderConfig struct {
	Type             string `json:"type"`                    // websearch.ProviderTypeDeepSeek | Bocha | Brave | Tavily | Exa | SearchAPI
	Name             string `json:"name,omitempty"`          // optional display label for admin CRUD table
	BaseURL          string `json:"base_url,omitempty"`      // optional custom base URL override
	Enabled          *bool  `json:"enabled,omitempty"`       // nil = enabled (legacy compatibility)
	APIKey           string `json:"api_key,omitempty"`       // secret — omitted in API responses
	APIKeyConfigured bool   `json:"api_key_configured"`      // read-only mask
	QuotaLimit       *int64 `json:"quota_limit"`             // nil = unlimited, >0 = limited
	SubscribedAt     *int64 `json:"subscribed_at,omitempty"` // subscription start (unix seconds); quota resets monthly
	QuotaUsed        int64  `json:"quota_used,omitempty"`    // read-only: current usage from Redis
	ProxyID          *int64 `json:"proxy_id"`                // optional proxy association
	ExpiresAt        *int64 `json:"expires_at,omitempty"`    // optional expiration timestamp
}

// --- Validation ---

const maxWebSearchProviders = 16

var validProviderTypes = map[string]bool{
	websearch.ProviderTypeDeepSeek:   true,
	websearch.ProviderTypeGoogle:     true,
	websearch.ProviderTypeSerper:     true,
	websearch.ProviderTypeBocha:      true,
	websearch.ProviderTypeTavily:     true,
	websearch.ProviderTypeExa:        true,
	websearch.ProviderTypeBrave:      true,
	websearch.ProviderTypeSearchAPI:  true,
	websearch.ProviderTypeDuckDuckGo: true,
}

func validateWebSearchConfig(cfg *WebSearchEmulationConfig) error {
	if cfg == nil {
		return nil
	}
	cfg.DefaultProvider = strings.ToLower(strings.TrimSpace(cfg.DefaultProvider))
	cfg.ActiveDefaultProvider = ""
	if cfg.DefaultProvider != "" && !validProviderTypes[cfg.DefaultProvider] {
		return fmt.Errorf("default_provider: invalid type %q", cfg.DefaultProvider)
	}
	if len(cfg.Providers) > maxWebSearchProviders {
		return fmt.Errorf("too many providers (max %d)", maxWebSearchProviders)
	}
	seen := make(map[string]bool, len(cfg.Providers))
	for i, p := range cfg.Providers {
		if !validProviderTypes[p.Type] {
			return fmt.Errorf("provider[%d]: invalid type %q", i, p.Type)
		}
		if p.QuotaLimit != nil && *p.QuotaLimit < 0 {
			return fmt.Errorf("provider[%d]: quota_limit must be > 0 or null", i)
		}
		if seen[p.Type] {
			return fmt.Errorf("provider[%d]: duplicate type %q", i, p.Type)
		}
		seen[p.Type] = true
	}
	if len(cfg.Providers) > 0 && cfg.DefaultProvider != "" && !seen[cfg.DefaultProvider] {
		cfg.DefaultProvider = cfg.Providers[0].Type
	}
	return nil
}

// --- In-process cache (same pattern as gateway forwarding settings) ---

const sfKeyWebSearchConfig = "web_search_emulation_config"

type cachedWebSearchEmulationConfig struct {
	config    *WebSearchEmulationConfig
	expiresAt int64 // unix nano
}

var webSearchEmulationCache atomic.Value // *cachedWebSearchEmulationConfig
var webSearchEmulationSF singleflight.Group

const (
	webSearchEmulationCacheTTL  = 60 * time.Second
	webSearchEmulationErrorTTL  = 5 * time.Second
	webSearchEmulationDBTimeout = 5 * time.Second
)

// GetWebSearchEmulationConfig returns the configuration with in-process cache + singleflight.
func (s *SettingService) GetWebSearchEmulationConfig(ctx context.Context) (*WebSearchEmulationConfig, error) {
	if cached := webSearchEmulationCache.Load(); cached != nil {
		if c, ok := cached.(*cachedWebSearchEmulationConfig); ok && time.Now().UnixNano() < c.expiresAt {
			return c.config, nil
		}
	}
	result, err, _ := webSearchEmulationSF.Do(sfKeyWebSearchConfig, func() (any, error) {
		return s.loadWebSearchConfigFromDB()
	})
	if err != nil {
		return &WebSearchEmulationConfig{}, err
	}
	if cfg, ok := result.(*WebSearchEmulationConfig); ok {
		return cfg, nil
	}
	return &WebSearchEmulationConfig{}, nil
}

func (s *SettingService) loadWebSearchConfigFromDB() (*WebSearchEmulationConfig, error) {
	dbCtx, cancel := context.WithTimeout(context.Background(), webSearchEmulationDBTimeout)
	defer cancel()

	raw, err := s.settingRepo.GetValue(dbCtx, SettingKeyWebSearchEmulationConfig)
	if err != nil {
		// Missing key is the normal first-boot state: seed default DeepSeek + free public search fallback.
		if errors.Is(err, ErrSettingNotFound) {
			cfg := normalizeAndSeedWebSearchConfig(&WebSearchEmulationConfig{})
			webSearchEmulationCache.Store(&cachedWebSearchEmulationConfig{
				config:    cfg,
				expiresAt: time.Now().Add(webSearchEmulationCacheTTL).UnixNano(),
			})
			return cfg, nil
		}
		webSearchEmulationCache.Store(&cachedWebSearchEmulationConfig{
			config:    &WebSearchEmulationConfig{},
			expiresAt: time.Now().Add(webSearchEmulationErrorTTL).UnixNano(),
		})
		return &WebSearchEmulationConfig{}, err
	}
	cfg := normalizeAndSeedWebSearchConfig(parseWebSearchConfigJSON(raw))
	webSearchEmulationCache.Store(&cachedWebSearchEmulationConfig{
		config:    cfg,
		expiresAt: time.Now().Add(webSearchEmulationCacheTTL).UnixNano(),
	})
	return cfg, nil
}

func parseWebSearchConfigJSON(raw string) *WebSearchEmulationConfig {
	cfg := &WebSearchEmulationConfig{}
	if raw == "" {
		return cfg
	}
	if err := json.Unmarshal([]byte(raw), cfg); err != nil {
		slog.Warn("websearch: failed to parse config JSON", "error", err)
		return &WebSearchEmulationConfig{}
	}
	return cfg
}

// SaveWebSearchEmulationConfig validates and persists the configuration.
// Empty API keys in the input are preserved from the existing config.
func (s *SettingService) SaveWebSearchEmulationConfig(ctx context.Context, cfg *WebSearchEmulationConfig) error {
	if err := validateWebSearchConfig(cfg); err != nil {
		return infraerrors.BadRequest("INVALID_WEB_SEARCH_CONFIG", err.Error())
	}
	s.mergeExistingAPIKeys(ctx, cfg)
	for i := range cfg.Providers {
		if strings.TrimSpace(cfg.Providers[i].BaseURL) == "" {
			cfg.Providers[i].BaseURL = websearch.DefaultBaseURL(cfg.Providers[i].Type)
		}
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("websearch: marshal config: %w", err)
	}
	if err := s.settingRepo.Set(ctx, SettingKeyWebSearchEmulationConfig, string(data)); err != nil {
		return fmt.Errorf("websearch: save config: %w", err)
	}
	// Invalidate: forget singleflight first, then store new value
	webSearchEmulationSF.Forget(sfKeyWebSearchConfig)
	webSearchEmulationCache.Store(&cachedWebSearchEmulationConfig{
		config:    cfg,
		expiresAt: time.Now().Add(webSearchEmulationCacheTTL).UnixNano(),
	})

	// Hot-reload: rebuild the global Manager with new config
	s.rebuildWebSearchManager(ctx)
	return nil
}

// mergeExistingAPIKeys preserves API keys from the current config when incoming value is empty.
func (s *SettingService) mergeExistingAPIKeys(ctx context.Context, cfg *WebSearchEmulationConfig) {
	existing, _ := s.getWebSearchEmulationConfigRaw(ctx)
	if existing == nil || cfg == nil {
		return
	}
	existingByType := make(map[string]string, len(existing.Providers))
	for _, p := range existing.Providers {
		if p.APIKey != "" {
			existingByType[p.Type] = p.APIKey
		}
	}
	for i := range cfg.Providers {
		if cfg.Providers[i].APIKey == "" {
			if key, ok := existingByType[cfg.Providers[i].Type]; ok {
				cfg.Providers[i].APIKey = key
			}
		}
	}
}

func (s *SettingService) getWebSearchEmulationConfigRaw(ctx context.Context) (*WebSearchEmulationConfig, error) {
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyWebSearchEmulationConfig)
	if err != nil {
		return nil, err
	}
	return parseWebSearchConfigJSON(raw), nil
}

// IsWebSearchEmulationEnabled is a quick check for whether the global switch is on.
func (s *SettingService) IsWebSearchEmulationEnabled(ctx context.Context) bool {
	cfg, err := s.GetWebSearchEmulationConfig(ctx)
	if err != nil {
		return false
	}
	return cfg.Enabled && len(cfg.Providers) > 0
}

// SetWebSearchManagerBuilder injects a callback that creates and wires a websearch.Manager.
// The infra layer (main/wire) provides this builder, keeping redis out of the service layer.
// Triggers initial build.
func (s *SettingService) SetWebSearchManagerBuilder(ctx context.Context, builder WebSearchManagerBuilder) {
	s.webSearchManagerBuilder = builder
	s.rebuildWebSearchManager(ctx)
}

// rebuildWebSearchManager reads the current config, resolves proxy URLs, and invokes the builder.
func (s *SettingService) rebuildWebSearchManager(ctx context.Context) {
	if s.webSearchManagerBuilder == nil {
		return
	}
	cfg, err := s.GetWebSearchEmulationConfig(ctx)
	if err != nil {
		SetWebSearchManager(nil)
		return
	}
	proxyURLs := s.resolveProviderProxyURLs(ctx, cfg)
	s.webSearchManagerBuilder(cfg, proxyURLs)
}

// resolveProviderProxyURLs collects proxy IDs from providers and resolves them to URLs.
func (s *SettingService) resolveProviderProxyURLs(ctx context.Context, cfg *WebSearchEmulationConfig) map[int64]string {
	if cfg == nil || s.proxyRepo == nil {
		return nil
	}
	var ids []int64
	for _, p := range cfg.Providers {
		if p.ProxyID != nil && *p.ProxyID > 0 {
			ids = append(ids, *p.ProxyID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	proxies, err := s.proxyRepo.ListByIDs(ctx, ids)
	if err != nil {
		slog.Warn("websearch: failed to resolve proxy URLs", "error", err)
		return nil
	}
	result := make(map[int64]string, len(proxies))
	for _, px := range proxies {
		result[px.ID] = px.URL()
	}
	return result
}

// WebSearchTestResult holds the result of a search test.
type WebSearchTestResult struct {
	Provider string                   `json:"provider"`
	Results  []websearch.SearchResult `json:"results"`
	Query    string                   `json:"query"`
}

// TestWebSearch executes a test search using the currently configured Manager.
// Uses Manager.TestSearch which bypasses quota tracking.
const testSearchTimeout = 15 * time.Second

func TestWebSearch(ctx context.Context, query string, preferredProvider ...string) (*WebSearchTestResult, error) {
	mgr := getWebSearchManager()
	if mgr == nil {
		return nil, fmt.Errorf("web search: manager not initialized, save config first")
	}
	pref := ""
	if len(preferredProvider) > 0 {
		pref = strings.TrimSpace(preferredProvider[0])
	}
	testCtx, cancel := context.WithTimeout(ctx, testSearchTimeout)
	defer cancel()
	resp, providerName, err := mgr.TestSearch(testCtx, websearch.SearchRequest{
		Query:             query,
		MaxResults:        webSearchDefaultMaxResults,
		PreferredProvider: pref,
	})
	if err != nil {
		return nil, err
	}
	return &WebSearchTestResult{
		Provider: providerName,
		Results:  resp.Results,
		Query:    resp.Query,
	}, nil
}

// PopulateWebSearchUsage returns a copy with quota usage populated from Redis (api_key kept as-is).
func PopulateWebSearchUsage(ctx context.Context, cfg *WebSearchEmulationConfig) *WebSearchEmulationConfig {
	if cfg == nil {
		return nil
	}
	out := *cfg
	out.Providers = make([]WebSearchProviderConfig, len(cfg.Providers))

	mgr := getWebSearchManager()

	for i, p := range cfg.Providers {
		out.Providers[i] = p
		if strings.TrimSpace(out.Providers[i].BaseURL) == "" {
			out.Providers[i].BaseURL = websearch.DefaultBaseURL(p.Type)
		}
		out.Providers[i].APIKeyConfigured = p.APIKey != ""

		if mgr != nil {
			used, _ := mgr.GetUsage(ctx, p.Type)
			out.Providers[i].QuotaUsed = used
		}
	}
	out.ActiveDefaultProvider = out.ResolvedDefaultProvider()
	if out.DefaultProvider == "" && out.ActiveDefaultProvider != "" {
		out.DefaultProvider = out.ActiveDefaultProvider
	}
	return &out
}

// ResetWebSearchUsage deletes the Redis quota key for the given provider type.
func ResetWebSearchUsage(ctx context.Context, providerType string) error {
	mgr := getWebSearchManager()
	if mgr == nil {
		return fmt.Errorf("web search manager not initialized")
	}
	return mgr.ResetUsage(ctx, providerType)
}

// SanitizeWebSearchConfig returns a copy with api_key fields masked and quota usage populated.
func SanitizeWebSearchConfig(ctx context.Context, cfg *WebSearchEmulationConfig) *WebSearchEmulationConfig {
	if cfg == nil {
		return nil
	}
	out := *cfg
	out.Providers = make([]WebSearchProviderConfig, len(cfg.Providers))

	// Load usage from the global Manager (reads from Redis)
	mgr := getWebSearchManager()

	for i, p := range cfg.Providers {
		out.Providers[i] = p
		if strings.TrimSpace(out.Providers[i].BaseURL) == "" {
			out.Providers[i].BaseURL = websearch.DefaultBaseURL(p.Type)
		}
		out.Providers[i].APIKeyConfigured = p.APIKey != ""
		out.Providers[i].APIKey = "" // never return the secret

		// Populate quota usage from Redis
		if mgr != nil {
			used, _ := mgr.GetUsage(ctx, p.Type)
			out.Providers[i].QuotaUsed = used
		}
	}
	out.ActiveDefaultProvider = out.ResolvedDefaultProvider()
	if out.DefaultProvider == "" && out.ActiveDefaultProvider != "" {
		out.DefaultProvider = out.ActiveDefaultProvider
	}
	return &out
}
