package tokencenter

import (
	"encoding/json"
	"math"
	"net/url"
	"testing"
)

func TestChannelQuoteRowsUseModelSourceGroupAndPurpose(t *testing.T) {
	one, two, zero := 1.0, 2.0, 0.0
	no := false
	decision := SubjectGovernance{Admission: json.RawMessage(`{"contracts":{"published":{"comparison":true}}}`)}
	blocked := SubjectGovernance{Admission: json.RawMessage(`{"contracts":{"old":{"comparison":true}}}`)}
	c := Catalog{Version: "v1", Admission: &AdmissionContract{Datasets: []AdmissionDataset{{ContractHash: "published", Purposes: []string{"comparison"}}}}, Sites: []Site{{ID: "a", ProviderKind: "relay", SourceAuthority: "first_party", SourceURL: "https://a.test/api/pricing"}, {ID: "b", ProviderKind: "aggregator", SourceAuthority: "first_party"}, {ID: "app", ProviderKind: "third_party_app", SourceAuthority: "first_party", ChannelModels: []ChannelModel{{ID: "Model X", Name: "Model X"}}}}, Models: []Model{{ID: "10", Name: "Model X", CanonicalModelID: "acme/x"}, {ID: "11", Name: "Model X", CanonicalModelID: "acme/x"}, {ID: "12", Name: "Model X"}, {ID: "13", Name: "Model X benchmark", QuoteModelIDs: []string{"10"}, QuoteIdentityEvidence: &QuoteIdentityEvidence{CanonicalModelID: "acme/x", SourceURL: "https://bench.test/models", SHA256: "hash", ConfigurationMatched: &no}}}, Offers: []Offer{
		{ID: "a0", ModelID: "10", SiteID: "a", SourceModelID: "x", SourceAuthority: "first_party"},
		{ID: "a1", ModelID: "10", SiteID: "a", SourceModelID: "x", SourceAuthority: "first_party", Currency: "USD", Unit: "1M tokens", Input: &one, Output: &two, Condition: json.RawMessage(`{"group":"standard","enabled":true,"billingMode":"ratio"}`), SubjectGovernance: decision},
		{ID: "b0", ModelID: "11", SiteID: "b", SourceModelID: "other", SourceAuthority: "first_party", Currency: "USD", Unit: "1M tokens", Input: &zero, Output: &zero, SubjectGovernance: blocked},
		{ID: "req", ModelID: "12", SiteID: "a", SourceModelID: "x-native", SourceAuthority: "first_party", Currency: "USD", Unit: "1M tokens", Condition: json.RawMessage(`{"group":"image","billingMode":"request","requestPriceUsd":0.4}`), SubjectGovernance: decision},
		{ID: "app-secondary", ModelID: "10", SiteID: "app", SourceAuthority: "secondary", Input: &one, Output: &two},
	}}
	idx := buildChannelQuoteIndex(c)
	page := idx.page(readQuoteQuery(url.Values{"modelId": {"10"}, "sort": {"estimate"}, "inputTokens": {"1000000"}, "outputTokens": {"500000"}}))
	if page.Total != 2 || page.Rows[0].ID != "a1" || page.Rows[0].EstimatedCost == nil || *page.Rows[0].EstimatedCost != 2 || page.Rows[0].Group != "standard" || page.Rows[0].WebsiteURL != "https://a.test/" || page.Rows[1].ComparisonEligible || page.Rows[1].Input == nil || *page.Rows[1].Input != 0 {
		t.Fatalf("incorrect model scope or eligibility: %+v", page)
	}
	alias := idx.page(readQuoteQuery(url.Values{"modelId": {"13"}, "sort": {"input"}}))
	if alias.Total != 2 || alias.Rows[0].ComparisonEligible || alias.Rows[1].ComparisonEligible {
		t.Fatalf("configuration mismatch promoted to comparison: %+v", alias)
	}
	request := idx.page(readQuoteQuery(url.Values{"offerId": {"req"}}))
	if request.Total != 1 || request.Rows[0].Unit != "request" || *request.Rows[0].RequestPrice != 0.4 || request.Rows[0].Input != nil || request.Rows[0].IdentityScope != "source" {
		t.Fatalf("wrong request billing: %+v", request)
	}
	app := idx.page(readQuoteQuery(url.Values{"kind": {"third_party_app"}}))
	if app.Total != 1 || app.Rows[0].Billing != "availability" || app.Rows[0].SiteID != "app" || app.Rows[0].RequestPrice != nil || app.Rows[0].Input != nil {
		t.Fatalf("wrong application availability: %+v", app)
	}
	if query := readQuoteQuery(url.Values{"sort": {"input"}}); query.Sort != "recent" {
		t.Fatal("an all-model search must not rank prices")
	}
	page = idx.page(readQuoteQuery(url.Values{"q": {"Model X"}, "pageSize": {"2"}, "page": {"20000000"}}))
	if page.Total != 4 || page.Page != 2 || len(page.Rows) != 2 {
		t.Fatalf("wrong search page %+v", page)
	}
}

func TestChannelQuoteStableGroupsAndSourceBatchCondition(t *testing.T) {
	regular, batchIn, regularOut, batchOut := 10.0, 5.0, 50.0, 25.0
	model := "anthropic/claude-fable-5"
	site := Site{ID: "s", ProviderKind: "aggregator", ProviderKey: "openrouter", SourceAuthority: "first_party"}
	base := Offer{SiteID: site.ID, ModelID: "m", SourceModelID: model, SourceAuthority: "first_party", Currency: "USD", Unit: "1M tokens", Input: &regular, Output: &regularOut, SubjectGovernance: SubjectGovernance{Admission: json.RawMessage(`{"contracts":{"h":{"comparison":true}}}`)}}
	quote := func(key, id, group string, source string) Offer {
		o := base
		o.ID = id
		o.SourceModelID = source
		o.ReferenceIdentity = &ReferenceOfferIdentity{ProviderKey: "openrouter", SourceMaterialID: "37", QuotePlanKey: key}
		if group != "" {
			c, _ := json.Marshal(map[string]string{"group": group})
			o.Condition = c
		}
		return o
	}
	first := quote("tier:0", "raw-0", "normal", model)
	second := quote("tier:1", "raw-1", "premium", model)
	std := quote("base", "std", "", model)
	batch := quote("base", "batch", "", model+":batch")
	batch.Input, batch.Output = &batchIn, &batchOut
	catalog := Catalog{Version: "v1", Admission: &AdmissionContract{Datasets: []AdmissionDataset{{ContractHash: "h", Purposes: []string{"comparison"}}}}, Models: []Model{{ID: "m", CanonicalModelID: model}}, Sites: []Site{site}, Offers: []Offer{first, second, std, batch}}
	original := buildChannelQuoteIndex(catalog)
	query := func(index *channelQuoteIndex, v url.Values) channelQuotePage { return index.page(readQuoteQuery(v)) }
	old := query(original, url.Values{"version": {"v1"}, "offerId": {"raw-0"}}).Rows[0]
	if old.Group != "normal" || old.ID == "raw-0" {
		t.Fatal("native group key required", old)
	}
	catalog.Version = "v2"
	catalog.Offers[0] = quote("tier:0", "raw-0", "premium", model)
	catalog.Offers[1] = quote("tier:1", "raw-1", "normal", model)
	current := buildChannelQuoteIndex(catalog)
	ret := query(current, url.Values{"offerId": {old.ID}})
	if ret.Total != 1 || ret.Rows[0].Group != "normal" {
		t.Fatal("price link changed target after source reordering", ret)
	}
	if query(current, url.Values{"version": {"v1"}, "offerId": {"raw-0"}}).Total != 0 || query(current, url.Values{"offerId": {"raw-0"}}).Total != 0 {
		t.Fatal("an unversioned ordinal must not silently change targets")
	}
	byModel := query(current, url.Values{"modelId": {"m"}, "sort": {"input"}, "inputTokens": {"1"}, "outputTokens": {"2"}})
	if byModel.ComparableCount != 3 || byModel.Rows[3].ID != "batch" || byModel.Rows[3].ComparisonEligible || byModel.Rows[3].BillingMode != "batch" || byModel.Rows[3].EstimatedCost != nil || byModel.Rows[0].EstimatedCost == nil || math.Abs(*byModel.Rows[0].EstimatedCost-0.00011) > 1e-12 {
		t.Fatalf("batch or fractional cost entered ordinary comparison: %+v", byModel)
	}
	if byModel.Rows[0].UsageURL != "https://openrouter.ai/pricing" {
		t.Fatal(byModel.Rows[0].UsageURL)
	}
	catalog.Offers[0] = quote("tier:0", "raw-0", "normal", model)
	dupes := buildChannelQuoteIndex(catalog)
	if query(dupes, url.Values{"offerId": {old.ID}}).Total != 0 || query(dupes, url.Values{"modelId": {"m"}}).Total != 4 {
		t.Fatal("ambiguous duplicate group must stay visible without claiming a stable single target")
	}
}
