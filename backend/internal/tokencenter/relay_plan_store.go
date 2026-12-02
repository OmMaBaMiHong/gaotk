package tokencenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const relayPlanBoard = "relay-plans"
const relayPlanCollection = "tc-relay-plan"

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
), source_url, etag, last_modified, access_status
FROM tokencenter_catalog
CROSS JOIN LATERAL jsonb_to_record(catalog) AS slice(
    admission jsonb, version text, "updatedAt" text, source text, demo boolean,
    "rankingAuthority" text, "sourceSnapshot" jsonb, resources jsonb, "subscriptionMerchants" jsonb
)
WHERE id = 1`

	var result Snapshot
	var data []byte
	err := s.db.QueryRowContext(ctx, query, relayPlanCollection).Scan(&data, &result.SourceURL, &result.ETag, &result.LastModified, &result.AccessStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrEmpty
	}
	if err != nil || result.AccessStatus != 0 {
		return result, err
	}
	if err = json.Unmarshal(data, &result.Catalog); err != nil {
		return result, err
	}
	result.Catalog = projectRelayPlans(result.Catalog)
	return result, nil
}
