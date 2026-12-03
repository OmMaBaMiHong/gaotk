package tokencenter

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// RegisterRoutes returns the catalog directly, without the account API's envelope.
// The caller owns authentication on admin; public deliberately has no auth requirement.
func RegisterRoutes(public, admin *gin.RouterGroup, service *Service) {
	h := &httpHandler{service: service}
	public.GET("/tokencenter/catalog", h.catalog)
	public.GET("/tokencenter/channel-quotes", h.channelQuotes)
	public.GET("/tokencenter/models/:id", h.model)
	public.GET("/tokencenter/usage", h.usage)
	public.POST("/tokencenter/usage", h.usage)
	admin.GET("/tokencenter/catalog", h.catalog)
	admin.POST("/tokencenter/import", h.importCatalog)
	admin.POST("/tokencenter/sync", h.syncCatalog)
	public.POST("/tokencenter/applications", h.submitApplication)
	public.POST("/tokencenter/applications/status", h.applicationStatus)
	public.GET("/tokencenter/reviews", h.objectReviews)
	public.POST("/tokencenter/reviews", h.submitReview)
	admin.GET("/tokencenter/applications", h.listApplications)
	admin.POST("/tokencenter/applications/:id/review", h.reviewApplication)
	admin.POST("/tokencenter/reviews/:id/status", h.setReviewStatus)
}

type httpHandler struct {
	quoteCache channelQuoteCache
	service    *Service
	boardCache catalogBoardCache
}

func (h *httpHandler) catalog(c *gin.Context) {
	browse := c.Query("view") == "browse"
	if browse && c.Query("page") != "" && isModelPage(c.Query("board")) {
		h.serveModelPage(c)
		return
	}
	if browse && h.serveCachedBoard(c) {
		return
	}
	catalog, ok := h.readCatalog(c, browse)
	if !ok {
		return
	}
	if browse && catalog.boardProjection == "" {
		c.JSON(http.StatusOK, projectBrowseModelBoard(catalog, c.Query("ranking"), c.Query("board")))
	} else if catalog.boardProjection != "" {
		c.JSON(http.StatusOK, catalog)
	} else {
		c.JSON(http.StatusOK, projectModelBoard(catalog, c.Query("ranking")))
	}
}

func (h *httpHandler) model(c *gin.Context) {
	revision, ok := h.readRevision(c)
	if !ok {
		return
	}
	p, err := h.service.readPublication(c.Request.Context(), revision)
	if !catalogResponseReady(c, err) {
		return
	}
	detail, ok := p.modelDetail(c.Param("id"), c.Query("ranking"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "model not found"})
		return
	}
	if c.Query("view") == "detail" {
		detail.CollectionVocabulary, err = h.service.publishedVocabulary()
		if !catalogResponseReady(c, err) {
			return
		}
		entry, err := newCatalogCacheEntry(detail)
		if !catalogResponseReady(c, err) {
			return
		}
		// Scope the validator to this representation and its admitted publication.
		scope := strings.Join([]string{"model-detail", c.Param("id"), c.Query("ranking"), revision, entry.etag}, "\x00")
		entry.etag = fmt.Sprintf(`W/"%x"`, sha256.Sum256([]byte(scope)))
		entry.serve(c, "DETAIL")
		return
	}
	c.JSON(http.StatusOK, detail.Models[0])
}

func (h *httpHandler) readCatalog(c *gin.Context, browse bool) (Catalog, bool) {
	var catalog Catalog
	var err error
	if id := c.Param("id"); id != "" {
		catalog, err = h.service.ModelCatalog(c.Request.Context(), id)
	} else if browse {
		catalog, err = h.service.catalog(c.Request.Context(), true, "", c.Query("ranking"), c.Query("board"))
	} else {
		catalog, err = h.service.Catalog(c.Request.Context())
	}
	return catalog, catalogResponseReady(c, err)
}

func catalogResponseReady(c *gin.Context, err error) bool {
	if errors.Is(err, ErrEmpty) || errors.Is(err, ErrSourceRevoked) || errors.Is(err, ErrAdmissionPending) {
		code := "not_collected"
		if errors.Is(err, ErrSourceRevoked) {
			code = "source_revoked"
		}
		if errors.Is(err, ErrAdmissionPending) {
			code = "admission_pending"
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error(), "code": code})
		return false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "catalog storage unavailable"})
		return false
	}
	c.Header("Cache-Control", "no-store")
	return true
}
func (h *httpHandler) importCatalog(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxCatalogBytes)
	catalog, err := Decode(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	catalog, err = h.service.Import(c.Request.Context(), catalog)
	if errors.Is(err, ErrAdmissionPending) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": "admission_pending", "error": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "catalog could not be saved"})
		return
	}
	c.JSON(http.StatusOK, catalog)
}
func (h *httpHandler) syncCatalog(c *gin.Context) {
	catalog, err := h.service.Sync(c.Request.Context())
	if errors.Is(err, ErrSourceRevoked) || errors.Is(err, ErrAdmissionPending) {
		code := "source_revoked"
		if errors.Is(err, ErrAdmissionPending) {
			code = "admission_pending"
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error(), "code": code})
		return
	}
	if errors.Is(err, ErrNoSource) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "catalog sync failed; last successful snapshot retained"})
		return
	}
	c.JSON(http.StatusOK, catalog)
}

// DevTokenAuth is used only by cmd/tokencenter. The main app keeps its admin auth.
func DevTokenAuth(token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		provided := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if token == "" || c.GetHeader("Authorization") == provided || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "admin bearer token required"})
			return
		}
		c.Next()
	}
}
