package handler

import (
	"net/http"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
)

// ClassOptionsResponse is the JSON response payload for GET /api/v1/offerings/:id/sections.
type ClassOptionsResponse struct {
	Items []ClassOptionResponse `json:"items"`
}

// ClassOptionResponse is a single section/lab registration option in ClassOptionsResponse.
type ClassOptionResponse struct {
	OfferingID        int64   `json:"offering_id"`
	SectionID         int64   `json:"section_id"`
	SectionCode       string  `json:"section_code"`
	LabID             *int64  `json:"lab_id"`
	LabCode           *string `json:"lab_code"`
	SectionCapacity   int16   `json:"section_capacity"`
	LabCapacity       *int16  `json:"lab_capacity"`
	SectionEnrollment int32   `json:"section_enrollment"`
	LabEnrollment     *int32  `json:"lab_enrollment"`
	SectionRemaining  int32   `json:"section_remaining"`
	LabRemaining      *int32  `json:"lab_remaining"`
	AvailableSeats    int32   `json:"available_seats"`
}

// SchedulingHandler exposes HTTP endpoints for course offering section options.
type SchedulingHandler struct {
	svc *service.SchedulingService
}

// NewSchedulingHandler constructs a scheduling HTTP handler backed by svc.
func NewSchedulingHandler(svc *service.SchedulingService) *SchedulingHandler {
	return &SchedulingHandler{svc: svc}
}

// ListOfferingSections handles GET /api/v1/offerings/:id/sections.
func (h *SchedulingHandler) ListOfferingSections(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	id, err := httpx.ParsePositiveID(c.Param("id"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	options, err := h.svc.ListClassOptions(c.Request.Context(), digest, entity.OfferingID(id))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, toClassOptionsResponse(options))
}

func toClassOptionsResponse(options []entity.ClassOption) ClassOptionsResponse {
	// Always allocate a non-nil slice so empty responses serialize as {"items":[]} rather than null.
	items := make([]ClassOptionResponse, 0, len(options))
	for _, opt := range options {
		items = append(items, ClassOptionResponse{
			OfferingID:        int64(opt.OfferingID),
			SectionID:         int64(opt.SectionID),
			SectionCode:       opt.SectionCode,
			LabID:             convertPtr[entity.LabID, int64](opt.LabID),
			LabCode:           copyPtr(opt.LabCode),
			SectionCapacity:   opt.SectionCapacity,
			LabCapacity:       copyPtr(opt.LabCapacity),
			SectionEnrollment: opt.SectionEnrollment,
			LabEnrollment:     copyPtr(opt.LabEnrollment),
			SectionRemaining:  opt.SectionRemaining,
			LabRemaining:      copyPtr(opt.LabRemaining),
			AvailableSeats:    opt.AvailableSeats,
		})
	}
	return ClassOptionsResponse{Items: items}
}
