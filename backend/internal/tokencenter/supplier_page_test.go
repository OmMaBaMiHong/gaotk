package tokencenter

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestSupplierShelfRetainsComputeOffersWithoutCreatingDirectoryEntries(t *testing.T) {
	c := Catalog{Version: "published", Resources: []ResourceOffer{
		{EntityID: "gpu", Provider: "GPU shop", CollectionSlug: "tc-compute-gpu-hour", Price: ptr(0.5)},
		{EntityID: "vpn", Provider: "VPN shop", CollectionSlug: "tc-vpn-static"},
		{EntityID: "vm", Provider: "VM shop", CollectionSlug: "tc-compute-machine-exit", Price: ptr(0.04)},
	}, Sites: []Site{{ID: "listed-as-api", Name: "API site"}}, Rankings: map[string]Ranking{"gpu-scores": {Slug: "tc-compute-gpu-hour"}}}
	p := newCatalogPublication(c)
	view := p.page("suppliers")
	want := []ResourceOffer{c.Resources[0], c.Resources[2]}
	if view.Version != c.Version || !reflect.DeepEqual(view.Resources, want) || len(view.Rankings) != 0 {
		t.Fatal("supplier shelf lost its published quotes or included another scope")
	}
	var fields map[string]json.RawMessage
	body, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["suppliers"] != nil || len(view.Sites) != 0 {
		t.Fatal("a resource or API site was presented as an admitted supplier")
	}
	if len(p.page("shell").Resources) != 0 {
		t.Fatal("shared chrome inherited the supplier shelf")
	}
}
