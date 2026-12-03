package tokencenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// A publication is immutable. Build the indices once for that snapshot, so a
// model request reads one model, its explicit quote relations and its board row.
// Keep the full source evidence for detail, independently of slim list DTOs.
type catalogPublication struct {
	catalog       Catalog
	modelByID     map[string]*Model
	siteByID      map[string]*Site
	offersByModel map[string][]*Offer
	references    referenceOffers
	rowsByBoard   map[string]map[string]RankedEntry
	overviews     map[string]Ranking
	boardsMu      sync.Mutex
	pages         map[string]*modelPageIndex
}

func newCatalogPublication(c Catalog) *catalogPublication {
	p := &catalogPublication{
		catalog: c, modelByID: make(map[string]*Model, len(c.Models)), siteByID: make(map[string]*Site, len(c.Sites)),
		offersByModel: make(map[string][]*Offer), references: publishedReferenceOffers(c.Offers),
		rowsByBoard: make(map[string]map[string]RankedEntry), overviews: make(map[string]Ranking), pages: make(map[string]*modelPageIndex),
	}
	for i := range c.Models {
		p.modelByID[c.Models[i].ID] = &c.Models[i]
	}
	for i := range c.Sites {
		p.siteByID[c.Sites[i].ID] = &c.Sites[i]
	}
	for i := range c.Offers {
		o := &c.Offers[i]
		p.offersByModel[o.ModelID] = append(p.offersByModel[o.ModelID], o)
	}
	for key, ranking := range c.Rankings {
		rows := make(map[string]RankedEntry, len(ranking.Entries)+len(ranking.Excluded))
		for _, e := range ranking.Excluded {
			e.Rank, e.Score = nil, nil
			rows[rankedModelID(e)] = e
		}
		for _, e := range ranking.Entries {
			rows[rankedModelID(e)] = e
		}
		p.rowsByBoard[key] = rows
		entries, excluded := len(ranking.Entries), len(ranking.Excluded)
		included := false
		ranking.EntryCount, ranking.ExcludedCount, ranking.DetailsIncluded = &entries, &excluded, &included
		ranking.Entries, ranking.Excluded = []RankedEntry{}, nil
		p.overviews[key] = ranking
	}
	return p
}

type publicationReader struct {
	mu       sync.Mutex
	revision string
	current  *catalogPublication
}

func (s *Service) readPublication(ctx context.Context, revision string) (*catalogPublication, error) {
	// Stores without durable revision markers always go through the admission path.
	// Vocabulary refreshes independently of catalog facts. Attach it on response.
	revision, _, _ = strings.Cut(revision, "\x00")
	reader := &s.publications
	reader.mu.Lock()
	defer reader.mu.Unlock()
	if revision != "" && reader.current != nil && reader.revision == revision {
		return reader.current, nil
	}
	catalog, err := s.frozenCatalog(ctx)
	if err != nil {
		return nil, err
	}
	publication := newCatalogPublication(catalog)
	if revision != "" {
		reader.current, reader.revision = publication, revision
	}
	return publication, nil
}

// SQLStore.Save normalized and validated the persisted document. For the
// publication index we decode it once. Imports and Chaos sync still use the
// complete original admission and normalization paths before they can save.
func (s *Service) frozenCatalog(ctx context.Context) (Catalog, error) {
	store, ok := s.store.(*SQLStore)
	if !ok {
		return s.Catalog(ctx)
	}
	var snap Snapshot
	var data []byte
	err := store.db.QueryRowContext(ctx, `SELECT catalog, source_url, access_status FROM tokencenter_catalog WHERE id = 1`).Scan(&data, &snap.SourceURL, &snap.AccessStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return Catalog{}, ErrEmpty
	}
	if err != nil {
		return Catalog{}, err
	}
	if snap.AccessStatus == 0 {
		if err = json.Unmarshal(data, &snap.Catalog); err != nil {
			return Catalog{}, err
		}
	}
	if err = s.checkPublicationAccess(snap); err != nil {
		return Catalog{}, err
	}
	return s.present(snap.Catalog)
}

func (s *Service) warmReadPublication(ctx context.Context) {
	revision, err := s.readRevision(ctx)
	if err != nil || revision == "" {
		return
	}
	p, err := s.readPublication(ctx, revision)
	if err != nil {
		return
	}
	// The published default paths are ready before the first interactive request.
	for key := range p.catalog.Rankings {
		switch {
		case strings.HasPrefix(key, "value-"):
			p.searchRows("value", key)
		case key != "providers" && key != "relays":
			p.searchRows("ability", key)
		}
	}
	if _, ok := p.catalog.Rankings["intelligence"]; ok {
		p.searchRows("price", "intelligence")
	}
}

func (p *catalogPublication) shell() Catalog {
	c := p.catalog
	return Catalog{Admission: c.Admission, Version: c.Version, UpdatedAt: c.UpdatedAt, Source: c.Source, Demo: c.Demo, RankingAuthority: c.RankingAuthority, SourceSnapshot: c.SourceSnapshot, DefaultRanking: c.DefaultRanking, CollectionVocabulary: c.CollectionVocabulary, Models: []Model{}, Sites: []Site{}, Offers: []Offer{}}
}

func resourceDomain(slug string) string {
	for _, domain := range []string{"compute", "hardware", "vpn"} {
		if strings.HasPrefix(slug, "tc-"+domain) {
			return domain
		}
	}
	if strings.HasPrefix(slug, "tc-digital") {
		return "digital-services"
	}
	return ""
}

func isCatalogPage(view string) bool {
	switch view {
	case "home", "shell", "admin", "suppliers", "official-api", "compare", "official-prices", "regional-prices", "compute", "hardware", "vpn", "digital-services":
		return true
	}
	return false
}

func (p *catalogPublication) page(view string) Catalog {
	c := p.catalog
	out := p.shell()
	switch view {
	case "admin":
		out.Summary = summarizeCatalog(c)
		for _, model := range c.Models {
			out.Models = append(out.Models, Model{ID: model.ID, Name: model.Name})
		}
		for _, site := range c.Sites {
			if site.ProviderKind == "relay" {
				out.Sites = append(out.Sites, Site{ID: site.ID, Name: site.Name, ProviderKind: site.ProviderKind, Website: site.Website})
			}
		}
		for _, resource := range c.Resources {
			if resourceDomain(resource.CollectionSlug) != "" {
				out.Resources = append(out.Resources, ResourceOffer{EntityID: resource.EntityID, Name: resource.Name, CollectionSlug: resource.CollectionSlug})
			}
		}
	case "compare":
		for _, model := range c.Models {
			out.Models = append(out.Models, comparisonModel(model))
		}
	case "home":
		key := "modeldial"
		if _, ok := c.Rankings[key]; !ok {
			key = selectedModelBoardKey(c, "")
		}
		board := c.Rankings[key]
		home := &HomeProjection{Models: []Model{}, Relays: firstRankedRelays(projectRelayBoard(c))}
		for _, row := range board.Entries {
			if row.Rank == nil {
				continue
			}
			if model := p.modelByID[rankedModelID(row)]; model != nil {
				m := *model
				m.Rank, m.Score = row.Rank, row.Score
				m.Evaluations, m.Billing, m.Admission = nil, nil, nil
				home.Models = append(home.Models, m)
				if len(home.Models) == 5 {
					break
				}
			}
		}
		out.Home, out.Summary, out.Platforms, out.Rankings = home, c.Summary, c.Platforms, p.overviews
		out.RegionalSubscriptions = c.RegionalSubscriptions
		// The homepage displays the first two published offers in each poster.
		counts := map[string]int{}
		for _, r := range c.Resources {
			if counts[r.CollectionSlug] < 2 {
				out.Resources = append(out.Resources, r)
				counts[r.CollectionSlug]++
			}
		}
	case "regional-prices":
		out.RegionalSubscriptions = c.RegionalSubscriptions
	case "official-prices":
		out.OfficialSubscriptions = c.OfficialSubscriptions
	case "suppliers":
		// The supplier shelf consumes published compute offers independently of a
		// merchant's admission to the directory. Preserve the same offer projection.
		out.Resources = p.page("compute").Resources
	case "shell":
	default:
		for _, row := range c.Resources {
			if resourceDomain(row.CollectionSlug) == view {
				out.Resources = append(out.Resources, row)
			}
		}
		for key, rank := range c.Rankings {
			if resourceDomain(rank.Slug) == view || resourceDomain(rank.Topic) == view {
				if out.Rankings == nil {
					out.Rankings = make(map[string]Ranking)
				}
				out.Rankings[key] = rank
			}
		}
	}
	return out
}

func (p *catalogPublication) projectedModel(raw *Model, key string) Model {
	m := *raw
	m.ValueScore, m.ReferenceOfferID, m.ReferenceOffer = nil, "", nil
	m = projectCatalogOffer(m, p.references)
	if _, ok := p.catalog.Rankings[key]; ok {
		m.Rank, m.Score = nil, nil
		if row, ok := p.rowsByBoard[key][raw.ID]; ok {
			m.Rank, m.Score = row.Rank, row.Score
			m = projectValueScore(m, row.Metadata, p.references)
		}
	}
	return m
}

func (p *catalogPublication) modelDetail(id, key string) (Catalog, bool) {
	raw := p.modelByID[id]
	if raw == nil {
		return Catalog{}, false
	}
	c := p.shell()
	key = selectedModelBoardKey(p.catalog, key)
	m := p.projectedModel(raw, key)
	c.Models = []Model{m}
	c.Rankings, c.RankingKey = p.overviews, key
	seenOffers, seenSites := map[string]bool{}, map[string]bool{}
	add := func(o *Offer) {
		if o == nil || seenOffers[o.ID] {
			return
		}
		seenOffers[o.ID] = true
		c.Offers = append(c.Offers, *o)
		if site := p.siteByID[o.SiteID]; site != nil && !seenSites[site.ID] {
			seenSites[site.ID] = true
			c.Sites = append(c.Sites, *site)
		}
	}
	for _, offer := range p.offersByModel[id] {
		add(offer)
	}
	for _, alias := range m.QuoteModelIDs {
		for _, offer := range p.offersByModel[alias] {
			add(offer)
		}
	}
	add(m.ReferenceOffer)
	add(m.CatalogOffer)
	return c, true
}

// The compare page needs the selectable inventory, source-native token prices
// and ModelDial dimensions. Per-channel quotes and full evaluations stay in detail.
func comparisonModel(m Model) Model {
	tags := m.Tags
	if tags == nil {
		tags = []string{}
	}
	out := Model{ID: m.ID, Name: m.Name, DisplayName: m.DisplayName, DeveloperName: m.DeveloperName, DeveloperLogoURL: m.DeveloperLogoURL, Description: m.Description, Context: m.Context, Input: m.Input, Output: m.Output, Tags: tags}
	if d := m.ModelDial; d != nil {
		out.ModelDial = &Evaluation{Score: d.Score, ReasoningEffort: d.ReasoningEffort, Dimensions: d.Dimensions}
	}
	return out
}

func (p *catalogPublication) officialAPI(key, id string) Catalog {
	out := p.shell()
	key = selectedModelBoardKey(p.catalog, key)
	out.RankingKey = key
	board, ranked := p.overviews[key]
	if ranked {
		out.Rankings = map[string]Ranking{key: board}
	}
	source := p.catalog
	if id != "" {
		model := p.modelByID[id]
		if model == nil {
			return out
		}
		source = Catalog{Demo: p.catalog.Demo, Models: []Model{*model}, Sites: p.catalog.Sites}
		for _, offer := range p.offersByModel[id] {
			source.Offers = append(source.Offers, *offer)
		}
	}
	for _, m := range projectOfficialModels(source) {
		row := Model{ID: m.ID, Name: m.Name, DisplayName: m.DisplayName, Provider: m.Provider, DeveloperName: m.DeveloperName, DeveloperLogoURL: m.DeveloperLogoURL, SourceModelID: m.SourceModelID, CanonicalModelID: m.CanonicalModelID, Input: m.Input, Output: m.Output, Context: m.Context, SourceURL: m.SourceURL, QuoteID: m.QuoteID, QuotePeriod: m.QuotePeriod, QuoteTimeZone: m.QuoteTimeZone, ObservedAt: m.ObservedAt, Benchmarks: m.Benchmarks, Rank: m.Rank, Score: m.Score}
		if d := m.ModelDial; d != nil {
			row.ModelDial = &Evaluation{Score: d.Score, ScoreUnit: d.ScoreUnit, SourceURL: d.SourceURL}
		}
		if ranked {
			result := p.rowsByBoard[key][m.ID]
			row.Rank, row.Score = result.Rank, result.Score
		}
		out.OfficialModels = append(out.OfficialModels, row)
	}
	return out
}
