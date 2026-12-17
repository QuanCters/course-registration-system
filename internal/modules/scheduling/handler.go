package scheduling

import (
	"net/http"

	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
)

// Handler exposes HTTP endpoints for course offering section options.
type Handler struct {
	svc *Service
}

// NewHandler constructs a scheduling HTTP handler backed by svc.
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// ListOfferingSections handles GET /api/v1/offerings/:id/sections.
func (h *Handler) ListOfferingSections(c *gin.Context) {
	digest, ok := middleware.SessionDigestFromContext(c.Request.Context())
	if !ok {
		httpx.WriteError(c, httpx.ErrUnauthorized)
		return
	}

	id, err := httpx.ParsePositiveID(c.Param("id"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	options, err := h.svc.ListClassOptions(c.Request.Context(), digest, OfferingID(id))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, toClassOptionsResponse(options))
}
