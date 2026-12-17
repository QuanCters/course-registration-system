package registration

import (
	"context"
	"fmt"
	"strings"

	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

// Store defines the persistence operations required by Service.
type Store interface {
	RequestSection(ctx context.Context, digest middleware.SessionDigest, input RequestSectionInput) (Receipt, error)
	CancelEnrollment(ctx context.Context, digest middleware.SessionDigest, enrollmentID EnrollmentID) error
	ListMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]Enrollment, error)
	ListUnderfilledSections(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]UnderfilledSection, error)
	ListCorequisiteReviews(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]CorequisiteReview, error)
	CancelUnderfilled(ctx context.Context, digest middleware.SessionDigest, input CancelUnderfilledInput) (int32, error)
}

// Service implements student registration and registrar review/cancellation workflows.
type Service struct {
	repo Store
}

// NewService constructs a Service backed by repo.
func NewService(repo Store) *Service {
	return &Service{repo: repo}
}

// RequestSection validates input and submits a section registration or switch request.
func (s *Service) RequestSection(ctx context.Context, digest middleware.SessionDigest, input RequestSectionInput) (Receipt, error) {
	if input.SectionID <= 0 {
		return Receipt{}, fmt.Errorf("section id must be positive: %w", httpx.ErrInvalidRequest)
	}
	if input.LabID != nil && *input.LabID <= 0 {
		return Receipt{}, fmt.Errorf("lab id must be positive: %w", httpx.ErrInvalidRequest)
	}
	if input.ExistingID != nil && *input.ExistingID <= 0 {
		return Receipt{}, fmt.Errorf("existing enrollment id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.RequestSection(ctx, digest, input)
}

// CancelEnrollment validates enrollmentID and cancels an active student enrollment.
func (s *Service) CancelEnrollment(ctx context.Context, digest middleware.SessionDigest, enrollmentID EnrollmentID) error {
	if enrollmentID <= 0 {
		return fmt.Errorf("enrollment id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.CancelEnrollment(ctx, digest, enrollmentID)
}

// ListMyEnrollments validates semesterID and returns the caller's enrollments for that semester.
func (s *Service) ListMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]Enrollment, error) {
	if semesterID <= 0 {
		return nil, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListMyEnrollments(ctx, digest, semesterID)
}

// ListUnderfilledSections validates semesterID and returns underfilled sections for registrar review.
func (s *Service) ListUnderfilledSections(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]UnderfilledSection, error) {
	if semesterID <= 0 {
		return nil, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListUnderfilledSections(ctx, digest, semesterID)
}

// ListCorequisiteReviews validates semesterID and returns corequisite review rows for registrar inspection.
func (s *Service) ListCorequisiteReviews(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]CorequisiteReview, error) {
	if semesterID <= 0 {
		return nil, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListCorequisiteReviews(ctx, digest, semesterID)
}

// CancelUnderfilled validates input and cancels an underfilled section as a registrar.
func (s *Service) CancelUnderfilled(ctx context.Context, digest middleware.SessionDigest, input CancelUnderfilledInput) (int32, error) {
	if input.SectionID <= 0 {
		return 0, fmt.Errorf("section id must be positive: %w", httpx.ErrInvalidRequest)
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return 0, fmt.Errorf("reason is required: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.CancelUnderfilled(ctx, digest, CancelUnderfilledInput{
		SectionID: input.SectionID,
		Reason:    reason,
	})
}
