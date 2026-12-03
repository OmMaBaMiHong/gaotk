package tokencenter

import (
	"strings"
	"testing"
)

func TestAdminReadViewKeepsCountsAndAllListingTargets(t *testing.T) {
	c := Catalog{
		Version: "published", RankingAuthority: "chaos",
		Admission: &AdmissionContract{SchemaVersion: 1, ValidatorVersion: 1, PlanVersion: 1, Version: strings.Repeat("a", 64), TagRevision: strings.Repeat("b", 64), Datasets: []AdmissionDataset{{}}},
		Models:    []Model{{ID: "m", Name: "Model", Description: "full detail"}},
		Sites: []Site{
			{ID: "r", Name: "Relay", Website: "https://relay.example", ProviderKind: "relay"},
			{ID: "p", Name: "Manufacturer", ProviderKind: "manufacturer"},
		},
		Offers: []Offer{{ID: "quote"}},
		Resources: []ResourceOffer{
			{EntityID: "c", Name: "Machine", CollectionSlug: "tc-compute-machine-exit"},
			{EntityID: "h", Name: "Card", CollectionSlug: "tc-hardware-gpu-purchase"},
			{EntityID: "v", Name: "VPN", CollectionSlug: "tc-vpn-static-isp"},
			{EntityID: "d", Name: "Service", CollectionSlug: "tc-digital-service"},
			{EntityID: "p", Name: "Plan", CollectionSlug: "tc-relay-plan"},
		},
	}
	if !isCatalogPage("admin") {
		t.Fatal("the admin route is missing from the published page cache")
	}
	view := newCatalogPublication(c).page("admin")
	if view.Version != c.Version || view.Summary == nil || *view.Summary != *summarizeCatalog(c) ||
		len(view.Models) != 1 || len(view.Sites) != 1 || len(view.Resources) != 4 || len(view.Offers) != 0 ||
		view.Models[0].Description != "" || c.Models[0].Description != "full detail" || len(c.Offers) != 1 {
		t.Fatal("invalid admin projection or changed full catalog")
	}
	for domain, id := range map[string]string{"model": "m", "transit": "r", "compute": "c", "hardware": "h", "vpn": "v", "digital": "d"} {
		row := Application{ApplicationInput: ApplicationInput{Listing: &ApplicationListing{Domain: domain}, SiteURL: "https://relay.example"}}
		if target := publicationForApplication(view, row, id); target == nil || target.Domain != domain || target.Name == "" {
			t.Errorf("missing listing target for %s: %+v", domain, target)
		}
	}
}
