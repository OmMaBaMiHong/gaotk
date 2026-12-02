package tokencenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const relayPlanBoard = "relay-plans"
const relayPlanCollection = "tc-relay-plan"
const channelDirectoryBoard = "channels"

var channelDirectoryKinds = []string{"aggregator", "relay", "third_party_app"}

func projectRelayPlans(c Catalog) Catalog {
	result := Catalog{
		Admission: c.Admission, Version: c.Version, UpdatedAt: c.UpdatedAt,
		Source: c.Source, Demo: c.Demo, RankingAuthority: c.RankingAuthority,
		SourceSnapshot: c.SourceSnapshot, SubscriptionMerchants: c.SubscriptionMerchants,
		Models: []Model{}, Sites: []Site{}, Offers: []Offer{}, boardProjection: relayPlanBoard,
	}
	for _, row := range c.Resources {
		if row.CollectionSlug == relayPlanCollection {
			result.Resources = append(result.Resources, row)
		}
	}
	return result
}

// LoadRelayPlans reads only the plan inputs from the admitted snapshot at the
// existing numeric primary key. The publication status is read from the same row.
func (s *SQLStore) LoadRelayPlans(ctx context.Context) (Snapshot, error) {
	return s.loadRelayCatalog(ctx, false)
}

func (s *SQLStore) LoadChannelDirectory(ctx context.Context) (Snapshot, error) {
	return s.loadRelayCatalog(ctx, true)
}

func (s *SQLStore) loadRelayCatalog(ctx context.Context, directory bool) (Snapshot, error) {
	const query = `
SELECT jsonb_build_object(
    'admission', slice.admission, 'version', slice.version, 'updatedAt', slice."updatedAt",
    'source', slice.source, 'demo', slice.demo, 'rankingAuthority', slice."rankingAuthority",
    'sourceSnapshot', slice."sourceSnapshot", 'subscriptionMerchants', slice."subscriptionMerchants",
    'resources', (
        SELECT jsonb_agg(item ORDER BY ordinal)
        FROM jsonb_array_elements(NULLIF(slice.resources, 'null'::jsonb)) WITH ORDINALITY AS resource(item, ordinal)
        WHERE item->>'collectionSlug' = $1
    )
) || CASE WHEN $2 AND access_status = 0 AND NOT COALESCE(slice.demo::boolean, false) THEN (
    WITH sites AS MATERIALIZED (
        SELECT item - 'admission' AS item, item->>'id' AS id
        FROM jsonb_array_elements(NULLIF(catalog->'sites', 'null'::jsonb)) AS site(item)
        WHERE item->>'providerKind' = ANY($3::text[])
    ), related AS MATERIALIZED (
        SELECT DISTINCT offer.item->>'siteId' AS site_id, offer.item->>'modelId' AS model_id
        FROM jsonb_array_elements(NULLIF(catalog->'offers', 'null'::jsonb)) AS offer(item)
        INNER JOIN sites ON sites.id = offer.item->>'siteId'
        WHERE offer.item->>'sourceAuthority' = 'first_party'
    )
    SELECT jsonb_build_object(
        'sites', (SELECT jsonb_agg(item) FROM sites),
        'offers', (SELECT jsonb_agg(jsonb_build_object('siteId', site_id, 'modelId', model_id, 'sourceAuthority', 'first_party')) FROM related),
        'models', (
            SELECT jsonb_agg(jsonb_build_object(
                'id', item->>'id', 'name', item->>'name', 'displayName', item->>'displayName',
                'canonicalModelId', item->>'canonicalModelId',
                'sourceModelId', item->>'sourceModelId', 'developerName', item->>'developerName'
            ))
            FROM jsonb_array_elements(NULLIF(catalog->'models', 'null'::jsonb)) AS model(item)
            WHERE EXISTS (SELECT 1 FROM related WHERE model_id = item->>'id')
        )
    )
) ELSE '{}'::jsonb END, source_url, etag, last_modified, access_status
FROM tokencenter_catalog
CROSS JOIN LATERAL jsonb_to_record(catalog) AS slice(
    admission jsonb, version text, "updatedAt" text, source text, demo boolean,
    "rankingAuthority" text, "sourceSnapshot" jsonb, resources jsonb, "subscriptionMerchants" jsonb
)
WHERE id = 1`

	var result Snapshot
	var data []byte
	err := s.db.QueryRowContext(ctx, query, relayPlanCollection, directory, "{"+strings.Join(channelDirectoryKinds, ",")+"}").Scan(&data, &result.SourceURL, &result.ETag, &result.LastModified, &result.AccessStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrEmpty
	}
	if err != nil || result.AccessStatus != 0 {
		return result, err
	}
	if err = json.Unmarshal(data, &result.Catalog); err != nil {
		return result, err
	}
	if directory {
		result.Catalog = projectChannelDirectory(result.Catalog)
	} else {
		result.Catalog = projectRelayPlans(result.Catalog)
	}
	return result, nil
}

func projectChannelDirectory(c Catalog) Catalog {
	result := projectRelayPlans(c)
	result.boardProjection = channelDirectoryBoard
	if c.Demo {
		return result
	}
	siteIndexes := make(map[string]int)
	for _, site := range c.Sites {
		if slices.Contains(channelDirectoryKinds, site.ProviderKind) {
			site.Admission = nil
			siteIndexes[site.ID] = len(result.Sites)
			result.Sites = append(result.Sites, site)
		}
	}
	models := make(map[string]Model, len(c.Models))
	for _, model := range c.Models {
		models[model.ID] = model
	}
	pairs := make(map[[2]string]bool)
	for _, offer := range c.Offers {
		pair := [2]string{offer.SiteID, offer.ModelID}
		index, hasSite := siteIndexes[offer.SiteID]
		model, hasModel := models[offer.ModelID]
		if !hasSite || !hasModel || offer.SourceAuthority != "first_party" || pairs[pair] {
			continue
		}
		site := &result.Sites[index]
		if site.ProviderKind == "third_party_app" {
			continue
		}
		pairs[pair] = true
		site.ChannelModels = append(site.ChannelModels, ChannelModel{ID: model.ID, Name: model.Name, DisplayName: model.DisplayName,
			CanonicalModelID: model.CanonicalModelID, SourceModelID: model.SourceModelID, DeveloperName: model.DeveloperName})
	}
	return result
}
