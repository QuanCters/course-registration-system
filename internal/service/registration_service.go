package service

import (
	"context"
	"fmt"
	"strings"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

// RegistrationStore defines the persistence operations required by RegistrationService.
type RegistrationStore interface {
	RequestSection(ctx context.Context, digest middleware.SessionDigest, input entity.RequestSectionInput) (entity.Receipt, error)
	CancelEnrollment(ctx context.Context, digest middleware.SessionDigest, input entity.CancelEnrollmentInput) error
	GetRegistrationRequestStatus(ctx context.Context, digest middleware.SessionDigest, requestID string) (entity.RegistrationRequestStatus, error)
	ListMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.Enrollment, error)
	ListMyEnrollmentDetails(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.EnrollmentDetail, error)
	ListUnderfilledSections(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.UnderfilledSection, error)
	ListCorequisiteReviews(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.CorequisiteReview, error)
	CancelUnderfilled(ctx context.Context, digest middleware.SessionDigest, input entity.CancelUnderfilledInput) (int32, error)
}

// RegistrationService implements student registration and registrar review/cancellation workflows.
type RegistrationService struct {
	repo RegistrationStore
}

// NewRegistrationService constructs a RegistrationService backed by repo.
func NewRegistrationService(repo RegistrationStore) *RegistrationService {
	return &RegistrationService{repo: repo}
}

// RequestSection validates input and submits a section registration or switch request.
func (s *RegistrationService) RequestSection(ctx context.Context, digest middleware.SessionDigest, input entity.RequestSectionInput) (entity.Receipt, error) {
	if input.SectionID <= 0 {
		return entity.Receipt{}, fmt.Errorf("section id must be positive: %w", httpx.ErrInvalidRequest)
	}
	if input.LabID != nil && *input.LabID <= 0 {
		return entity.Receipt{}, fmt.Errorf("lab id must be positive: %w", httpx.ErrInvalidRequest)
	}
	if input.ExistingID != nil && *input.ExistingID <= 0 {
		return entity.Receipt{}, fmt.Errorf("existing enrollment id must be positive: %w", httpx.ErrInvalidRequest)
	}
	normalizedReqID, err := normalizeOptionalRequestID(input.RequestID)
	if err != nil {
		return entity.Receipt{}, err
	}
	input.RequestID = normalizedReqID
	return s.repo.RequestSection(ctx, digest, input)
}

// CancelEnrollment validates input and cancels an active student enrollment.
func (s *RegistrationService) CancelEnrollment(ctx context.Context, digest middleware.SessionDigest, input entity.CancelEnrollmentInput) error {
	if input.EnrollmentID <= 0 {
		return fmt.Errorf("enrollment id must be positive: %w", httpx.ErrInvalidRequest)
	}
	normalizedReqID, err := normalizeOptionalRequestID(input.RequestID)
	if err != nil {
		return err
	}
	input.RequestID = normalizedReqID
	return s.repo.CancelEnrollment(ctx, digest, input)
}

// GetRegistrationRequestStatus validates requestID and queries the final persisted outcome of a write request.
func (s *RegistrationService) GetRegistrationRequestStatus(ctx context.Context, digest middleware.SessionDigest, requestID string) (entity.RegistrationRequestStatus, error) {
	normalized, err := entity.NormalizeUUID(requestID)
	if err != nil {
		return entity.RegistrationRequestStatus{}, fmt.Errorf("request_id must be a valid uuid: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.GetRegistrationRequestStatus(ctx, digest, normalized)
}

func normalizeOptionalRequestID(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	normalized, err := entity.NormalizeUUID(*raw)
	if err != nil {
		return nil, fmt.Errorf("request_id must be a valid uuid: %w", httpx.ErrInvalidRequest)
	}
	return &normalized, nil
}

// ListMyEnrollments validates semesterID and returns the caller's enrollments for that semester.
func (s *RegistrationService) ListMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.Enrollment, error) {
	if semesterID <= 0 {
		return nil, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListMyEnrollments(ctx, digest, semesterID)
}

// ListMyEnrollmentDetails validates semesterID and returns detailed enrollments with course/section/lab labels.
func (s *RegistrationService) ListMyEnrollmentDetails(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.EnrollmentDetail, error) {
	if semesterID <= 0 {
		return nil, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListMyEnrollmentDetails(ctx, digest, semesterID)
}

// ListUnderfilledSections validates semesterID and returns underfilled sections for registrar review.
func (s *RegistrationService) ListUnderfilledSections(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.UnderfilledSection, error) {
	if semesterID <= 0 {
		return nil, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListUnderfilledSections(ctx, digest, semesterID)
}

// ListCorequisiteReviews validates semesterID and returns corequisite review rows for registrar inspection.
func (s *RegistrationService) ListCorequisiteReviews(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.CorequisiteReview, error) {
	if semesterID <= 0 {
		return nil, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListCorequisiteReviews(ctx, digest, semesterID)
}

// CancelUnderfilled validates input and cancels an underfilled section as a registrar.
func (s *RegistrationService) CancelUnderfilled(ctx context.Context, digest middleware.SessionDigest, input entity.CancelUnderfilledInput) (int32, error) {
	if input.SectionID <= 0 {
		return 0, fmt.Errorf("section id must be positive: %w", httpx.ErrInvalidRequest)
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return 0, fmt.Errorf("reason is required: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.CancelUnderfilled(ctx, digest, entity.CancelUnderfilledInput{
		SectionID: input.SectionID,
		Reason:    reason,
	})
}
