package tokencenter

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestSQLStoreAtomicSnapshotAndRestartRead(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := fixture(t)
	data, _ := json.Marshal(c)
	snap := Snapshot{Catalog: c, SourceURL: "https://catalog.example.com/data", ETag: `"v1"`, LastModified: "Mon, 19 Oct 2026 00:00:00 GMT"}
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO tokencenter_catalog (id, catalog, source_url, etag, last_modified,board_views) VALUES (1, $1::jsonb, $2, $3, $4,$5::jsonb) ON CONFLICT (id) DO UPDATE SET catalog = EXCLUDED.catalog, board_views=EXCLUDED.board_views, source_url = EXCLUDED.source_url, etag = EXCLUDED.etag, last_modified = EXCLUDED.last_modified, access_status = 0, saved_at = NOW()`)).WithArgs(string(data), snap.SourceURL, snap.ETag, snap.LastModified, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := NewSQLStore(db).Save(context.Background(), snap, false); err != nil {
		t.Fatal(err)
	}
	// Recreate service and repository: no in-process cache may hide the persisted row.
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT catalog, source_url, etag, last_modified, access_status FROM tokencenter_catalog WHERE id = 1`)).WillReturnRows(sqlmock.NewRows([]string{"catalog", "source_url", "etag", "last_modified", "access_status"}).AddRow(data, snap.SourceURL, snap.ETag, snap.LastModified, 0))
	restarted := testService(t, NewSQLStore(db), "")
	got, err := restarted.Catalog(context.Background())
	if err != nil || got.Version != c.Version || len(got.Offers) != 5 {
		t.Fatalf("restart read failed: %v", err)
	}
	mock.ExpectExec(`ON CONFLICT \(id\) DO NOTHING`).WithArgs(string(data), "", "", "", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 0))
	if err := NewSQLStore(db).Save(context.Background(), Snapshot{Catalog: c}, true); err != nil {
		t.Fatal(err)
	}
	c.Offers[0].Output = ptr(-1.0)
	if err := NewSQLStore(db).Save(context.Background(), Snapshot{Catalog: c}, false); err == nil {
		t.Fatal("invalid catalog reached SQL")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSQLBrowsePassesBoardSelectionAndKeepsRelayProjectionFromSameRead(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := fixture(t)
	rank, score := 7, 81.0
	c.Sites[0].ProviderKind = "relay"
	count, included := 1, false
	c.Rankings = map[string]Ranking{"relays": {Entries: []RankedEntry{}, EntryCount: &count, DetailsIncluded: &included}}
	data, _ := json.Marshal(c)
	relayEntries, _ := json.Marshal([]RankedEntry{{EntityID: c.Sites[0].ID, Rank: &rank, Score: &score}})
	mock.ExpectQuery(`SELECT jsonb_set\(jsonb_set\(catalog,.*rankings.*jsonb_object_agg.*FROM tokencenter_catalog WHERE id = 1`).WithArgs("", "value-general-balanced").WillReturnRows(sqlmock.NewRows([]string{"catalog", "source_url", "etag", "last_modified", "access_status", "relay_entries"}).AddRow(data, "https://source.example/snapshot", "publication-etag", "", 0, relayEntries))
	snapshot, err := NewSQLStore(db).LoadBrowseForRanking(context.Background(), "value-general-balanced")
	if err != nil {
		t.Fatal(err)
	}
	projected := projectBrowseModelBoard(snapshot.Catalog, "value-general-balanced", "")
	if len(projected.Relays) != 1 || projected.Relays[0].Rank == nil || *projected.Relays[0].Rank != rank || *projected.Relays[0].Score != score || snapshot.ETag != "publication-etag" || len(projected.Rankings["relays"].Entries) != 0 {
		t.Fatalf("same-snapshot relay ranks lost or leaked into board overview: %+v", projected)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRelayPlanBrowseProjectsOnlyPlanInputsAndHonorsWithdrawal(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewSQLStore(db)
	service := testService(t, store, "")
	columns := []string{"catalog", "source_url", "etag", "last_modified", "access_status"}
	const selectSlice = `SELECT jsonb_build_object\(.*WHERE id = 1`
	data := []byte(`{"version":"current","resources":[{"entityId":"2","collectionSlug":"tc-relay-plan","price":0},{"entityId":"8","collectionSlug":"tc-relay-plan","price":null}],"subscriptionMerchants":[{"id":"9","price":4}]}`)
	mock.ExpectQuery(selectSlice).WithArgs(relayPlanCollection, false, "{aggregator,relay,third_party_app}").
		WillReturnRows(sqlmock.NewRows(columns).AddRow(data, "source", "rev-1", "", 0))
	got, err := service.catalog(ctx, true, "", "", relayPlanBoard)
	if err != nil || got.Version != "current" || got.boardProjection != relayPlanBoard || got.Models == nil || len(got.Models) != 0 ||
		got.Sites == nil || got.Offers == nil || len(got.SubscriptionMerchants) != 1 || len(got.Resources) != 2 {
		t.Fatalf("unexpected relay plan projection: %+v, %v", got, err)
	}
	if got.Resources[0].EntityID != "2" || got.Resources[0].Price == nil || *got.Resources[0].Price != 0 || got.Resources[1].Price != nil {
		t.Fatalf("price meaning or snapshot order changed: %+v", got.Resources)
	}
	mock.ExpectQuery(selectSlice).WithArgs(relayPlanCollection, false, "{aggregator,relay,third_party_app}").
		WillReturnRows(sqlmock.NewRows(columns).AddRow(nil, "source", "rev-1", "", 410))
	if _, err = service.catalog(ctx, true, "", "", relayPlanBoard); err != ErrSourceRevoked {
		t.Fatalf("withdrawn relay plan snapshot must stay withdrawn, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestChannelDirectoryBrowseKeepsSiteTagsAndModelIdentity(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := testService(t, NewSQLStore(db), "")
	columns := []string{"catalog", "source_url", "etag", "last_modified", "access_status"}
	const query = `SELECT jsonb_build_object\(.*WHERE id = 1`
	data := []byte(`{"version":"current","sites":[{"id":"42","providerKind":"relay","sourceUrl":"https://relay.example/api/pricing","tagRefs":[{"tagId":"55","slug":"relay","name":"模型中转站"}]}],"offers":[{"siteId":"42","modelId":"58","sourceAuthority":"first_party"}],"models":[{"id":"58","canonicalModelId":"59","name":"Claude"}]}`)
	mock.ExpectQuery(query).WithArgs(relayPlanCollection, true, "{aggregator,relay,third_party_app}").
		WillReturnRows(sqlmock.NewRows(columns).AddRow(data, "source", "rev-1", "", 0))
	got, err := service.catalog(ctx, true, "", "", channelDirectoryBoard)
	if err != nil || got.boardProjection != channelDirectoryBoard || len(got.Sites) != 1 || len(got.Offers) != 0 || len(got.Models) != 0 {
		t.Fatalf("unexpected channel directory projection: %+v, %v", got, err)
	}
	site := got.Sites[0]
	if len(site.TagRefs) != 1 || site.SourceURL == "" || len(site.ChannelModels) != 1 || site.ChannelModels[0].CanonicalModelID != "59" {
		t.Fatalf("required channel facts lost: %+v", got)
	}
	mock.ExpectQuery(query).WithArgs(relayPlanCollection, true, "{aggregator,relay,third_party_app}").
		WillReturnRows(sqlmock.NewRows(columns).AddRow(nil, "source", "rev-1", "", 410))
	if _, err = service.catalog(ctx, true, "", "", channelDirectoryBoard); err != ErrSourceRevoked {
		t.Fatalf("withdrawn channel directory must stay withdrawn, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
