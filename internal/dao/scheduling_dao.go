package dao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	schedulingReadMaxAttempts = 3

	semestersQuery = `
SELECT
    semester_id, code, default_max_credits, min_credits, academic_year_start,
    term_no, term_type, week1_monday, teaching_weeks, effective_credit_limit,
    active_period_id, active_phase, active_opens_at, active_closes_at,
    can_register, can_switch, can_cancel, periods_json
FROM api.semesters($1::bytea)
`
	offeringsQuery = `
SELECT
    offering_id, semester_id, course_id, course_code, course_name,
    credits, is_common, section_count, available_seats, total_count
FROM api.offerings($1::bytea, $2::bigint, $3::text, $4::integer, $5::integer)
`
)

// SchedulingDAO executes scheduling queries against PostgreSQL api.* functions.
type SchedulingDAO struct {
	q  database.Querier
	db database.DBTX
}

// NewSchedulingDAO constructs a SchedulingDAO backed by q and db.
func NewSchedulingDAO(q database.Querier, db database.DBTX) *SchedulingDAO {
	return &SchedulingDAO{q: q, db: db}
}

// ListClassOptions fetches registration options for offeringID on behalf of the session
// identified by digest, retrying serialization failures up to 3 total attempts.
func (d *SchedulingDAO) ListClassOptions(ctx context.Context, digest middleware.SessionDigest, offeringID entity.OfferingID) ([]entity.ClassOption, error) {
	var rows []database.SchedulingRegistrationOption
	err := httpx.RetryOnSerializationConflict(ctx, schedulingReadMaxAttempts, func() error {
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

type periodJSONRow struct {
	PeriodID    int64      `json:"period_id"`
	Phase       string     `json:"phase"`
	OpensAt     *time.Time `json:"opens_at"`
	ClosesAt    *time.Time `json:"closes_at"`
	CanRegister bool       `json:"can_register"`
	CanSwitch   bool       `json:"can_switch"`
	CanCancel   bool       `json:"can_cancel"`
}

// ListSemesters fetches semesters, active windows, and phase action permissions via api.semesters,
// retrying 40001 up to 3 attempts.
func (d *SchedulingDAO) ListSemesters(ctx context.Context, digest middleware.SessionDigest) ([]entity.SemesterSummary, error) {
	var items []entity.SemesterSummary
	err := httpx.RetryOnSerializationConflict(ctx, schedulingReadMaxAttempts, func() error {
		rows, err := d.db.Query(ctx, semestersQuery, digest.Bytes())
		if err != nil {
			return err
		}
		defer rows.Close()

		parsed := make([]entity.SemesterSummary, 0)
		for rows.Next() {
			var (
				semesterID           int64
				code                 string
				defaultMaxCredits    int16
				minCredits           *int16
				academicYearStart    *int16
				termNo               *int16
				termType             *string
				week1Monday          pgtype.Date
				teachingWeeks        *int16
				effectiveCreditLimit *int16
				activePeriodID       *int64
				activePhase          *string
				activeOpensAt        pgtype.Timestamptz
				activeClosesAt       pgtype.Timestamptz
				canRegister          bool
				canSwitch            bool
				canCancel            bool
				periodsRaw           []byte
			)
			if err := rows.Scan(
				&semesterID, &code, &defaultMaxCredits, &minCredits, &academicYearStart,
				&termNo, &termType, &week1Monday, &teachingWeeks, &effectiveCreditLimit,
				&activePeriodID, &activePhase, &activeOpensAt, &activeClosesAt,
				&canRegister, &canSwitch, &canCancel, &periodsRaw,
			); err != nil {
				return err
			}

			var week1Str *string
			if week1Monday.Valid {
				s := week1Monday.Time.Format("2006-01-02")
				week1Str = &s
			}

			var activePeriod *entity.SemesterPeriod
			if activePeriodID != nil && activePhase != nil {
				activePeriod = &entity.SemesterPeriod{
					PeriodID:    *activePeriodID,
					Phase:       *activePhase,
					OpensAt:     timestamptzPtr(activeOpensAt),
					ClosesAt:    timestamptzPtr(activeClosesAt),
					CanRegister: canRegister,
					CanSwitch:   canSwitch,
					CanCancel:   canCancel,
				}
			}

			var rawPeriods []periodJSONRow
			if len(periodsRaw) > 0 {
				if err := json.Unmarshal(periodsRaw, &rawPeriods); err != nil {
					return fmt.Errorf("decode periods json: %w", err)
				}
			}
			periods := make([]entity.SemesterPeriod, 0, len(rawPeriods))
			for _, p := range rawPeriods {
				periods = append(periods, entity.SemesterPeriod{
					PeriodID:    p.PeriodID,
					Phase:       p.Phase,
					OpensAt:     p.OpensAt,
					ClosesAt:    p.ClosesAt,
					CanRegister: p.CanRegister,
					CanSwitch:   p.CanSwitch,
					CanCancel:   p.CanCancel,
				})
			}

			parsed = append(parsed, entity.SemesterSummary{
				SemesterID:           entity.SemesterID(semesterID),
				Code:                 code,
				DefaultMaxCredits:    defaultMaxCredits,
				MinCredits:           copyPtr(minCredits),
				AcademicYearStart:    copyPtr(academicYearStart),
				TermNo:               copyPtr(termNo),
				TermType:             copyPtr(termType),
				Week1Monday:          week1Str,
				TeachingWeeks:        copyPtr(teachingWeeks),
				EffectiveCreditLimit: copyPtr(effectiveCreditLimit),
				ActivePeriod:         activePeriod,
				Periods:              periods,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		items = parsed
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list semesters: %w", err)
	}
	return items, nil
}

// ListSemesterOfferings searches and paginates open course offerings for a semester via api.offerings,
// retrying 40001 up to 3 attempts.
func (d *SchedulingDAO) ListSemesterOfferings(ctx context.Context, digest middleware.SessionDigest, input entity.OfferingSearchInput) (entity.OfferingPage, error) {
	offset64 := int64(input.Page-1) * int64(input.PageSize)
	if offset64 < 0 || offset64 > math.MaxInt32 {
		return entity.OfferingPage{}, fmt.Errorf("list semester offerings offset overflow: %w", httpx.ErrInvalidRequest)
	}
	offset := int32(offset64)
	var page entity.OfferingPage

	err := httpx.RetryOnSerializationConflict(ctx, schedulingReadMaxAttempts, func() error {
		rows, err := d.db.Query(ctx, offeringsQuery, digest.Bytes(), int64(input.SemesterID), input.Query, input.PageSize, offset)
		if err != nil {
			return err
		}
		defer rows.Close()

		items := make([]entity.CourseOfferingSummary, 0)
		var total int64
		for rows.Next() {
			var (
				offeringID     *int64
				semesterID     *int64
				courseID       *int64
				courseCode     *string
				courseName     *string
				credits        *int16
				isCommon       *bool
				sectionCount   *int32
				availableSeats *int32
				rowTotal       int64
			)
			if err := rows.Scan(
				&offeringID, &semesterID, &courseID, &courseCode, &courseName,
				&credits, &isCommon, &sectionCount, &availableSeats, &rowTotal,
			); err != nil {
				return err
			}
			total = rowTotal
			if offeringID == nil || semesterID == nil || courseID == nil || courseCode == nil || courseName == nil || credits == nil || isCommon == nil || sectionCount == nil || availableSeats == nil {
				continue
			}
			items = append(items, entity.CourseOfferingSummary{
				OfferingID:     entity.OfferingID(*offeringID),
				SemesterID:     entity.SemesterID(*semesterID),
				CourseID:       entity.CourseID(*courseID),
				CourseCode:     *courseCode,
				CourseName:     *courseName,
				Credits:        *credits,
				IsCommon:       *isCommon,
				SectionCount:   *sectionCount,
				AvailableSeats: *availableSeats,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		page = entity.OfferingPage{
			Items:    items,
			Page:     input.Page,
			PageSize: input.PageSize,
			Total:    total,
		}
		return nil
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "P0002" {
			return entity.OfferingPage{}, fmt.Errorf("list semester offerings: %w", httpx.ErrNotFound)
		}
		return entity.OfferingPage{}, fmt.Errorf("list semester offerings: %w", err)
	}
	return page, nil
}
