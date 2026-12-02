package tokencenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
)

type catalogCacheEntry struct {
	revision           string
	dictionaryRevision string
	body               []byte
}

type catalogBoardCache struct {
	mu      sync.Mutex
	entries map[string]catalogCacheEntry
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

// serveCachedBoard only caches the small public channel projections. Each
// request checks the durable publication marker before using cached bytes.
func (h *httpHandler) serveCachedBoard(c *gin.Context) bool {
	board := c.Query("board")
	if board != relayPlanBoard {
		if _, supported := h.service.store.(interface {
			LoadChannelDirectory(context.Context) (Snapshot, error)
		}); board != "channels" || !supported {
			return false
		}
	}
	store, ok := h.service.store.(interface {
		catalogReadRevision(context.Context) (string, error)
	})
	if !ok {
		return false
	}
	revision, err := store.catalogReadRevision(c.Request.Context())
	if !catalogResponseReady(c, err) {
		return true
	}
	h.service.publishedMu.Lock()
	dictionaryRevision := h.service.publishedRevision
	h.service.publishedMu.Unlock()

	cache := &h.boardCache
	cache.mu.Lock()
	entry := cache.entries[board]
	if entry.body != nil && entry.revision == revision && entry.dictionaryRevision == dictionaryRevision {
		cache.mu.Unlock()
		c.Header("X-TokenCenter-Cache", "HIT")
		c.Data(http.StatusOK, "application/json; charset=utf-8", entry.body)
		return true
	}
	catalog, err := h.service.catalog(c.Request.Context(), true, "", "", board)
	if err != nil || catalog.boardProjection != board {
		cache.mu.Unlock()
		if err != nil {
			catalogResponseReady(c, err)
			return true
		}
		return false
	}
	body, err := json.Marshal(catalog)
	if err == nil {
		if cache.entries == nil {
			cache.entries = make(map[string]catalogCacheEntry, 2)
		}
		cache.entries[board] = catalogCacheEntry{revision: revision, dictionaryRevision: dictionaryRevision, body: body}
	}
	cache.mu.Unlock()
	if err != nil {
		catalogResponseReady(c, err)
		return true
	}
	c.Header("X-TokenCenter-Cache", "MISS")
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
	return true
}
