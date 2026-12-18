package service

import (
	"context"
	"fmt"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

// SchedulingStore defines the persistence operations required by SchedulingService.
type SchedulingStore interface {
	ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID entity.OfferingID) ([]entity.ClassOption, error)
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
