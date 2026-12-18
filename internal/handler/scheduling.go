package handler

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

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

type semestersResponse struct {
	Items []semesterSummaryResponse `json:"items"`
}

type semesterPeriodResponse struct {
	PeriodID    int64      `json:"period_id"`
	Phase       string     `json:"phase"`
	OpensAt     *time.Time `json:"opens_at"`
	ClosesAt    *time.Time `json:"closes_at"`
	CanRegister bool       `json:"can_register"`
	CanSwitch   bool       `json:"can_switch"`
	CanCancel   bool       `json:"can_cancel"`
}

type semesterSummaryResponse struct {
	SemesterID           int64                    `json:"semester_id"`
	Code                 string                   `json:"code"`
	DefaultMaxCredits    int16                    `json:"default_max_credits"`
	MinCredits           *int16                   `json:"min_credits"`
	AcademicYearStart    *int16                   `json:"academic_year_start"`
	TermNo               *int16                   `json:"term_no"`
	TermType             *string                  `json:"term_type"`
	Week1Monday          *string                  `json:"week1_monday"`
	TeachingWeeks        *int16                   `json:"teaching_weeks"`
	EffectiveCreditLimit *int16                   `json:"effective_credit_limit"`
	ActivePeriod         *semesterPeriodResponse  `json:"active_period"`
	Periods              []semesterPeriodResponse `json:"periods"`
}

type offeringsResponse struct {
	Items    []offeringSummaryResponse `json:"items"`
	Page     int32                     `json:"page"`
	PageSize int32                     `json:"page_size"`
	Total    int64                     `json:"total"`
}

type offeringSummaryResponse struct {
	OfferingID     int64  `json:"offering_id"`
	SemesterID     int64  `json:"semester_id"`
	CourseID       int64  `json:"course_id"`
	CourseCode     string `json:"course_code"`
	CourseName     string `json:"course_name"`
	Credits        int16  `json:"credits"`
	IsCommon       bool   `json:"is_common"`
	SectionCount   int32  `json:"section_count"`
	AvailableSeats int32  `json:"available_seats"`
}

// SchedulingHandler exposes HTTP endpoints for semesters, course offerings, and section options.
type SchedulingHandler struct {
	svc *service.SchedulingService
}

// NewSchedulingHandler constructs a scheduling HTTP handler backed by svc.
func NewSchedulingHandler(svc *service.SchedulingService) *SchedulingHandler {
	return &SchedulingHandler{svc: svc}
}

// ListSemesters handles GET /api/v1/semesters.
func (h *SchedulingHandler) ListSemesters(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	items, err := h.svc.ListSemesters(c.Request.Context(), digest)
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, toSemestersResponse(items))
}

// ListSemesterOfferings handles GET /api/v1/semesters/:id/offerings.
func (h *SchedulingHandler) ListSemesterOfferings(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	id, err := httpx.ParsePositiveID(c.Param("id"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	page, err := parseOptionalInt32(c.Query("page"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}
	pageSize, err := parseOptionalInt32(c.Query("page_size"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	result, err := h.svc.ListSemesterOfferings(c.Request.Context(), digest, entity.OfferingSearchInput{
		SemesterID: entity.SemesterID(id),
		Query:      c.Query("q"),
		Page:       page,
		PageSize:   pageSize,
	})
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, toOfferingsResponse(result))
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

func parseOptionalInt32(raw string) (int32, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	val, err := strconv.ParseInt(trimmed, 10, 32)
	if err != nil || val <= 0 {
		return 0, fmt.Errorf("query parameter must be a positive integer: %w", httpx.ErrInvalidRequest)
	}
	return int32(val), nil
}

func toSemestersResponse(semesters []entity.SemesterSummary) semestersResponse {
	items := make([]semesterSummaryResponse, 0, len(semesters))
	for _, s := range semesters {
		var active *semesterPeriodResponse
		if s.ActivePeriod != nil {
			p := toSemesterPeriodResponse(*s.ActivePeriod)
			active = &p
		}
		periods := make([]semesterPeriodResponse, 0, len(s.Periods))
		for _, p := range s.Periods {
			periods = append(periods, toSemesterPeriodResponse(p))
		}
		items = append(items, semesterSummaryResponse{
			SemesterID:           int64(s.SemesterID),
			Code:                 s.Code,
			DefaultMaxCredits:    s.DefaultMaxCredits,
			MinCredits:           copyPtr(s.MinCredits),
			AcademicYearStart:    copyPtr(s.AcademicYearStart),
			TermNo:               copyPtr(s.TermNo),
			TermType:             copyPtr(s.TermType),
			Week1Monday:          copyPtr(s.Week1Monday),
			TeachingWeeks:        copyPtr(s.TeachingWeeks),
			EffectiveCreditLimit: copyPtr(s.EffectiveCreditLimit),
			ActivePeriod:         active,
			Periods:              periods,
		})
	}
	return semestersResponse{Items: items}
}

func toSemesterPeriodResponse(p entity.SemesterPeriod) semesterPeriodResponse {
	return semesterPeriodResponse{
		PeriodID:    p.PeriodID,
		Phase:       p.Phase,
		OpensAt:     copyPtr(p.OpensAt),
		ClosesAt:    copyPtr(p.ClosesAt),
		CanRegister: p.CanRegister,
		CanSwitch:   p.CanSwitch,
		CanCancel:   p.CanCancel,
	}
}

func toOfferingsResponse(page entity.OfferingPage) offeringsResponse {
	items := make([]offeringSummaryResponse, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, offeringSummaryResponse{
			OfferingID:     int64(item.OfferingID),
			SemesterID:     int64(item.SemesterID),
			CourseID:       int64(item.CourseID),
			CourseCode:     item.CourseCode,
			CourseName:     item.CourseName,
			Credits:        item.Credits,
			IsCommon:       item.IsCommon,
			SectionCount:   item.SectionCount,
			AvailableSeats: item.AvailableSeats,
		})
	}
	return offeringsResponse{
		Items:    items,
		Page:     page.Page,
		PageSize: page.PageSize,
		Total:    page.Total,
	}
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
