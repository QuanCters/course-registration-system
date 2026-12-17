package scheduling

import (
	"context"
	"fmt"

	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

// Store defines the persistence operations required by Service.
type Store interface {
	ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID OfferingID) ([]ClassOption, error)
}

// Service implements scheduling read workflows.
type Service struct {
	repo Store
}

// NewService constructs a Service backed by repo.
func NewService(repo Store) *Service {
	return &Service{repo: repo}
}

// ListClassOptions validates offeringID and returns available section/lab options for the caller.
func (s *Service) ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID OfferingID) ([]ClassOption, error) {
	if offeringID <= 0 {
		return nil, fmt.Errorf("offering id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.ListClassOptions(ctx, digest, offeringID)
}
