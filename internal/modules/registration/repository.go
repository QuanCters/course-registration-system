package registration

import (
	"context"
	"fmt"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/jackc/pgx/v5/pgtype"
)

const (
	retryMaxAttempts = 3

	requestSectionSQL = `SELECT turn_no, accepted, result_code, detail, enrollment_id, policy_code FROM api.request_section($1, $2, $3, $4)`
	myEnrollmentsSQL  = `SELECT enrollment_id, offering_id, section_id, lab_id, credits, status FROM api.my_enrollments($1, $2)`
)

// Repository executes registration and registrar workflows against PostgreSQL api.* functions.
type Repository struct {
	q  database.Querier
	db database.DBTX
}

var _ Store = (*Repository)(nil)

// NewRepository constructs a Repository backed by q and db.
func NewRepository(q database.Querier, db database.DBTX) *Repository {
	return &Repository{q: q, db: db}
}

// RequestSection invokes api.request_section exactly once without automatic retry so turn numbers
// and receipt writes are never duplicated on serialization conflicts.
func (r *Repository) RequestSection(ctx context.Context, digest middleware.SessionDigest, input RequestSectionInput) (Receipt, error) {
	labArg := convertPtr[LabID, int64](input.LabID)
	existingArg := convertPtr[EnrollmentID, int64](input.ExistingID)

	var (
		turnNo       int64
		accepted     bool
		resultCode   string
		detail       string
		enrollmentID *int64
		policyCode   pgtype.Text
	)

	err := r.db.QueryRow(ctx, requestSectionSQL, digest.Bytes(), int64(input.SectionID), labArg, existingArg).Scan(
		&turnNo,
		&accepted,
		&resultCode,
		&detail,
		&enrollmentID,
		&policyCode,
	)
	if err != nil {
		return Receipt{}, fmt.Errorf("request section: %w", err)
	}

	return Receipt{
		TurnNo:       turnNo,
		Accepted:     accepted,
		ResultCode:   resultCode,
		Detail:       detail,
		EnrollmentID: convertPtr[int64, EnrollmentID](enrollmentID),
		PolicyCode:   policyCode.String,
	}, nil
}

// CancelEnrollment invokes api.cancel_enrollment without automatic retry.
func (r *Repository) CancelEnrollment(ctx context.Context, digest middleware.SessionDigest, enrollmentID EnrollmentID) error {
	if err := r.q.CancelEnrollment(ctx, database.CancelEnrollmentParams{
		TokenDigest:  digest.Bytes(),
		EnrollmentID: int64(enrollmentID),
	}); err != nil {
		return fmt.Errorf("cancel enrollment: %w", err)
	}
	return nil
}

// ListMyEnrollments queries api.my_enrollments for semesterID, retrying 40001 up to 3 attempts.
func (r *Repository) ListMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]Enrollment, error) {
	var enrollments []Enrollment
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		items, err := r.queryMyEnrollments(ctx, digest, semesterID)
		if err != nil {
			return err
		}
		enrollments = items
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list my enrollments: %w", err)
	}
	return enrollments, nil
}

func (r *Repository) queryMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]Enrollment, error) {
	rows, err := r.db.Query(ctx, myEnrollmentsSQL, digest.Bytes(), int64(semesterID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Enrollment, 0)
	for rows.Next() {
		var (
			enrollmentID int64
			offeringID   int64
			sectionID    int64
			labID        *int64
			credits      int16
			status       string
		)
		if err := rows.Scan(&enrollmentID, &offeringID, &sectionID, &labID, &credits, &status); err != nil {
			return nil, err
		}
		items = append(items, Enrollment{
			EnrollmentID: EnrollmentID(enrollmentID),
			OfferingID:   OfferingID(offeringID),
			SectionID:    SectionID(sectionID),
			LabID:        convertPtr[int64, LabID](labID),
			Credits:      credits,
			Status:       status,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// ListUnderfilledSections queries api.underfilled for semesterID, retrying 40001 up to 3 attempts.
func (r *Repository) ListUnderfilledSections(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]UnderfilledSection, error) {
	var rows []database.SchedulingUnderfilledSection
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		var err error
		rows, err = r.q.UnderfilledSections(ctx, database.UnderfilledSectionsParams{
			TokenDigest: digest.Bytes(),
			SemesterID:  int64(semesterID),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list underfilled sections: %w", err)
	}

	sections := make([]UnderfilledSection, 0, len(rows))
	for _, row := range rows {
		sections = append(sections, UnderfilledSection{
			SectionID:      SectionID(row.SectionID),
			SectionCode:    row.SectionCode,
			OfferingID:     OfferingID(row.OfferingID),
			SemesterID:     SemesterID(row.SemesterID),
			CourseID:       CourseID(row.CourseID),
			Capacity:       row.Capacity,
			MinEnrollment:  copyPtr(row.MinEnrollment),
			ActiveCount:    row.ActiveCount,
			RemainingSeats: row.RemainingSeats,
			CancelledAt:    timestamptzPtr(row.CancelledAt),
			HasResults:     row.HasResults,
			Underfilled:    row.Underfilled,
			MissingCount:   row.MissingCount,
		})
	}
	return sections, nil
}

// ListCorequisiteReviews queries api.review_corequisites for semesterID, retrying 40001 up to 3 attempts.
func (r *Repository) ListCorequisiteReviews(ctx context.Context, digest middleware.SessionDigest, semesterID SemesterID) ([]CorequisiteReview, error) {
	var rows []database.RegistrationCorequisiteReview
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		var err error
		rows, err = r.q.ReviewCorequisites(ctx, database.ReviewCorequisitesParams{
			TokenDigest: digest.Bytes(),
			SemesterID:  int64(semesterID),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list corequisite reviews: %w", err)
	}

	reviews := make([]CorequisiteReview, 0, len(rows))
	for _, row := range rows {
		var lastCancellationAt time.Time
		if row.LastCancellationAt.Valid {
			lastCancellationAt = row.LastCancellationAt.Time
		}
		reviews = append(reviews, CorequisiteReview{
			EnrollmentID:        EnrollmentID(row.EnrollmentID),
			StudentID:           StudentID(row.StudentID),
			SectionID:           SectionID(row.SectionID),
			LabID:               convertPtr[int64, LabID](row.LabID),
			SemesterID:          SemesterID(row.SemesterID),
			CourseID:            CourseID(row.CourseID),
			GroupNo:             row.GroupNo,
			CancelledSectionIDs: convertSlice[int64, SectionID](row.CancelledSectionIds),
			LastCancellationAt:  lastCancellationAt,
			MissingRequirement:  row.MissingRequirement,
		})
	}
	return reviews, nil
}

// CancelUnderfilled invokes api.cancel_underfilled, retrying 40001 up to 3 attempts.
func (r *Repository) CancelUnderfilled(ctx context.Context, digest middleware.SessionDigest, input CancelUnderfilledInput) (int32, error) {
	var affected int32
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		var err error
		affected, err = r.q.CancelUnderfilled(ctx, database.CancelUnderfilledParams{
			TokenDigest: digest.Bytes(),
			SectionID:   int64(input.SectionID),
			Reason:      input.Reason,
		})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("cancel underfilled section: %w", err)
	}
	return affected, nil
}

func timestamptzPtr(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	t := ts.Time
	return &t
}
