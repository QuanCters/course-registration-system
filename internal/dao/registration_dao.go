package dao

import (
	"context"
	"fmt"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	retryMaxAttempts = 3

	requestSectionSQL            = `SELECT turn_no, accepted, result_code, detail, enrollment_id, policy_code FROM api.request_section($1, $2, $3, $4, $5)`
	cancelEnrollmentSQL          = `SELECT accepted, result_code, detail FROM api.cancel_enrollment($1, $2, $3)`
	registrationRequestStatusSQL = `SELECT found, operation, status, http_status, result_code, detail, turn_no, enrollment_id, policy_code FROM api.registration_request_status($1, $2)`
	myEnrollmentsSQL             = `SELECT enrollment_id, offering_id, section_id, lab_id, credits, status FROM api.my_enrollments($1, $2)`
	myEnrollmentDetailsSQL       = `SELECT enrollment_id, offering_id, course_id, course_code, course_name, section_id, section_code, lab_id, lab_code, credits, status FROM api.my_enrollment_details($1, $2)`
)

// RegistrationDAO executes registration and registrar workflows against PostgreSQL api.* functions.
type RegistrationDAO struct {
	q  database.Querier
	db database.DBTX
}

// NewRegistrationDAO constructs a RegistrationDAO backed by q and db.
func NewRegistrationDAO(q database.Querier, db database.DBTX) *RegistrationDAO {
	return &RegistrationDAO{q: q, db: db}
}

// RequestSection invokes api.request_section exactly once without automatic retry so turn numbers
// and receipt writes are never duplicated on serialization conflicts.
func (d *RegistrationDAO) RequestSection(ctx context.Context, digest middleware.SessionDigest, input entity.RequestSectionInput) (entity.Receipt, error) {
	labArg := convertPtr[entity.LabID, int64](input.LabID)
	existingArg := convertPtr[entity.EnrollmentID, int64](input.ExistingID)
	requestIDArg, err := parsePGUUID(input.RequestID)
	if err != nil {
		return entity.Receipt{}, fmt.Errorf("request section: %w", err)
	}

	var (
		turnNo       *int64
		accepted     bool
		resultCode   string
		detail       string
		enrollmentID *int64
		policyCode   pgtype.Text
	)

	err = d.db.QueryRow(ctx, requestSectionSQL, digest.Bytes(), int64(input.SectionID), labArg, existingArg, requestIDArg).Scan(
		&turnNo,
		&accepted,
		&resultCode,
		&detail,
		&enrollmentID,
		&policyCode,
	)
	if err != nil {
		return entity.Receipt{}, fmt.Errorf("request section: %w", err)
	}

	if turnNo == nil {
		return entity.Receipt{}, fmt.Errorf("request section: %w", &pgconn.PgError{
			Code:    resultCode,
			Message: detail,
		})
	}

	return entity.Receipt{
		TurnNo:       *turnNo,
		Accepted:     accepted,
		ResultCode:   resultCode,
		Detail:       detail,
		EnrollmentID: convertPtr[int64, entity.EnrollmentID](enrollmentID),
		PolicyCode:   policyCode.String,
	}, nil
}

// CancelEnrollment invokes api.cancel_enrollment without automatic retry.
func (d *RegistrationDAO) CancelEnrollment(ctx context.Context, digest middleware.SessionDigest, input entity.CancelEnrollmentInput) error {
	requestIDArg, err := parsePGUUID(input.RequestID)
	if err != nil {
		return fmt.Errorf("cancel enrollment: %w", err)
	}

	var (
		accepted   bool
		resultCode string
		detail     string
	)
	err = d.db.QueryRow(ctx, cancelEnrollmentSQL, digest.Bytes(), int64(input.EnrollmentID), requestIDArg).Scan(
		&accepted,
		&resultCode,
		&detail,
	)
	if err != nil {
		return fmt.Errorf("cancel enrollment: %w", err)
	}
	if !accepted {
		return fmt.Errorf("cancel enrollment: %w", &pgconn.PgError{
			Code:    resultCode,
			Message: detail,
		})
	}
	return nil
}

// GetRegistrationRequestStatus looks up the persisted outcome of a student write request by request_id,
// retrying 40001 up to 3 attempts.
func (d *RegistrationDAO) GetRegistrationRequestStatus(ctx context.Context, digest middleware.SessionDigest, requestID string) (entity.RegistrationRequestStatus, error) {
	requestIDArg, err := parsePGUUID(&requestID)
	if err != nil {
		return entity.RegistrationRequestStatus{}, fmt.Errorf("get registration request status: %w", err)
	}

	var out entity.RegistrationRequestStatus
	err = httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		var (
			found        bool
			operation    pgtype.Text
			status       pgtype.Text
			httpStatus   pgtype.Int2
			resultCode   pgtype.Text
			detail       pgtype.Text
			turnNo       *int64
			enrollmentID *int64
			policyCode   pgtype.Text
		)
		err := d.db.QueryRow(ctx, registrationRequestStatusSQL, digest.Bytes(), requestIDArg).Scan(
			&found,
			&operation,
			&status,
			&httpStatus,
			&resultCode,
			&detail,
			&turnNo,
			&enrollmentID,
			&policyCode,
		)
		if err != nil {
			return err
		}

		res := entity.RegistrationRequestStatus{
			RequestID:  requestID,
			Found:      found,
			Operation:  operation.String,
			Status:     status.String,
			HTTPStatus: httpStatus.Int16,
		}
		if found && operation.String == "register" && turnNo != nil {
			res.Receipt = &entity.Receipt{
				TurnNo:       *turnNo,
				Accepted:     status.String == "completed",
				ResultCode:   resultCode.String,
				Detail:       detail.String,
				EnrollmentID: convertPtr[int64, entity.EnrollmentID](enrollmentID),
				PolicyCode:   policyCode.String,
			}
		} else if found && status.String == "rejected" && resultCode.Valid {
			res.ErrorCode = resultCode.String
			res.ErrorDetail = detail.String
		}
		out = res
		return nil
	})
	if err != nil {
		return entity.RegistrationRequestStatus{}, fmt.Errorf("get registration request status: %w", err)
	}
	return out, nil
}

// ListMyEnrollments queries api.my_enrollments for semesterID, retrying 40001 up to 3 attempts.
func (d *RegistrationDAO) ListMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.Enrollment, error) {
	var enrollments []entity.Enrollment
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		items, err := d.queryMyEnrollments(ctx, digest, semesterID)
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

func (d *RegistrationDAO) queryMyEnrollments(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.Enrollment, error) {
	rows, err := d.db.Query(ctx, myEnrollmentsSQL, digest.Bytes(), int64(semesterID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]entity.Enrollment, 0)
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
		items = append(items, entity.Enrollment{
			EnrollmentID: entity.EnrollmentID(enrollmentID),
			OfferingID:   entity.OfferingID(offeringID),
			SectionID:    entity.SectionID(sectionID),
			LabID:        convertPtr[int64, entity.LabID](labID),
			Credits:      credits,
			Status:       status,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// ListMyEnrollmentDetails queries api.my_enrollment_details for semesterID, retrying 40001 up to 3 attempts.
func (d *RegistrationDAO) ListMyEnrollmentDetails(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.EnrollmentDetail, error) {
	var items []entity.EnrollmentDetail
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		rows, err := d.db.Query(ctx, myEnrollmentDetailsSQL, digest.Bytes(), int64(semesterID))
		if err != nil {
			return err
		}
		defer rows.Close()

		details := make([]entity.EnrollmentDetail, 0)
		for rows.Next() {
			var (
				enrollmentID int64
				offeringID   int64
				courseID     int64
				courseCode   string
				courseName   string
				sectionID    int64
				sectionCode  string
				labID        *int64
				labCode      *string
				credits      int16
				status       string
			)
			if err := rows.Scan(
				&enrollmentID, &offeringID, &courseID, &courseCode, &courseName,
				&sectionID, &sectionCode, &labID, &labCode, &credits, &status,
			); err != nil {
				return err
			}
			details = append(details, entity.EnrollmentDetail{
				EnrollmentID: entity.EnrollmentID(enrollmentID),
				OfferingID:   entity.OfferingID(offeringID),
				CourseID:     entity.CourseID(courseID),
				CourseCode:   courseCode,
				CourseName:   courseName,
				SectionID:    entity.SectionID(sectionID),
				SectionCode:  sectionCode,
				LabID:        convertPtr[int64, entity.LabID](labID),
				LabCode:      copyPtr(labCode),
				Credits:      credits,
				Status:       status,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		items = details
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list my enrollment details: %w", err)
	}
	return items, nil
}

// ListUnderfilledSections queries api.underfilled for semesterID, retrying 40001 up to 3 attempts.
func (d *RegistrationDAO) ListUnderfilledSections(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.UnderfilledSection, error) {
	var rows []database.SchedulingUnderfilledSection
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		var err error
		rows, err = d.q.UnderfilledSections(ctx, database.UnderfilledSectionsParams{
			TokenDigest: digest.Bytes(),
			SemesterID:  int64(semesterID),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list underfilled sections: %w", err)
	}

	sections := make([]entity.UnderfilledSection, 0, len(rows))
	for _, row := range rows {
		sections = append(sections, entity.UnderfilledSection{
			SectionID:      entity.SectionID(row.SectionID),
			SectionCode:    row.SectionCode,
			OfferingID:     entity.OfferingID(row.OfferingID),
			SemesterID:     entity.SemesterID(row.SemesterID),
			CourseID:       entity.CourseID(row.CourseID),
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
func (d *RegistrationDAO) ListCorequisiteReviews(ctx context.Context, digest middleware.SessionDigest, semesterID entity.SemesterID) ([]entity.CorequisiteReview, error) {
	var rows []database.RegistrationCorequisiteReview
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		var err error
		rows, err = d.q.ReviewCorequisites(ctx, database.ReviewCorequisitesParams{
			TokenDigest: digest.Bytes(),
			SemesterID:  int64(semesterID),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list corequisite reviews: %w", err)
	}

	reviews := make([]entity.CorequisiteReview, 0, len(rows))
	for _, row := range rows {
		var lastCancellationAt time.Time
		if row.LastCancellationAt.Valid {
			lastCancellationAt = row.LastCancellationAt.Time
		}
		reviews = append(reviews, entity.CorequisiteReview{
			EnrollmentID:        entity.EnrollmentID(row.EnrollmentID),
			StudentID:           entity.StudentID(row.StudentID),
			SectionID:           entity.SectionID(row.SectionID),
			LabID:               convertPtr[int64, entity.LabID](row.LabID),
			SemesterID:          entity.SemesterID(row.SemesterID),
			CourseID:            entity.CourseID(row.CourseID),
			GroupNo:             row.GroupNo,
			CancelledSectionIDs: convertSlice[int64, entity.SectionID](row.CancelledSectionIds),
			LastCancellationAt:  lastCancellationAt,
			MissingRequirement:  row.MissingRequirement,
		})
	}
	return reviews, nil
}

// CancelUnderfilled invokes api.cancel_underfilled, retrying 40001 up to 3 attempts.
func (d *RegistrationDAO) CancelUnderfilled(ctx context.Context, digest middleware.SessionDigest, input entity.CancelUnderfilledInput) (int32, error) {
	var affected int32
	err := httpx.RetryOnSerializationConflict(ctx, retryMaxAttempts, func() error {
		var err error
		affected, err = d.q.CancelUnderfilled(ctx, database.CancelUnderfilledParams{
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

func parsePGUUID(raw *string) (pgtype.UUID, error) {
	if raw == nil {
		return pgtype.UUID{}, nil
	}
	var out pgtype.UUID
	if err := out.Scan(*raw); err != nil {
		return pgtype.UUID{}, fmt.Errorf("invalid request_id uuid: %w", httpx.ErrInvalidRequest)
	}
	return out, nil
}
