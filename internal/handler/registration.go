package handler

import (
	"context"
	"net/http"
	"time"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
)

type requestSectionRequest struct {
	SectionID  int64   `json:"section_id"`
	LabID      *int64  `json:"lab_id"`
	ExistingID *int64  `json:"existing_id"`
	RequestID  *string `json:"request_id"`
}

type receiptResponse struct {
	TurnNo       int64  `json:"turn_no"`
	Accepted     bool   `json:"accepted"`
	ResultCode   string `json:"result_code"`
	Detail       string `json:"detail"`
	EnrollmentID *int64 `json:"enrollment_id"`
	PolicyCode   string `json:"policy_code"`
}

type cancelEnrollmentRequest struct {
	EnrollmentID int64   `json:"enrollment_id"`
	RequestID    *string `json:"request_id"`
}

type registrationRequestStatusResponse struct {
	RequestID  string               `json:"request_id"`
	Found      bool                 `json:"found"`
	Operation  string               `json:"operation,omitempty"`
	Status     string               `json:"status,omitempty"`
	HTTPStatus int16                `json:"http_status,omitempty"`
	Receipt    *receiptResponse     `json:"receipt,omitempty"`
	Error      *httpx.ErrorResponse `json:"error,omitempty"`
}

type myEnrollmentsResponse struct {
	Items []myEnrollmentResponse `json:"items"`
}

type myEnrollmentResponse struct {
	EnrollmentID int64  `json:"enrollment_id"`
	OfferingID   int64  `json:"offering_id"`
	SectionID    int64  `json:"section_id"`
	LabID        *int64 `json:"lab_id"`
	Credits      int16  `json:"credits"`
	Status       string `json:"status"`
}

type myEnrollmentDetailsResponse struct {
	Items []myEnrollmentDetailResponse `json:"items"`
}

type myEnrollmentDetailResponse struct {
	EnrollmentID int64   `json:"enrollment_id"`
	OfferingID   int64   `json:"offering_id"`
	CourseID     int64   `json:"course_id"`
	CourseCode   string  `json:"course_code"`
	CourseName   string  `json:"course_name"`
	SectionID    int64   `json:"section_id"`
	SectionCode  string  `json:"section_code"`
	LabID        *int64  `json:"lab_id"`
	LabCode      *string `json:"lab_code"`
	Credits      int16   `json:"credits"`
	Status       string  `json:"status"`
}

type underfilledSectionsResponse struct {
	Items []underfilledSectionResponse `json:"items"`
}

type underfilledSectionResponse struct {
	SectionID      int64      `json:"section_id"`
	SectionCode    string     `json:"section_code"`
	OfferingID     int64      `json:"offering_id"`
	SemesterID     int64      `json:"semester_id"`
	CourseID       int64      `json:"course_id"`
	Capacity       int16      `json:"capacity"`
	MinEnrollment  *int16     `json:"min_enrollment"`
	ActiveCount    int32      `json:"active_count"`
	RemainingSeats int32      `json:"remaining_seats"`
	CancelledAt    *time.Time `json:"cancelled_at"`
	HasResults     bool       `json:"has_results"`
	Underfilled    bool       `json:"underfilled"`
	MissingCount   int32      `json:"missing_count"`
}

type corequisiteReviewsResponse struct {
	Items []corequisiteReviewResponse `json:"items"`
}

type corequisiteReviewResponse struct {
	EnrollmentID        int64     `json:"enrollment_id"`
	StudentID           int64     `json:"student_id"`
	SectionID           int64     `json:"section_id"`
	LabID               *int64    `json:"lab_id"`
	SemesterID          int64     `json:"semester_id"`
	CourseID            int64     `json:"course_id"`
	GroupNo             int32     `json:"group_no"`
	CancelledSectionIDs []int64   `json:"cancelled_section_ids"`
	LastCancellationAt  time.Time `json:"last_cancellation_at"`
	MissingRequirement  string    `json:"missing_requirement"`
}

type cancelUnderfilledRequest struct {
	SectionID int64  `json:"section_id"`
	Reason    string `json:"reason"`
}

type cancelUnderfilledResponse struct {
	Affected int32 `json:"affected"`
}

const defaultRegistrationWriteTimeout = 23 * time.Second

// RegistrationHandler exposes HTTP endpoints for student registration and registrar section workflows.
type RegistrationHandler struct {
	svc          *service.RegistrationService
	writeTimeout time.Duration
}

// NewRegistrationHandler constructs a registration HTTP handler backed by svc with the default write timeout.
func NewRegistrationHandler(svc *service.RegistrationService) *RegistrationHandler {
	return &RegistrationHandler{svc: svc, writeTimeout: defaultRegistrationWriteTimeout}
}

// NewRegistrationHandlerWithTimeout constructs a registration HTTP handler with a configured write context timeout.
func NewRegistrationHandlerWithTimeout(svc *service.RegistrationService, writeTimeout time.Duration) *RegistrationHandler {
	if writeTimeout <= 0 {
		writeTimeout = defaultRegistrationWriteTimeout
	}
	return &RegistrationHandler{svc: svc, writeTimeout: writeTimeout}
}

// RequestSection handles POST /api/v1/registrations.
func (h *RegistrationHandler) RequestSection(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	var req requestSectionRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), h.writeTimeout)
	defer cancel()

	receipt, err := h.svc.RequestSection(ctx, digest, entity.RequestSectionInput{
		SectionID:  entity.SectionID(req.SectionID),
		LabID:      convertPtr[int64, entity.LabID](req.LabID),
		ExistingID: convertPtr[int64, entity.EnrollmentID](req.ExistingID),
		RequestID:  req.RequestID,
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
func (h *RegistrationHandler) CancelEnrollment(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	var req cancelEnrollmentRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), h.writeTimeout)
	defer cancel()

	if err := h.svc.CancelEnrollment(ctx, digest, entity.CancelEnrollmentInput{
		EnrollmentID: entity.EnrollmentID(req.EnrollmentID),
		RequestID:    req.RequestID,
	}); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// GetRegistrationRequestStatus handles GET /api/v1/registrations/requests/:requestId.
func (h *RegistrationHandler) GetRegistrationRequestStatus(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	status, err := h.svc.GetRegistrationRequestStatus(c.Request.Context(), digest, c.Param("requestId"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	resp := registrationRequestStatusResponse{
		RequestID:  status.RequestID,
		Found:      status.Found,
		Operation:  status.Operation,
		Status:     status.Status,
		HTTPStatus: status.HTTPStatus,
	}
	if status.Receipt != nil {
		r := toReceiptResponse(*status.Receipt)
		resp.Receipt = &r
	}
	if status.ErrorCode != "" {
		resp.Error = &httpx.ErrorResponse{
			Code:  status.ErrorCode,
			Error: status.ErrorDetail,
		}
	}
	c.JSON(http.StatusOK, resp)
}

// ListMyEnrollments handles GET /api/v1/enrollments.
func (h *RegistrationHandler) ListMyEnrollments(c *gin.Context) {
	handleSemesterList(c, h.svc.ListMyEnrollments, toMyEnrollmentsResponse)
}

// ListMyEnrollmentDetails handles GET /api/v1/enrollments/details.
func (h *RegistrationHandler) ListMyEnrollmentDetails(c *gin.Context) {
	handleSemesterList(c, h.svc.ListMyEnrollmentDetails, toMyEnrollmentDetailsResponse)
}

// ListUnderfilledSections handles GET /api/v1/registrar/underfilled-sections.
func (h *RegistrationHandler) ListUnderfilledSections(c *gin.Context) {
	handleSemesterList(c, h.svc.ListUnderfilledSections, toUnderfilledSectionsResponse)
}

// ListCorequisiteReviews handles GET /api/v1/registrar/corequisite-reviews.
func (h *RegistrationHandler) ListCorequisiteReviews(c *gin.Context) {
	handleSemesterList(c, h.svc.ListCorequisiteReviews, toCorequisiteReviewsResponse)
}

// CancelUnderfilledSection handles POST /api/v1/registrar/cancel-section.
func (h *RegistrationHandler) CancelUnderfilledSection(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	var req cancelUnderfilledRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	affected, err := h.svc.CancelUnderfilled(c.Request.Context(), digest, entity.CancelUnderfilledInput{
		SectionID: entity.SectionID(req.SectionID),
		Reason:    req.Reason,
	})
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, cancelUnderfilledResponse{Affected: affected})
}

func handleSemesterList[T any, R any](
	c *gin.Context,
	fetch func(context.Context, middleware.SessionDigest, entity.SemesterID) ([]T, error),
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

	items, err := fetch(c.Request.Context(), digest, entity.SemesterID(semesterID))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.JSON(http.StatusOK, mapResp(items))
}

func toReceiptResponse(r entity.Receipt) receiptResponse {
	return receiptResponse{
		TurnNo:       r.TurnNo,
		Accepted:     r.Accepted,
		ResultCode:   r.ResultCode,
		Detail:       r.Detail,
		EnrollmentID: convertPtr[entity.EnrollmentID, int64](r.EnrollmentID),
		PolicyCode:   r.PolicyCode,
	}
}

func toMyEnrollmentsResponse(enrollments []entity.Enrollment) myEnrollmentsResponse {
	items := make([]myEnrollmentResponse, 0, len(enrollments))
	for _, e := range enrollments {
		items = append(items, myEnrollmentResponse{
			EnrollmentID: int64(e.EnrollmentID),
			OfferingID:   int64(e.OfferingID),
			SectionID:    int64(e.SectionID),
			LabID:        convertPtr[entity.LabID, int64](e.LabID),
			Credits:      e.Credits,
			Status:       e.Status,
		})
	}
	return myEnrollmentsResponse{Items: items}
}

func toMyEnrollmentDetailsResponse(enrollments []entity.EnrollmentDetail) myEnrollmentDetailsResponse {
	items := make([]myEnrollmentDetailResponse, 0, len(enrollments))
	for _, e := range enrollments {
		items = append(items, myEnrollmentDetailResponse{
			EnrollmentID: int64(e.EnrollmentID),
			OfferingID:   int64(e.OfferingID),
			CourseID:     int64(e.CourseID),
			CourseCode:   e.CourseCode,
			CourseName:   e.CourseName,
			SectionID:    int64(e.SectionID),
			SectionCode:  e.SectionCode,
			LabID:        convertPtr[entity.LabID, int64](e.LabID),
			LabCode:      copyPtr(e.LabCode),
			Credits:      e.Credits,
			Status:       e.Status,
		})
	}
	return myEnrollmentDetailsResponse{Items: items}
}

func toUnderfilledSectionsResponse(sections []entity.UnderfilledSection) underfilledSectionsResponse {
	items := make([]underfilledSectionResponse, 0, len(sections))
	for _, s := range sections {
		items = append(items, underfilledSectionResponse{
			SectionID:      int64(s.SectionID),
			SectionCode:    s.SectionCode,
			OfferingID:     int64(s.OfferingID),
			SemesterID:     int64(s.SemesterID),
			CourseID:       int64(s.CourseID),
			Capacity:       s.Capacity,
			MinEnrollment:  copyPtr(s.MinEnrollment),
			ActiveCount:    s.ActiveCount,
			RemainingSeats: s.RemainingSeats,
			CancelledAt:    copyPtr(s.CancelledAt),
			HasResults:     s.HasResults,
			Underfilled:    s.Underfilled,
			MissingCount:   s.MissingCount,
		})
	}
	return underfilledSectionsResponse{Items: items}
}

func toCorequisiteReviewsResponse(reviews []entity.CorequisiteReview) corequisiteReviewsResponse {
	items := make([]corequisiteReviewResponse, 0, len(reviews))
	for _, r := range reviews {
		items = append(items, corequisiteReviewResponse{
			EnrollmentID:        int64(r.EnrollmentID),
			StudentID:           int64(r.StudentID),
			SectionID:           int64(r.SectionID),
			LabID:               convertPtr[entity.LabID, int64](r.LabID),
			SemesterID:          int64(r.SemesterID),
			CourseID:            int64(r.CourseID),
			GroupNo:             r.GroupNo,
			CancelledSectionIDs: convertSlice[entity.SectionID, int64](r.CancelledSectionIDs),
			LastCancellationAt:  r.LastCancellationAt,
			MissingRequirement:  r.MissingRequirement,
		})
	}
	return corequisiteReviewsResponse{Items: items}
}
