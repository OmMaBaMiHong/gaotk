package tokencenter

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

type catalogCacheEntry struct {
	body       []byte
	etag       string
	compressed bool
}

type catalogBoardCache struct {
	mu       sync.Mutex
	revision string
	entries  map[string]catalogCacheEntry
	flight   singleflight.Group
}

// catalogReadRevision only reads the persisted row marker and access status.
// PostgreSQL changes xmin when a snapshot, import or withdrawal updates the
// row, including writes from another process. The catalog JSON is not read.
func (s *SQLStore) catalogReadRevision(ctx context.Context) (string, error) {
	var revision string
	var status int
	err := s.db.QueryRowContext(ctx, `SELECT xmin::text, access_status FROM tokencenter_catalog WHERE id = 1`).Scan(&revision, &status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrEmpty
	case err != nil:
		return "", err
	case status == http.StatusConflict:
		return "", ErrAdmissionPending
	case status != 0:
		return "", ErrSourceRevoked
	default:
		return revision, nil
	}
}

type catalogRevisionStore interface {
	catalogReadRevision(context.Context) (string, error)
}

func (h *httpHandler) readRevision(c *gin.Context) (string, bool) {
	revision, err := h.service.readRevision(c.Request.Context())
	return revision, catalogResponseReady(c, err)
}

func (s *Service) readRevision(ctx context.Context) (string, error) {
	store, ok := s.store.(catalogRevisionStore)
	if !ok {
		return "", nil
	}
	revision, err := store.catalogReadRevision(ctx)
	if err != nil {
		return "", err
	}
	s.publishedMu.Lock()
	dictionary := s.publishedRevision
	s.publishedMu.Unlock()
	return revision + "\x00" + dictionary, nil
}

func newCatalogCacheEntry(c Catalog) (catalogCacheEntry, error) {
	body, err := json.Marshal(c)
	if err != nil {
		return catalogCacheEntry{}, err
	}
	entry := catalogCacheEntry{body: body, etag: fmt.Sprintf(`W/"%x"`, sha256.Sum256(body))}
	// The catalog contains repeated model and offer terms. Store large responses
	// compressed once per publication instead of retaining each board as raw JSON.
	if len(body) >= 64<<10 {
		var buf bytes.Buffer
		w, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if err != nil {
			return entry, err
		}
		if _, err = w.Write(body); err != nil {
			return entry, err
		}
		if err = w.Close(); err != nil {
			return entry, err
		}
		entry.body, entry.compressed = buf.Bytes(), true
	}
	return entry, nil
}

func (e catalogCacheEntry) serve(c *gin.Context, status string) {
	c.Header("X-TokenCenter-Cache", status)
	c.Header("ETag", e.etag)
	c.Header("Vary", "Accept-Encoding")
	for _, tag := range strings.Split(c.GetHeader("If-None-Match"), ",") {
		tag = strings.TrimSpace(tag)
		if tag == "*" || strings.TrimPrefix(tag, "W/") == strings.TrimPrefix(e.etag, "W/") {
			c.Status(http.StatusNotModified)
			return
		}
	}
	const content = "application/json; charset=utf-8"
	if !e.compressed {
		c.Data(http.StatusOK, content, e.body)
		return
	}
	for _, coding := range strings.Split(c.GetHeader("Accept-Encoding"), ",") {
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			c.Header("Content-Encoding", "gzip")
			c.Data(http.StatusOK, content, e.body)
			return
		}
	}
	reader, err := gzip.NewReader(bytes.NewReader(e.body))
	if !catalogResponseReady(c, err) {
		return
	}
	defer reader.Close()
	c.Header("Content-Type", content)
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, reader)
}

// Check the durable publication and withdrawal marker before every hit or 304.
func (h *httpHandler) serveCachedBoard(c *gin.Context) bool {
	board, ranking := c.Query("board"), c.Query("ranking")
	page := isCatalogPage(board)
	channel := board == relayPlanBoard || board == channelDirectoryBoard
	if !page && !channel && board != "" && board != "value" && board != "ability" && board != "price" {
		return false
	}
	if page && board != "official-api" || channel {
		ranking = ""
	}
	revision, ok := h.readRevision(c)
	if !ok {
		return true
	}
	if revision == "" && !page {
		return false
	}
	modelID := ""
	if board == "official-api" {
		modelID = c.Query("modelId")
	}
	key := board + "\x00" + ranking + "\x00" + modelID
	cache := &h.boardCache
	cache.mu.Lock()
	if cache.revision != revision {
		cache.revision, cache.entries = revision, make(map[string]catalogCacheEntry)
	}
	entry, hit := cache.entries[key]
	cache.mu.Unlock()
	if hit {
		entry.serve(c, "HIT")
		return true
	}
	value, err, _ := cache.flight.Do(revision+"\x00"+key, func() (any, error) {
		var catalog Catalog
		var err error
		if page {
			var p *catalogPublication
			p, err = h.service.readPublication(c.Request.Context(), revision)
			if err == nil {
				if board == "official-api" {
					catalog = p.officialAPI(ranking, modelID)
				} else {
					catalog = p.page(board)
				}
				catalog.CollectionVocabulary, err = h.service.publishedVocabulary()
			}
		} else {
			catalog, err = h.service.catalog(c.Request.Context(), true, "", ranking, board)
			if err == nil && catalog.boardProjection == "" {
				catalog = projectBrowseModelBoard(catalog, ranking, board)
			}
		}
		if err != nil {
			return nil, err
		}
		fresh, err := newCatalogCacheEntry(catalog)
		if err != nil {
			return nil, err
		}
		// Unknown ranking parameters keep the historical response, never a new cache key.
		if _, published := catalog.Rankings[ranking]; revision != "" && modelID == "" && (ranking == "" || published) {
			cache.mu.Lock()
			if cache.revision == revision {
				cache.entries[key] = fresh
			}
			cache.mu.Unlock()
		}
		return fresh, nil
	})
	if !catalogResponseReady(c, err) {
		return true
	}
	value.(catalogCacheEntry).serve(c, "MISS")
	return true
}
