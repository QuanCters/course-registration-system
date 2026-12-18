package dao

import (
	"context"
	"fmt"

	"course-registration-system/internal/database"
	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

const classOptionsMaxAttempts = 3

// SchedulingDAO executes scheduling queries against PostgreSQL api.* functions.
type SchedulingDAO struct {
	q database.Querier
}

// NewSchedulingDAO constructs a SchedulingDAO backed by q.
func NewSchedulingDAO(q database.Querier) *SchedulingDAO {
	return &SchedulingDAO{q: q}
}

// ListClassOptions fetches registration options for offeringID on behalf of the session
// identified by digest, retrying serialization failures up to 3 total attempts.
func (d *SchedulingDAO) ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID entity.OfferingID) ([]entity.ClassOption, error) {
	var rows []database.SchedulingRegistrationOption
	err := httpx.RetryOnSerializationConflict(ctx, classOptionsMaxAttempts, func() error {
		var err error
		rows, err = d.q.ClassOptions(ctx, database.ClassOptionsParams{
			TokenDigest: digest.Bytes(),
			OfferingID:  int64(offeringID),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list class options: %w", err)
	}

	options := make([]entity.ClassOption, 0, len(rows))
	for _, row := range rows {
		options = append(options, entity.ClassOption{
			OfferingID:        entity.OfferingID(row.OfferingID),
			SectionID:         entity.SectionID(row.SectionID),
			SectionCode:       row.SectionCode,
			LabID:             convertPtr[int64, entity.LabID](row.LabID),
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
