package tokencenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type channelQuoteSite struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ProviderKind string `json:"providerKind"`
	WebsiteURL   string `json:"websiteUrl,omitempty"`
	PricingURL   string `json:"pricingUrl,omitempty"`
	UsageURL     string `json:"usageUrl,omitempty"`
	LogoURL      string `json:"logoUrl,omitempty"`
}

type channelQuote struct {
	SourceHash         string   `json:"sourceHash,omitempty"`
	CatalogOfferID     string   `json:"catalogOfferId,omitempty"`
	OfferPricingURL    string   `json:"-"`
	SourceMaterialID   string   `json:"sourceMaterialId,omitempty"`
	ID                 string   `json:"id"`
	ModelID            string   `json:"modelId"`
	ModelName          string   `json:"modelName"`
	SourceModelID      string   `json:"sourceModelId"`
	CanonicalModelID   string   `json:"canonicalModelId,omitempty"`
	DeveloperName      string   `json:"developerName,omitempty"`
	IdentityScope      string   `json:"identityScope"`
	SiteID             string   `json:"siteId"`
	Billing            string   `json:"billing"`
	Currency           string   `json:"currency"`
	Unit               string   `json:"unit"`
	Input              *float64 `json:"input"`
	Output             *float64 `json:"output"`
	RequestPrice       *float64 `json:"requestPrice"`
	CacheRead          *float64 `json:"cacheRead"`
	CacheWrite         *float64 `json:"cacheWrite"`
	Group              string   `json:"group,omitempty"`
	BillingMode        string   `json:"billingMode,omitempty"`
	Condition          string   `json:"condition,omitempty"`
	SourceURL          string   `json:"sourceUrl,omitempty"`
	SourceAuthority    string   `json:"sourceAuthority,omitempty"`
	ObservedAt         *string  `json:"observedAt,omitempty"`
	ComparisonEligible bool     `json:"comparisonEligible"`
	// Parsed once when the index is constructed or loaded; prices stay in source order for ties.
	observedTime int64
	suppressed   bool
}

type channelQuoteRow struct {
	channelQuote
	SiteName      string   `json:"siteName"`
	ProviderKind  string   `json:"providerKind"`
	WebsiteURL    string   `json:"websiteUrl,omitempty"`
	PricingURL    string   `json:"pricingUrl,omitempty"`
	UsageURL      string   `json:"usageUrl,omitempty"`
	LogoURL       string   `json:"logoUrl,omitempty"`
	EstimatedCost *float64 `json:"estimatedCost,omitempty"`
}

type channelQuotePage struct {
	ComparableCount int                `json:"comparableCount"`
	Version         string             `json:"version"`
	UpdatedAt       string             `json:"updatedAt"`
	Page            int                `json:"page"`
	PageSize        int                `json:"pageSize"`
	Total           int                `json:"total"`
	Sort            string             `json:"sort"`
	Sites           []channelQuoteSite `json:"sites"`
	Rows            []channelQuoteRow  `json:"rows"`
}

type channelModelAliases struct {
	CanonicalModelID     string   `json:"canonicalModelId,omitempty"`
	IDs                  []string `json:"ids"`
	ConfigurationMatched bool     `json:"configurationMatched,omitempty"`
}

type channelQuoteIndex struct {
	Version   string                         `json:"version"`
	UpdatedAt string                         `json:"updatedAt"`
	Sites     map[string]channelQuoteSite    `json:"sites"`
	Rows      []channelQuote                 `json:"rows"`
	Aliases   map[string]channelModelAliases `json:"aliases,omitempty"`
}

func firstQuoteText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func quoteURL(values ...string) string {
	for _, value := range values {
		parsed, err := url.Parse(value)
		if err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != "" && parsed.User == nil {
			return value
		}
	}
	return ""
}

func quoteSite(s Site) channelQuoteSite {
	raw := quoteURL(s.WebsiteURL)
	if raw == "" && s.SourceAuthority == "first_party" {
		if u, err := url.Parse(quoteURL(s.SourceURL)); err == nil && u.Host != "" {
			raw = u.Scheme + "://" + u.Host + "/"
		}
	}
	if raw == "" {
		raw = quoteURL(s.Website)
	}
	out := channelQuoteSite{ID: s.ID, Name: s.Name, ProviderKind: s.ProviderKind, WebsiteURL: raw, LogoURL: s.LogoURL, PricingURL: quoteURL(s.PricingURL)}
	if s.SourceAuthority == "first_party" {
		if s.ProviderKey == "openrouter" && s.ProviderKind == "aggregator" {
			out.UsageURL = "https://openrouter.ai/pricing"
		}
		if s.ProviderKind == "third_party_app" {
			out.UsageURL = quoteURL(s.SourceURL)
		}
		if out.PricingURL == "" {
			out.PricingURL = quoteURL(s.SourceURL)
		}
	}
	return out
}

type quoteCondition struct {
	Group           string   `json:"group"`
	Enabled         *bool    `json:"enabled"`
	BillingMode     string   `json:"billingMode"`
	QuotaType       *int     `json:"quotaType"`
	Expression      string   `json:"expression"`
	RequestPriceUSD *float64 `json:"requestPriceUsd"`
	MinPromptTokens *int     `json:"min_prompt_tokens"`
	MaxPromptTokens *int     `json:"max_prompt_tokens"`
	Type            string   `json:"type"`
	Size            *int     `json:"size"`
}

func (c quoteCondition) display(raw json.RawMessage) string {
	if c.Expression != "" {
		return c.Expression
	}
	var labels []string
	if c.MinPromptTokens != nil {
		labels = append(labels, fmt.Sprintf("输入至少 %d Token", *c.MinPromptTokens))
	}
	if c.MaxPromptTokens != nil {
		labels = append(labels, fmt.Sprintf("输入至多 %d Token", *c.MaxPromptTokens))
	}
	if c.Type == "context" && c.Size != nil {
		labels = append(labels, fmt.Sprintf("上下文档位 %d Token", *c.Size))
	}
	if len(labels) > 0 {
		return strings.Join(labels, " · ")
	}
	if c.Enabled != nil && !*c.Enabled {
		return "分组未启用"
	}
	if c.Group == "" && len(raw) > 0 && string(raw) != "null" && string(raw) != "{}" {
		return string(raw)
	}
	return ""
}

func matchQuoteDecision(raw json.RawMessage, contracts map[string]bool) bool {
	var admission struct {
		Contracts map[string]map[string]bool `json:"contracts"`
	}
	if json.Unmarshal(raw, &admission) != nil {
		return false
	}
	for hash, decision := range admission.Contracts {
		if contracts[hash] && decision["comparison"] {
			return true
		}
	}
	return false
}

func channelQuoteFromOffer(o Offer, m Model, allowed map[string]bool) channelQuote {
	var c quoteCondition
	_ = json.Unmarshal(o.Condition, &c)
	native := firstQuoteText(o.SourceModelID, m.SourceModelID, m.Name)
	canonical := m.CanonicalModelID
	if o.ReferenceIdentity != nil && o.ReferenceIdentity.CanonicalModelID != "" {
		canonical = o.ReferenceIdentity.CanonicalModelID
	}
	row := channelQuote{ID: o.ID, ModelID: o.ModelID, SiteID: o.SiteID, ModelName: firstQuoteText(m.DisplayName, m.Name, native), SourceModelID: native, CanonicalModelID: canonical, DeveloperName: m.DeveloperName, IdentityScope: "source", Billing: "availability", Group: c.Group, BillingMode: c.BillingMode, Condition: c.display(o.Condition), ObservedAt: o.UpdatedAt, SourceURL: quoteURL(o.SourceURL), SourceAuthority: o.SourceAuthority}
	row.SourceHash = o.SourceContentHash
	row.OfferPricingURL = quoteURL(o.PricingURL)
	row.CatalogOfferID = o.ID
	if o.ReferenceIdentity != nil {
		row.SourceMaterialID = o.ReferenceIdentity.SourceMaterialID
	}
	if canonical != "" {
		row.IdentityScope = "canonical"
	}
	switch {
	case c.RequestPriceUSD != nil:
		row.Billing = "request"
		row.Currency = "USD"
		row.Unit = "request"
		row.RequestPrice = c.RequestPriceUSD
	case o.Input != nil || o.Output != nil:
		row.Billing = "token"
		row.Currency = o.Currency
		row.Unit = o.Unit
		row.Input = o.Input
		row.Output = o.Output
		row.CacheRead = o.CacheRead
		row.CacheWrite = o.CacheWrite
	case c.BillingMode != "" || (len(o.Condition) > 0 && string(o.Condition) != "null"):
		row.Billing = "rule"
	}
	row.ComparisonEligible = (row.Billing == "request" || row.Billing == "token") && (c.Enabled == nil || *c.Enabled) && matchQuoteDecision(o.Admission, allowed)
	return row
}

// Source tier ordinals can move between captures. Links use the source-native group
// or a published context band; ambiguous or unnamed tiers are tied to the snapshot.
func quoteLinkID(parts ...string) string {
	identity, _ := json.Marshal(parts)
	digest := sha256.Sum256(identity)
	return "channel-quote:" + hex.EncodeToString(digest[:])
}

func identifyQuoteRow(o Offer) (id string, tier bool) {
	ref := o.ReferenceIdentity
	if ref == nil || !strings.HasPrefix(ref.QuotePlanKey, "tier:") {
		return o.ID, false
	}
	var cond quoteCondition
	_ = json.Unmarshal(o.Condition, &cond)
	var key string
	switch {
	case cond.Group != "":
		key = "group:" + cond.Group
	case cond.MinPromptTokens != nil || cond.MaxPromptTokens != nil:
		key = "context-range:" + cond.display(nil)
	case cond.Type == "context" && cond.Size != nil:
		key = "context-size:" + strconv.Itoa(*cond.Size)
	}
	if key == "" || ref.SourceMaterialID == "" || o.SourceModelID == "" {
		return "", true
	}
	return quoteLinkID(ref.SourceMaterialID, o.SiteID, ref.ProviderKey, o.SourceModelID, ref.ConfigurationKey, key), true
}

func buildChannelQuoteIndex(c Catalog) *channelQuoteIndex {
	out := &channelQuoteIndex{Version: c.Version, UpdatedAt: c.UpdatedAt, Sites: map[string]channelQuoteSite{}, Aliases: map[string]channelModelAliases{}, Rows: []channelQuote{}}
	if c.Demo {
		return out
	}
	contracts := map[string]bool{}
	if c.Admission != nil {
		for _, dataset := range c.Admission.Datasets {
			if slices.Contains(dataset.Purposes, "comparison") {
				contracts[dataset.ContractHash] = true
			}
		}
	}
	models := map[string]Model{}
	for _, m := range c.Models {
		models[m.ID] = m
		alias := channelModelAliases{CanonicalModelID: m.CanonicalModelID, ConfigurationMatched: true}
		if ev := m.QuoteIdentityEvidence; ev != nil && ev.SourceURL != "" && ev.SHA256 != "" {
			alias.IDs = m.QuoteModelIDs
			alias.CanonicalModelID = firstQuoteText(alias.CanonicalModelID, ev.CanonicalModelID)
			alias.ConfigurationMatched = ev.ConfigurationMatched != nil && *ev.ConfigurationMatched
		}
		if alias.CanonicalModelID != "" || len(alias.IDs) > 0 {
			out.Aliases[m.ID] = alias
		}
	}
	for _, s := range c.Sites {
		site := quoteSite(s)
		switch s.ProviderKind {
		case "relay", "aggregator", "third_party_app", "manufacturer", "unverified":
		default:
			continue
		}
		out.Sites[s.ID] = site
		if s.ProviderKind != "third_party_app" || s.SourceAuthority != "first_party" {
			continue
		}
		for _, cm := range s.ChannelModels {
			id := "app:" + s.ID + ":" + cm.ID
			row := channelQuote{ID: id, ModelID: id, ModelName: firstQuoteText(cm.DisplayName, cm.Name, cm.ID), SourceModelID: firstQuoteText(cm.SourceModelID, cm.ID), SiteID: s.ID, CanonicalModelID: cm.CanonicalModelID, DeveloperName: cm.DeveloperName, Billing: "availability", SourceURL: quoteURL(s.SourceURL), SourceAuthority: s.SourceAuthority, ObservedAt: s.ObservedAt, IdentityScope: "source"}
			if cm.CanonicalModelID != "" {
				row.IdentityScope = "canonical"
			}
			out.Rows = append(out.Rows, row)
		}
	}
	typed := map[[2]string]bool{}
	tierCounts := map[string]int{}
	firstParty := map[[2]string]bool{}
	seen := map[string]bool{}
	for _, o := range c.Offers {
		site, ok := out.Sites[o.SiteID]
		m, modelOK := models[o.ModelID]
		if !ok || !modelOK || seen[o.ID] {
			continue
		}
		// The application's model matrix describes access. Secondary provider rates cannot be substituted for its subscription fees.
		if site.ProviderKind == "third_party_app" && o.SourceAuthority != "first_party" {
			continue
		}
		seen[o.ID] = true
		row := channelQuoteFromOffer(o, m, contracts)
		if o.ReferenceIdentity != nil && o.ReferenceIdentity.ProviderKey == "openrouter" && strings.HasSuffix(row.SourceModelID, ":batch") {
			row.BillingMode = "batch"
			row.Condition = strings.TrimSpace("异步批处理 " + row.Condition)
			row.ComparisonEligible = false
		}
		if id, tier := identifyQuoteRow(o); tier {
			row.ID = id
			tierCounts[id]++
		}
		if row.SourceAuthority == "first_party" && (row.Billing == "token" || row.Billing == "request") {
			firstParty[[2]string{row.SiteID, row.SourceModelID}] = true
		}
		if row.Billing != "availability" {
			typed[[2]string{row.SiteID, row.SourceModelID}] = true
		}
		out.Rows = append(out.Rows, row)
	}
	// Keep original references addressable for model-board links. Omit redundant
	// availability and secondary price rows only from ordinary browsing.
	for i := range out.Rows {
		r := &out.Rows[i]
		key := [2]string{r.SiteID, r.SourceModelID}
		r.suppressed = r.Billing == "availability" && typed[key] || r.SourceAuthority == "secondary" && firstParty[key]
		if r.CatalogOfferID != "" && (r.ID == "" || tierCounts[r.ID] > 1) {
			r.ID = quoteLinkID(c.Version, r.CatalogOfferID)
		}
	}
	out.prepare()
	return out
}

func (idx *channelQuoteIndex) prepare() {
	for i := range idx.Rows {
		r := &idx.Rows[i]
		if r.ObservedAt != nil {
			if t, e := time.Parse(time.RFC3339Nano, *r.ObservedAt); e == nil {
				r.observedTime = t.UnixMilli()
			}
		}
	}
}

type quoteQuery struct {
	ModelID, SiteID, OfferID, Version, Kind, Billing, Sort string
	Terms                                                  []string
	Page, Size                                             int
	Input, Output                                          *float64
}

func readQuoteQuery(v url.Values) quoteQuery {
	q := quoteQuery{Version: v.Get("version"), ModelID: v.Get("modelId"), SiteID: v.Get("siteId"), OfferID: v.Get("offerId"), Kind: v.Get("kind"), Billing: v.Get("billing"), Sort: v.Get("sort"), Terms: strings.Fields(strings.ToLower(v.Get("q")))}
	q.Page, _ = strconv.Atoi(v.Get("page"))
	if q.Page < 1 {
		q.Page = 1
	}
	q.Size, _ = strconv.Atoi(v.Get("pageSize"))
	if q.Size < 1 {
		q.Size = 20
	}
	q.Size = min(q.Size, 100)
	tokens := func(key string) *float64 {
		n, e := strconv.ParseUint(v.Get(key), 10, 53)
		if e != nil {
			return nil
		}
		num := float64(n)
		return &num
	}
	q.Input, q.Output = tokens("inputTokens"), tokens("outputTokens")
	if q.ModelID == "" || !slices.Contains([]string{"input", "output", "request", "estimate"}, q.Sort) || (q.Sort == "estimate" && (q.Input == nil || q.Output == nil)) {
		q.Sort = "recent"
	}
	return q
}

func (q quoteQuery) price(r channelQuote) *float64 {
	if !r.ComparisonEligible {
		return nil
	}
	// Context tiers and expressions must match the selected workload before ordering.
	if r.Currency != "USD" || r.Condition != "" {
		return nil
	}
	if q.Sort == "request" && r.Billing == "request" {
		return r.RequestPrice
	}
	if r.Billing != "token" || r.Unit != "1M tokens" {
		return nil
	}
	switch q.Sort {
	case "input":
		return r.Input
	case "output":
		return r.Output
	case "estimate":
		if q.Input == nil || q.Output == nil || (*q.Input > 0 && r.Input == nil) || (*q.Output > 0 && r.Output == nil) {
			return nil
		}
		amount := 0.0
		if r.Input != nil {
			amount += *r.Input * (*q.Input / 1_000_000)
		}
		if r.Output != nil {
			amount += *r.Output * (*q.Output / 1_000_000)
		}
		if math.IsNaN(amount) || math.IsInf(amount, 0) {
			return nil
		}
		return &amount
	}
	return nil
}

type matchedQuote struct {
	pos      int
	price    *float64
	eligible bool
}

func (idx *channelQuoteIndex) page(q quoteQuery) channelQuotePage {
	out := channelQuotePage{Version: idx.Version, UpdatedAt: idx.UpdatedAt, Rows: []channelQuoteRow{}, Sites: []channelQuoteSite{}, Page: q.Page, PageSize: q.Size, Sort: q.Sort}
	for _, s := range idx.Sites {
		if q.Kind == s.ProviderKind || s.ProviderKind != "unverified" || s.ID == q.SiteID {
			out.Sites = append(out.Sites, s)
		}
	}
	sort.Slice(out.Sites, func(i, j int) bool { return out.Sites[i].Name < out.Sites[j].Name })
	aliases := idx.Aliases[q.ModelID]
	matched := []matchedQuote{}
	for i, r := range idx.Rows {
		s := idx.Sites[r.SiteID]
		if r.suppressed && q.OfferID == "" {
			continue
		}
		if (q.SiteID != "" && r.SiteID != q.SiteID) || (q.OfferID != "" && r.ID != q.OfferID && !(q.Version == idx.Version && q.OfferID == r.CatalogOfferID)) || (q.Kind != "" && q.Kind != "all" && s.ProviderKind != q.Kind) || (q.Billing != "" && q.Billing != "all" && q.Billing != r.Billing) {
			continue
		}
		if q.ModelID == "" && q.OfferID == "" && q.SiteID == "" && q.Kind == "" && !slices.Contains(channelDirectoryKinds, s.ProviderKind) {
			continue
		}
		if q.ModelID != "" && r.ModelID != q.ModelID && r.CanonicalModelID != q.ModelID {
			if !slices.Contains(aliases.IDs, r.ModelID) && (aliases.CanonicalModelID == "" || aliases.CanonicalModelID != r.CanonicalModelID) {
				continue
			}
			r.ComparisonEligible = r.ComparisonEligible && aliases.ConfigurationMatched
		}
		if len(q.Terms) > 0 {
			hay := strings.ToLower(strings.Join([]string{r.ModelName, r.SourceModelID, r.CanonicalModelID, r.DeveloperName, s.Name, r.Group}, " "))
			if !slicesContainsText(hay, q.Terms) {
				continue
			}
		}
		price := q.price(r)
		if price != nil {
			out.ComparableCount++
		}
		matched = append(matched, matchedQuote{i, price, r.ComparisonEligible})
	}
	sort.SliceStable(matched, func(i, j int) bool {
		x, y := matched[i], matched[j]
		a, b := idx.Rows[x.pos], idx.Rows[y.pos]
		if (x.price == nil) != (y.price == nil) {
			return x.price != nil
		}
		if x.price != nil && *x.price != *y.price {
			return *x.price < *y.price
		}
		// In directory order, concrete, first-party offers precede availability-only access and secondary catalogs.
		priority := func(r channelQuote) int {
			if r.SourceAuthority != "first_party" {
				return 3
			}
			switch r.Billing {
			case "token", "request":
				return 0
			case "rule":
				return 1
			default:
				return 2
			}
		}
		pa, pb := priority(a), priority(b)
		if pa != pb {
			return pa < pb
		}
		if a.observedTime != b.observedTime {
			return a.observedTime > b.observedTime
		}
		if a.ModelName != b.ModelName {
			return a.ModelName < b.ModelName
		}
		if a.SiteID != b.SiteID {
			return a.SiteID < b.SiteID
		}
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		return a.ID < b.ID
	})
	out.Total = len(matched)
	pages := max(1, (len(matched)+q.Size-1)/q.Size)
	out.Page = min(q.Page, pages)
	estimate := q
	estimate.Sort = "estimate"
	start := (out.Page - 1) * q.Size
	for _, match := range matched[start:min(start+q.Size, len(matched))] {
		r := idx.Rows[match.pos]
		r.ComparisonEligible = match.eligible
		s := idx.Sites[r.SiteID]
		row := channelQuoteRow{channelQuote: r, SiteName: s.Name, ProviderKind: s.ProviderKind, WebsiteURL: s.WebsiteURL, PricingURL: firstQuoteText(r.OfferPricingURL, s.PricingURL), LogoURL: s.LogoURL, UsageURL: s.UsageURL}
		if q.Input != nil && q.Output != nil {
			row.EstimatedCost = estimate.price(r)
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}

func slicesContainsText(hay string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(hay, term) {
			return false
		}
	}
	return true
}

type channelQuoteCache struct {
	mu       sync.Mutex
	revision string
	index    *channelQuoteIndex
}

func (h *httpHandler) readChannelQuoteIndex(ctx context.Context) (*channelQuoteIndex, error) {
	revision, err := h.service.readRevision(ctx)
	if err != nil {
		return nil, err
	}
	cache := &h.quoteCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if revision != "" && cache.index != nil && cache.revision == revision {
		return cache.index, nil
	}
	// Reuse the admitted publication already warmed for model pages and details.
	publication, err := h.service.readPublication(ctx, revision)
	if err != nil {
		return nil, err
	}
	index := buildChannelQuoteIndex(publication.catalog)
	if revision != "" {
		cache.index, cache.revision = index, revision
	}
	return index, nil
}

func (h *httpHandler) channelQuotes(c *gin.Context) {
	idx, err := h.readChannelQuoteIndex(c.Request.Context())
	if !catalogResponseReady(c, err) {
		return
	}
	c.JSON(http.StatusOK, idx.page(readQuoteQuery(c.Request.URL.Query())))
}
