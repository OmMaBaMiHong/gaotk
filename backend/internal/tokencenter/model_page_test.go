package tokencenter

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

func TestPublishedPagesPreserveBoardOrderFacetsAndExplicitOffers(t *testing.T) {
	tag := TagReference{TagID: "34", Slug: "tools", Name: "Tools", Relation: "capability", Dimension: "capability", Revision: 1}
	c := Catalog{Version: "sample:1", RankingAuthority: "chaos", DefaultRanking: "ability", Models: []Model{}, Sites: []Site{{ID: "s", Name: "Site"}, {ID: "m", Name: "Independent", ProviderKind: "manufacturer", ProviderKey: "independent"}}, Offers: []Offer{{ID: "native", ModelID: "27", SiteID: "s", Input: ptr(9.0)}, {ID: "alias-rate", ModelID: "26", SiteID: "s", Input: ptr(1.0)}}, Resources: []ResourceOffer{{EntityID: "r", CollectionSlug: "tc-vpn-static"}, {EntityID: "g", CollectionSlug: "tc-compute-gpu"}}, Rankings: map[string]Ranking{"ability": {Entries: []RankedEntry{{EntityID: "27", Rank: ptr(1), Score: ptr(0.0)}}}, "value-a": {Entries: []RankedEntry{{EntityID: "27", Rank: ptr(1), Score: ptr(0.0)}}}, "resources": {Slug: "tc-vpn-static", Entries: []RankedEntry{{EntityID: "r", Rank: ptr(2)}}}}}
	for i := 1; i <= 27; i++ {
		m := Model{ID: fmt.Sprint(i), Name: fmt.Sprintf("entry %02d", i), DeveloperID: "dev"}
		if i == 27 {
			m.Name = "Special case"
			m.QuoteModelIDs = []string{"26"}
			m.TagRefs = []TagReference{tag}
			m.Modalities = &ModelModalities{Input: []string{"image", "text"}}
			m.Context = ptr(150000.0)
			m.Evaluations = []Evaluation{{BenchmarkID: "full"}}
		}
		c.Models = append(c.Models, m)
	}
	p := newCatalogPublication(c)
	read := func(view, key, params string) Catalog {
		q, _ := url.ParseQuery(params)
		return p.modelPage(view, key, q)
	}
	page := read("ability", "ability", "page=1")
	if page.ModelPage.Inventory != 27 || page.ModelPage.Total != 27 || page.ModelPage.Scored != 1 || len(page.Models) != 24 || page.Models[0].ID != "27" || len(page.ModelPage.Tags) != 1 || len(page.ModelPage.Developers) != 2 || len(page.Models[0].Evaluations) != 0 {
		t.Fatal("lost complete facets, rank, paging or detail isolation", page.ModelPage)
	}
	if got := read("ability", "ability", "page=2"); len(got.Models) != 3 || len(got.Offers) != 1 || got.Offers[0].ID != "alias-rate" {
		t.Fatal("page should only carry related offers")
	}
	for _, q := range []string{"page=1&scored=1", "page=1&scored=auto", "page=1&q=speciaL&developer=dev&tag=34&capability=context-128k&modality=multimodal"} {
		got := read("ability", "ability", q)
		if got.ModelPage.Total != 1 || got.Models[0].ID != "27" || len(got.Offers) != 2 {
			t.Fatal(q, got.ModelPage)
		}
	}
	if got := read("ability", "ability", "page=1&q=entry&scored=auto"); got.ModelPage.Total != 26 {
		t.Fatal("search removed unscored rows")
	}
	if got := read("value", "value-a", "page=1&scored=auto"); got.ModelPage.Total != 27 || got.ModelPage.Scored != 0 {
		t.Fatal("missing valueScore silently counted as scored")
	}
	if got := read("price", "ability", "page=1&sort=input"); got.Models[0].ID != "26" || got.Models[1].ID != "27" {
		t.Fatal("wrong native-price order or null sorting")
	}
	d, ok := p.modelDetail("27", "ability")
	if !ok || len(d.Models) != 1 || len(d.Sites) != 1 || len(d.Offers) != 2 || len(d.Models[0].Evaluations) != 1 || d.Models[0].Score == nil || *d.Models[0].Score != 0 {
		t.Fatal("detail lost rank, evidence or quote relations")
	}
	if _, ok = p.modelDetail("missing", "ability"); ok {
		t.Fatal("unexpected model")
	}
	if r := p.page("vpn"); len(r.Models) != 0 || len(r.Resources) != 1 || r.Resources[0].EntityID != "r" || len(r.Rankings) != 1 || *r.Rankings["resources"].Entries[0].Rank != 2 {
		t.Fatal("resource view mixed domains or dropped the published rank")
	}
	if shell := p.page("shell"); shell.Version != c.Version || len(shell.Resources) != 0 || len(shell.Models) != 0 {
		t.Fatal("shell leaked rows")
	}
}

func TestPagedConditionalReadHonorsDurableWithdrawal(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := testService(t, NewSQLStore(db), "")
	route := gin.New()
	RegisterRoutes(route.Group("/v"), route.Group("/admin"), service)
	fixture := fixture(t)
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	marker := regexp.QuoteMeta("SELECT xmin::text, access_status FROM tokencenter_catalog WHERE id = 1")
	revision := func(value string, status int) {
		mock.ExpectQuery(marker).WillReturnRows(sqlmock.NewRows([]string{"xmin", "access_status"}).AddRow(value, status))
	}
	hit := func(path, etag string) *httptest.ResponseRecorder {
		q := httptest.NewRequest("GET", path, nil)
		q.Header.Set("If-None-Match", etag)
		out := httptest.NewRecorder()
		route.ServeHTTP(out, q)
		return out
	}
	p := "/v/tokencenter/catalog?view=browse&board=ability&page=1"
	revision("1", 0)
	mock.ExpectQuery("SELECT catalog, source_url").WillReturnRows(sqlmock.NewRows([]string{"catalog", "source_url", "access_status"}).AddRow(data, "", 0))
	first := hit(p, "")
	if first.Code != 200 || first.Header().Get("ETag") == "" {
		t.Fatal(first.Code, first.Body.String())
	}
	revision("1", 0)
	next := hit(p, first.Header().Get("ETag"))
	if next.Code != 304 || next.Body.Len() != 0 {
		t.Fatal("conditional poll transferred the page")
	}
	// Even when a small catalog clamps both requests to the same page,
	// a validator from another URL may not skip the requested page response.
	revision("1", 0)
	other := hit(p+"&q=", first.Header().Get("ETag"))
	if other.Code != 200 || other.Header().Get("ETag") == first.Header().Get("ETag") {
		t.Fatal("page validators were shared across query variants")
	}
	firstModel := "/v/tokencenter/models/" + fixture.Models[0].ID
	detailURL := firstModel + "?view=detail"
	revision("1", 0)
	initial := hit(detailURL, "")
	detailTag := initial.Header().Get("ETag")
	if initial.Code != 200 || detailTag == "" {
		t.Fatal("detail missing validator", initial.Code)
	}
	revision("1", 0)
	if cached := hit(detailURL, detailTag); cached.Code != 304 || cached.Body.Len() != 0 {
		t.Fatal("unchanged detail transferred data", cached.Code)
	}
	for _, different := range []string{firstModel, detailURL + "&ranking=other", "/v/tokencenter/models/" + fixture.Models[1].ID + "?view=detail"} {
		revision("1", 0)
		response := hit(different, detailTag)
		if response.Code != 200 || response.Header().Get("ETag") == detailTag {
			t.Fatal("detail validator accepted across representations", different)
		}
	}
	revision("2", 0)
	mock.ExpectQuery("SELECT catalog, source_url").WillReturnRows(sqlmock.NewRows([]string{"catalog", "source_url", "access_status"}).AddRow(data, "", 0))
	if updated := hit(detailURL, detailTag); updated.Code != 200 || updated.Header().Get("ETag") == detailTag {
		t.Fatal("republished snapshot used an earlier detail validator")
	}
	for _, code := range []int{409, 410} {
		revision("3", code)
		if denied := hit(detailURL, detailTag); denied.Code != 503 || denied.Header().Get("ETag") != "" {
			t.Fatal("denied detail acknowledged client validator", code)
		}
	}
	for _, path := range []string{p, "/v/tokencenter/models/" + fixture.Models[0].ID + "?view=detail", "/v/tokencenter/catalog?view=browse&board=shell"} {
		revision("2", 410)
		got := hit(path, first.Header().Get("ETag"))
		if got.Code != 503 {
			t.Fatal("withdrawn publication reused", path, got.Code)
		}
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOfficialAPIAndComparisonUseTheirPublishedFields(t *testing.T) {
	rank, score := 2, 83.0
	c := Catalog{Version: "published", DefaultRanking: "modeldial", Models: []Model{{ID: "A", Name: "Model", Input: ptr(7.0), Description: "Text tasks", ModelDial: &Evaluation{Score: &score, Dimensions: &EvaluationDimensions{Backend: &score}, ReasoningEffort: "high"}, Evaluations: []Evaluation{{BenchmarkID: "history"}}}, {ID: "B", Name: "Other"}}, Sites: []Site{{ID: "vendor", ProviderKind: "manufacturer"}, {ID: "relay", ProviderKind: "relay"}}, Offers: []Offer{
		{ID: "day", ModelID: "A", SiteID: "vendor", SourceAuthority: "first_party", Input: ptr(3.0), SourceURL: "https://example.com/rates", Condition: json.RawMessage(`{"period":"day","timeZone":"UTC"}`)},
		{ID: "night", ModelID: "A", SiteID: "vendor", SourceAuthority: "first_party", Output: ptr(4.0), Condition: json.RawMessage(`{"period":"night"}`)},
		{ID: "resold", ModelID: "A", SiteID: "relay", SourceAuthority: "first_party", Input: ptr(2.0)},
		{ID: "other", ModelID: "B", SiteID: "vendor", SourceAuthority: "first_party"},
	}, Rankings: map[string]Ranking{"modeldial": {Topic: "modeldial", Entries: []RankedEntry{{EntityID: "A", Rank: &rank, Score: &score}}}}}
	p := newCatalogPublication(c)
	all := p.officialAPI("", "")
	if len(all.OfficialModels) != 3 || all.RankingKey != "modeldial" || all.Rankings[all.RankingKey].Topic != "modeldial" || len(all.Offers) != 0 || len(all.Models) != 0 {
		t.Fatal("official projection mixed inventory or quotes", all)
	}
	detail := p.officialAPI("", "A")
	if len(detail.OfficialModels) != 2 {
		t.Fatal("tariff variants collapsed")
	}
	day := detail.OfficialModels[0]
	if day.QuoteID != "day" || day.QuotePeriod != "day" || day.QuoteTimeZone != "UTC" || day.SourceURL != "https://example.com/rates" || day.Input == nil || *day.Input != 3 || day.Rank == nil || *day.Rank != 2 || day.ModelDial == nil {
		t.Fatal("lost time window, price, source or benchmark", day)
	}
	if got := p.officialAPI("", "unlisted"); len(got.OfficialModels) != 0 {
		t.Fatal("unknown ID should not return other tariffs")
	}
	compare := p.page("compare")
	if len(compare.Models) != 2 || len(compare.Offers) != 0 || len(compare.Sites) != 0 || len(compare.Models[0].Evaluations) != 0 || compare.Models[0].Tags == nil || compare.Models[0].Description != "Text tasks" || *compare.Models[0].Input != 7 || *compare.Models[0].ModelDial.Dimensions.Backend != 83 || compare.Models[0].ModelDial.ReasoningEffort != "high" {
		t.Fatal("comparison lost native model fields or fetched full quote data")
	}
}
