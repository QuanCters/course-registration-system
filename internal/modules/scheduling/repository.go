package scheduling

import (
	"context"
	"fmt"

	"course-registration-system/internal/database"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

const classOptionsMaxAttempts = 3

// Repository executes scheduling queries against PostgreSQL api.* functions.
type Repository struct {
	q database.Querier
}

var _ Store = (*Repository)(nil)

// NewRepository constructs a Repository backed by q.
func NewRepository(q database.Querier) *Repository {
	return &Repository{q: q}
}

// ListClassOptions fetches registration options for offeringID on behalf of the session
// identified by digest, retrying serialization failures up to 3 total attempts.
func (r *Repository) ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID OfferingID) ([]ClassOption, error) {
	var rows []database.SchedulingRegistrationOption
	err := httpx.RetryOnSerializationConflict(ctx, classOptionsMaxAttempts, func() error {
		var err error
		rows, err = r.q.ClassOptions(ctx, database.ClassOptionsParams{
			TokenDigest: digest.Bytes(),
			OfferingID:  int64(offeringID),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list class options: %w", err)
	}

	options := make([]ClassOption, 0, len(rows))
	for _, row := range rows {
		options = append(options, ClassOption{
			OfferingID:        OfferingID(row.OfferingID),
			SectionID:         SectionID(row.SectionID),
			SectionCode:       row.SectionCode,
			LabID:             convertPtr[int64, LabID](row.LabID),
			LabCode:           copyPtr(row.LabCode),
			SectionCapacity:   row.SectionCapacity,
			LabCapacity:       copyPtr(row.LabCapacity),
			SectionEnrollment: row.SectionEnrollment,
			LabEnrollment:     copyPtr(row.LabEnrollment),
			SectionRemaining:  row.SectionRemaining,
			LabRemaining:      copyPtr(row.LabRemaining),
			AvailableSeats:    row.AvailableSeats,
		})
	}
	return options, nil
}
