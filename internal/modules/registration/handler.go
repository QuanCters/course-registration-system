package registration

import (
	"context"
	"net/http"

	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
)

// Handler exposes HTTP endpoints for student registration and registrar section workflows.
type Handler struct {
	svc *Service
}

// NewHandler constructs a registration HTTP handler backed by svc.
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// RequestSection handles POST /api/v1/registrations.
func (h *Handler) RequestSection(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	var req requestSectionRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	receipt, err := h.svc.RequestSection(c.Request.Context(), digest, RequestSectionInput{
		SectionID:  SectionID(req.SectionID),
		LabID:      convertPtr[int64, LabID](req.LabID),
		ExistingID: convertPtr[int64, EnrollmentID](req.ExistingID),
	})
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	status := http.StatusConflict
	if receipt.Accepted {
		status = http.StatusOK
	}
	c.JSON(status, toReceiptResponse(receipt))
}

// CancelEnrollment handles POST /api/v1/registrations/cancel.
func (h *Handler) CancelEnrollment(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	var req cancelEnrollmentRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	if err := h.svc.CancelEnrollment(c.Request.Context(), digest, EnrollmentID(req.EnrollmentID)); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// ListMyEnrollments handles GET /api/v1/enrollments.
func (h *Handler) ListMyEnrollments(c *gin.Context) {
	handleSemesterList(c, h.svc.ListMyEnrollments, toMyEnrollmentsResponse)
}

// ListUnderfilledSections handles GET /api/v1/registrar/underfilled-sections.
func (h *Handler) ListUnderfilledSections(c *gin.Context) {
	handleSemesterList(c, h.svc.ListUnderfilledSections, toUnderfilledSectionsResponse)
}

// ListCorequisiteReviews handles GET /api/v1/registrar/corequisite-reviews.
func (h *Handler) ListCorequisiteReviews(c *gin.Context) {
	handleSemesterList(c, h.svc.ListCorequisiteReviews, toCorequisiteReviewsResponse)
}

// CancelUnderfilledSection handles POST /api/v1/registrar/cancel-section.
func (h *Handler) CancelUnderfilledSection(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	var req cancelUnderfilledRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	affected, err := h.svc.CancelUnderfilled(c.Request.Context(), digest, CancelUnderfilledInput{
		SectionID: SectionID(req.SectionID),
		Reason:    req.Reason,
	})
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, cancelUnderfilledResponse{Affected: affected})
}

func requireSessionDigest(c *gin.Context) (middleware.SessionDigest, bool) {
	digest, ok := middleware.SessionDigestFromContext(c.Request.Context())
	if !ok {
		httpx.WriteError(c, httpx.ErrUnauthorized)
		return middleware.SessionDigest{}, false
	}
	return digest, true
}

func handleSemesterList[T any, R any](
	c *gin.Context,
	fetch func(context.Context, middleware.SessionDigest, SemesterID) ([]T, error),
	mapResp func([]T) R,
) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	semesterID, err := httpx.ParsePositiveID(c.Query("semester_id"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	items, err := fetch(c.Request.Context(), digest, SemesterID(semesterID))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, mapResp(items))
}
