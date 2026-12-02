package tokencenter

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

func TestRelayPlanResponseCacheFollowsPublicationAndWithdrawal(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	route := gin.New()
	service := testService(t, NewSQLStore(db), "")
	RegisterRoutes(route.Group("/api/v1"), route.Group("/api/v1/admin"), service)
	read := func(revision string, access int) *httptest.ResponseRecorder {
		t.Helper()
		mock.ExpectQuery(regexp.QuoteMeta("SELECT xmin::text, access_status FROM tokencenter_catalog WHERE id = 1")).
			WillReturnRows(sqlmock.NewRows([]string{"xmin", "access_status"}).AddRow(revision, access))
		// A miss queues the data query immediately after the metadata query.
		return httptest.NewRecorder()
	}
	request := func(out *httptest.ResponseRecorder) {
		t.Helper()
		route.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/api/v1/tokencenter/catalog?view=browse&board=relay-plans", nil))
	}
	expectProjection := func(version string) {
		t.Helper()
		payload := []byte(`{"version":"` + version + `","resources":[{"entityId":"2","collectionSlug":"tc-relay-plan","price":4}]}`)
		mock.ExpectQuery(`SELECT jsonb_build_object\(.*WHERE id = 1`).
			WillReturnRows(sqlmock.NewRows([]string{"catalog", "source_url", "etag", "last_modified", "access_status"}).AddRow(payload, "source", version, "", 0))
	}
	first := read("21", 0)
	expectProjection("first")
	request(first)
	if first.Code != 200 || first.Header().Get("X-TokenCenter-Cache") != "MISS" {
		t.Fatalf("expected a cache fill, got %d %s", first.Code, first.Body.String())
	}
	hit := read("21", 0)
	request(hit)
	if hit.Code != 200 || hit.Header().Get("X-TokenCenter-Cache") != "HIT" || hit.Body.String() != first.Body.String() {
		t.Fatalf("expected byte-identical cache hit, got %d %s", hit.Code, hit.Body.String())
	}
	next := read("22", 0)
	expectProjection("second")
	request(next)
	if next.Code != 200 || next.Header().Get("X-TokenCenter-Cache") != "MISS" || !strings.Contains(next.Body.String(), `"version":"second"`) {
		t.Fatalf("expected new publication after revision change, got %d %s", next.Code, next.Body.String())
	}

	service.publishedRevision = "updated-navigation"
	dictionaryChanged := read("22", 0)
	expectProjection("second")
	request(dictionaryChanged)
	if dictionaryChanged.Code != 200 || dictionaryChanged.Header().Get("X-TokenCenter-Cache") != "MISS" {
		t.Fatalf("navigation revision did not refresh the cached response: %d", dictionaryChanged.Code)
	}

	for code, expected := range map[int]string{409: "admission_pending", 410: "source_revoked"} {
		out := read("23", code)
		request(out)
		if out.Code != 503 || out.Header().Get("X-TokenCenter-Cache") != "" || !strings.Contains(out.Body.String(), expected) {
			t.Fatalf("expected %s instead of cached data, got %d %s", expected, out.Code, out.Body.String())
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
