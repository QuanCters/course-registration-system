package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

const (
	defaultOfferingsPage     int32 = 1
	defaultOfferingsPageSize int32 = 20
	maxOfferingsPageSize     int32 = 100
	maxOfferingQueryRunes          = 100
)

// SchedulingStore defines the persistence operations required by SchedulingService.
type SchedulingStore interface {
	ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID entity.OfferingID) ([]entity.ClassOption, error)
	ListSemesters(ctx context.Context, digest middleware.SessionDigest) ([]entity.SemesterSummary, error)
	ListSemesterOfferings(ctx context.Context, digest middleware.SessionDigest, input entity.OfferingSearchInput) (entity.OfferingPage, error)
}

// SchedulingService implements scheduling read workflows.
type SchedulingService struct {
	repo SchedulingStore
}

// NewSchedulingService constructs a SchedulingService backed by repo.
func NewSchedulingService(repo SchedulingStore) *SchedulingService {
	return &SchedulingService{repo: repo}
}

// ListClassOptions validates offeringID and returns available section/lab options for the caller.
func (s *SchedulingService) ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID entity.OfferingID) ([]entity.ClassOption, error) {
	if offeringID <= 0 {
		return nil, fmt.Errorf("offering id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListClassOptions(ctx, digest, offeringID)
}

// ListSemesters returns configured semesters, active windows, and phase action permissions.
func (s *SchedulingService) ListSemesters(ctx context.Context, digest middleware.SessionDigest) ([]entity.SemesterSummary, error) {
	return s.repo.ListSemesters(ctx, digest)
}

// ListSemesterOfferings validates search and pagination parameters and lists open offerings for a semester.
func (s *SchedulingService) ListSemesterOfferings(ctx context.Context, digest middleware.SessionDigest, input entity.OfferingSearchInput) (entity.OfferingPage, error) {
	if input.SemesterID <= 0 {
		return entity.OfferingPage{}, fmt.Errorf("semester id must be positive: %w", httpx.ErrInvalidRequest)
	}
	if input.Page == 0 {
		input.Page = defaultOfferingsPage
	}
	if input.Page < 1 {
		return entity.OfferingPage{}, fmt.Errorf("page must be positive: %w", httpx.ErrInvalidRequest)
	}
	if input.PageSize == 0 {
		input.PageSize = defaultOfferingsPageSize
	}
	if input.PageSize < 1 || input.PageSize > maxOfferingsPageSize {
		return entity.OfferingPage{}, fmt.Errorf("page_size must be between 1 and %d: %w", maxOfferingsPageSize, httpx.ErrInvalidRequest)
	}
	offset64 := int64(input.Page-1) * int64(input.PageSize)
	if offset64 < 0 || offset64 > math.MaxInt32 {
		return entity.OfferingPage{}, fmt.Errorf("page offset out of range: %w", httpx.ErrInvalidRequest)
	}
	input.Query = strings.TrimSpace(input.Query)
	if utf8.RuneCountInString(input.Query) > maxOfferingQueryRunes {
		return entity.OfferingPage{}, fmt.Errorf("q must not exceed %d characters: %w", maxOfferingQueryRunes, httpx.ErrInvalidRequest)
	}
	return s.repo.ListSemesterOfferings(ctx, digest, input)
}
