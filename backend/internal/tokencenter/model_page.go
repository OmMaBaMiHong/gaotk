package tokencenter

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

const modelPageSize = 24

type modelPageMetrics struct {
	HasHeat    bool `json:"hasHeat"`
	HasInput   bool `json:"hasInput"`
	HasOutput  bool `json:"hasOutput"`
	HasContext bool `json:"hasContext"`
	HasLatency bool `json:"hasLatency"`
	HasSuccess bool `json:"hasSuccess"`
}
type developerChoice struct {
	ID   string `json:"developerId"`
	Name string `json:"developerName"`
	Logo string `json:"developerLogoUrl,omitempty"`
}
type ModelPageInfo struct {
	Total       int               `json:"total"`
	Scored      int               `json:"scored"`
	Inventory   int               `json:"inventory"`
	Page        int               `json:"page"`
	Tags        []TagReference    `json:"tags"`
	Developers  []developerChoice `json:"developers"`
	Metrics     modelPageMetrics  `json:"metrics"`
	DefaultSort string            `json:"defaultSort"`
}

type modelSearchRow struct {
	model                                 *Model
	search                                string
	scored                                bool
	rank                                  *int
	input, output, heat, latency, success *float64
}
type modelPageIndex struct {
	hasScores bool
	rows      []modelSearchRow
	info      ModelPageInfo
}

func isModelPage(view string) bool { return view == "value" || view == "ability" || view == "price" }

func filterableTag(t TagReference) bool {
	if t.TagID == "" || t.TagID[0] == '0' || strings.Trim(t.TagID, "0123456789") != "" || t.Name == "" || t.Slug == "" || t.Revision <= 0 {
		return false
	}
	switch t.Dimension {
	case "subject_type":
		return t.Relation == "classified_as"
	case "capability":
		return t.Relation == "capability"
	}
	return t.Relation != "about"
}
func hasModelTag(m *Model, id string) bool {
	for _, t := range m.TagRefs {
		if t.TagID == id && filterableTag(t) {
			return true
		}
	}
	return false
}
func matchesModality(m *Model, slug string) bool {
	if slug == "" {
		return true
	}
	for _, t := range m.TagRefs {
		if t.Slug == slug && t.Relation == "classified_as" {
			return true
		}
	}
	if m.Modalities == nil {
		return false
	}
	text, rich := false, false
	for _, values := range [][]string{m.Modalities.Input, m.Modalities.Output} {
		for _, value := range values {
			if slug == "tc-modality-"+value {
				return true
			}
			if value == "text" {
				text = true
			}
			if value == "image" || value == "video" || value == "audio" {
				rich = true
			}
		}
	}
	return (slug == "text" && text && !rich) || (slug == "multimodal" && rich)
}

func (p *catalogPublication) searchRows(view, key string) *modelPageIndex {
	// Only published board identifiers can become keys; free text, filters and
	// page numbers never allocate cache entries. The index expires with the publication.
	p.boardsMu.Lock()
	defer p.boardsMu.Unlock()
	indexKey := view + "\x00" + key
	if index := p.pages[indexKey]; index != nil {
		return index
	}
	idx := &modelPageIndex{info: ModelPageInfo{Tags: []TagReference{}, Developers: []developerChoice{}}}
	tags := map[string]TagReference{}
	developers := map[string]developerChoice{}
	addDeveloper := func(id, name, logo string) {
		if id != "" {
			if current, ok := developers[id]; !ok || current.Logo == "" && logo != "" {
				developers[id] = developerChoice{id, cmp.Or(name, id), logo}
			}
		}
	}
	for _, s := range p.catalog.Sites {
		if s.ProviderKind == "manufacturer" {
			addDeveloper(s.ProviderKey, s.Name, s.LogoURL)
		}
	}
	seen := map[string]bool{}
	add := func(raw *Model) {
		if raw == nil || seen[raw.ID] {
			return
		}
		seen[raw.ID] = true
		m := p.projectedModel(raw, key)
		row := modelSearchRow{model: raw, rank: m.Rank, search: strings.ToLower(cmp.Or(m.DisplayName, m.Name) + " " + cmp.Or(m.DeveloperName, m.Provider) + " " + m.Description)}
		var measures struct {
			Heat, Volume, TTFTMs, SuccessRate *float64
			ReferenceOfferID                  string
		}
		_ = json.Unmarshal(m.ValueScore, &measures)
		row.heat, row.latency, row.success = measures.Heat, measures.TTFTMs, measures.SuccessRate
		if row.heat == nil {
			row.heat = measures.Volume
		}
		row.scored = m.Score != nil && (view == "ability" || view == "value" && len(m.ValueScore) > 0 && string(m.ValueScore) != "null")
		prefer := cmp.Or(measures.ReferenceOfferID, m.ReferenceOfferID)
		if view == "price" {
			prefer = ""
		}
		if prefer == "" && m.CatalogOffer != nil {
			prefer = m.CatalogOffer.ID
		}
		var display *Offer
		hasInput, hasOutput := false, false
		consider := func(o *Offer) {
			if o == nil || p.siteByID[o.SiteID] == nil {
				return
			}
			hasInput = hasInput || o.Input != nil
			hasOutput = hasOutput || o.Output != nil
			if (o.Input != nil || o.Output != nil) && (display == nil || o.ID == prefer) {
				display = o
			}
		}
		for _, o := range p.offersByModel[m.ID] {
			consider(o)
		}
		for _, alias := range m.QuoteModelIDs {
			for _, o := range p.offersByModel[alias] {
				consider(o)
			}
		}
		consider(m.ReferenceOffer)
		consider(m.CatalogOffer)
		if display != nil {
			row.input, row.output = display.Input, display.Output
		}
		mt := &idx.info.Metrics
		mt.HasInput = mt.HasInput || hasInput
		mt.HasOutput = mt.HasOutput || hasOutput
		mt.HasHeat = mt.HasHeat || row.heat != nil
		mt.HasContext = mt.HasContext || m.Context != nil
		mt.HasLatency = mt.HasLatency || row.latency != nil
		mt.HasSuccess = mt.HasSuccess || row.success != nil
		for _, t := range m.TagRefs {
			if filterableTag(t) {
				tags[t.TagID] = t
			}
		}
		addDeveloper(m.DeveloperID, m.DeveloperName, m.DeveloperLogoURL)
		idx.hasScores = idx.hasScores || row.scored
		idx.rows = append(idx.rows, row)
	}
	// Preserve publication order for equal or absent sort metrics.
	for _, entry := range p.catalog.Rankings[key].Entries {
		add(p.modelByID[rankedModelID(entry)])
	}
	for i := range p.catalog.Models {
		add(&p.catalog.Models[i])
	}
	for _, t := range tags {
		idx.info.Tags = append(idx.info.Tags, t)
	}
	slices.SortFunc(idx.info.Tags, func(a, b TagReference) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.TagID, b.TagID)) })
	for _, d := range developers {
		idx.info.Developers = append(idx.info.Developers, d)
	}
	slices.SortFunc(idx.info.Developers, func(a, b developerChoice) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) })
	idx.info.Inventory = len(idx.rows)
	idx.info.DefaultSort = "rank"
	if view == "price" {
		idx.info.DefaultSort = "input"
	} else if idx.info.Metrics.HasHeat {
		idx.info.DefaultSort = "heat"
	}
	if _, ok := p.catalog.Rankings[key]; ok {
		p.pages[indexKey] = idx
	}
	return idx
}

func (r *modelSearchRow) matches(q url.Values, needle string) bool {
	m := r.model
	dev, tag, capability := q.Get("developer"), q.Get("tag"), q.Get("capability")
	if (dev != "" && m.DeveloperID != dev) || (tag != "" && !hasModelTag(m, tag)) || !matchesModality(m, q.Get("modality")) || !strings.Contains(r.search, needle) {
		return false
	}
	if capability == "context-128k" {
		return m.Context != nil && *m.Context >= 128000
	}
	return capability == "" || hasModelTag(m, capability)
}
func knownNumber[T cmp.Ordered](a, b *T, descending bool) int {
	if a == nil {
		if b == nil {
			return 0
		}
		return 1
	}
	if b == nil {
		return -1
	}
	n := cmp.Compare(*a, *b)
	if descending {
		return -n
	}
	return n
}
func modelRowOrder(a, b *modelSearchRow, field string) int {
	switch field {
	case "input":
		return knownNumber(a.input, b.input, false)
	case "output":
		return knownNumber(a.output, b.output, false)
	case "context":
		return knownNumber(a.model.Context, b.model.Context, true)
	case "latency":
		return knownNumber(a.latency, b.latency, false)
	case "success":
		return knownNumber(a.success, b.success, true)
	case "heat":
		return knownNumber(a.heat, b.heat, true)
	}
	return knownNumber(a.rank, b.rank, false)
}

func (p *catalogPublication) modelPage(view, key string, q url.Values) Catalog {
	key = selectedModelBoardKey(p.catalog, key)
	idx := p.searchRows(view, key)
	info := idx.info
	needle := strings.ToLower(q.Get("q"))
	unfiltered := needle == "" && q.Get("developer") == "" && q.Get("tag") == "" && q.Get("modality") == "" && q.Get("capability") == ""
	onlyScored := view != "price" && (q.Get("scored") == "1" || q.Get("scored") == "auto" && idx.hasScores && unfiltered)
	matches := make([]*modelSearchRow, 0, len(idx.rows))
	for i := range idx.rows {
		r := &idx.rows[i]
		if !r.matches(q, needle) || onlyScored && !r.scored {
			continue
		}
		if r.scored {
			info.Scored++
		}
		matches = append(matches, r)
	}
	sortField := cmp.Or(q.Get("sort"), info.DefaultSort)
	sort.SliceStable(matches, func(i, j int) bool { return modelRowOrder(matches[i], matches[j], sortField) < 0 })
	info.Total = len(matches)
	page, _ := strconv.Atoi(q.Get("page"))
	info.Page = min(max(page, 1), max(1, (len(matches)+modelPageSize-1)/modelPageSize))
	start := (info.Page - 1) * modelPageSize
	out := p.shell()
	out.ModelPage = &info
	out.RankingKey = key
	out.Rankings = p.overviews
	out.Summary = p.catalog.Summary
	sites, offers := map[string]bool{}, map[string]bool{}
	addSite := func(s Site) {
		if !sites[s.ID] {
			s.Admission = nil
			s.ChannelModels = nil
			out.Sites = append(out.Sites, s)
			sites[s.ID] = true
		}
	}
	for _, s := range p.catalog.Sites {
		if s.ProviderKind == "manufacturer" {
			addSite(s)
		}
	}
	for _, r := range matches[start:min(start+modelPageSize, len(matches))] {
		detail, _ := p.modelDetail(r.model.ID, key)
		m := detail.Models[0]
		m.Admission, m.Billing, m.Evaluations = nil, nil, nil
		m.ValueScore = browseValueScore(m.ValueScore)
		if m.ReferenceOffer != nil {
			q := browseOffer(*m.ReferenceOffer)
			m.ReferenceOffer = &q
		}
		if m.CatalogOffer != nil {
			q := browseOffer(*m.CatalogOffer)
			m.CatalogOffer = &q
		}
		out.Models = append(out.Models, m)
		for _, s := range detail.Sites {
			addSite(s)
		}
		for _, o := range detail.Offers {
			if !offers[o.ID] {
				offers[o.ID] = true
				out.Offers = append(out.Offers, browseOffer(o))
			}
		}
	}
	return out
}

func (h *httpHandler) serveModelPage(c *gin.Context) {
	revision, ok := h.readRevision(c)
	if !ok {
		return
	}
	p, err := h.service.readPublication(c.Request.Context(), revision)
	if !catalogResponseReady(c, err) {
		return
	}
	page := p.modelPage(c.Query("board"), c.Query("ranking"), c.Request.URL.Query())
	page.CollectionVocabulary, err = h.service.publishedVocabulary()
	if !catalogResponseReady(c, err) {
		return
	}
	entry, err := newCatalogCacheEntry(page)
	if catalogResponseReady(c, err) {
		entry.etag = fmt.Sprintf(`W/"%x"`, sha256.Sum256([]byte(c.Request.URL.Query().Encode()+"\x00"+entry.etag)))
		entry.serve(c, "PAGE")
	}
}
