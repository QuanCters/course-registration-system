package registration

import "time"

type requestSectionRequest struct {
	SectionID  int64  `json:"section_id"`
	LabID      *int64 `json:"lab_id"`
	ExistingID *int64 `json:"existing_id"`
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
	EnrollmentID int64 `json:"enrollment_id"`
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

func toReceiptResponse(r Receipt) receiptResponse {
	return receiptResponse{
		TurnNo:       r.TurnNo,
		Accepted:     r.Accepted,
		ResultCode:   r.ResultCode,
		Detail:       r.Detail,
		EnrollmentID: convertPtr[EnrollmentID, int64](r.EnrollmentID),
		PolicyCode:   r.PolicyCode,
	}
}

func toMyEnrollmentsResponse(enrollments []Enrollment) myEnrollmentsResponse {
	items := make([]myEnrollmentResponse, 0, len(enrollments))
	for _, e := range enrollments {
		items = append(items, myEnrollmentResponse{
			EnrollmentID: int64(e.EnrollmentID),
			OfferingID:   int64(e.OfferingID),
			SectionID:    int64(e.SectionID),
			LabID:        convertPtr[LabID, int64](e.LabID),
			Credits:      e.Credits,
			Status:       e.Status,
		})
	}
	return myEnrollmentsResponse{Items: items}
}

func toUnderfilledSectionsResponse(sections []UnderfilledSection) underfilledSectionsResponse {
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

func toCorequisiteReviewsResponse(reviews []CorequisiteReview) corequisiteReviewsResponse {
	items := make([]corequisiteReviewResponse, 0, len(reviews))
	for _, r := range reviews {
		items = append(items, corequisiteReviewResponse{
			EnrollmentID:        int64(r.EnrollmentID),
			StudentID:           int64(r.StudentID),
			SectionID:           int64(r.SectionID),
			LabID:               convertPtr[LabID, int64](r.LabID),
			SemesterID:          int64(r.SemesterID),
			CourseID:            int64(r.CourseID),
			GroupNo:             r.GroupNo,
			CancelledSectionIDs: convertSlice[SectionID, int64](r.CancelledSectionIDs),
			LastCancellationAt:  r.LastCancellationAt,
			MissingRequirement:  r.MissingRequirement,
		})
	}
	return corequisiteReviewsResponse{Items: items}
}

func copyPtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func convertPtr[From ~int64, To ~int64](src *From) *To {
	if src == nil {
		return nil
	}
	v := To(*src)
	return &v
}

func convertSlice[From ~int64, To ~int64](src []From) []To {
	// Always allocate a non-nil slice so JSON arrays serialize as [] rather than null.
	out := make([]To, 0, len(src))
	for _, v := range src {
		out = append(out, To(v))
	}
	return out
}
