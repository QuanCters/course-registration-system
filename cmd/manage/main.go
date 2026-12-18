package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"

	"course-registration-system/internal/service"

	"github.com/jackc/pgx/v5"
)

const (
	defaultOwnerDSN        = "postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable"
	defaultDevAdminPass    = "Admin@12345"
	defaultDevStudentPass  = "Student@12345"
	minBootstrapPassLength = 8
	opTimeout              = 30 * time.Second
)

type globalOptions struct {
	DSN         string
	AllowNonDev bool
}

type bootstrapOptions struct {
	Username      string
	Password      string
	ResetPassword bool
}

type seedOptions struct {
	AdminPassword   string
	StudentPassword string
}

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		slog.Error("manage command failed", "error", err)
		os.Exit(1)
	}
}

func run(args []string, getenv func(string) string, out io.Writer) error {
	globalFS := flag.NewFlagSet("manage", flag.ContinueOnError)
	globalFS.SetOutput(io.Discard)
	dsnFlag := globalFS.String("dsn", "", "PostgreSQL owner DSN (defaults to MIGRATION_DATABASE_URL)")
	allowNonDev := globalFS.Bool("allow-non-dev", false, "allow execution against non-dev databases such as E2E/test DBs")
	if err := globalFS.Parse(args); err != nil {
		return err
	}

	rest := globalFS.Args()
	if len(rest) == 0 {
		return errors.New("usage: manage [--dsn URL] [--allow-non-dev] <bootstrap-admin|seed-dev> [flags]")
	}

	dsn := strings.TrimSpace(*dsnFlag)
	if dsn == "" {
		dsn = strings.TrimSpace(getenv("MIGRATION_DATABASE_URL"))
	}
	if dsn == "" {
		dsn = defaultOwnerDSN
	}
	if err := validateTargetDSN(dsn, *allowNonDev); err != nil {
		return err
	}

	subcmd, subArgs := rest[0], rest[1:]
	ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
	defer cancel()

	switch subcmd {
	case "bootstrap-admin":
		opts, err := parseBootstrapArgs(subArgs, getenv)
		if err != nil {
			return err
		}
		return execBootstrapAdmin(ctx, dsn, opts, out)
	case "seed-dev":
		opts, err := parseSeedArgs(subArgs, getenv)
		if err != nil {
			return err
		}
		return execSeedDev(ctx, dsn, opts, out)
	default:
		return fmt.Errorf("unknown subcommand %q (expected bootstrap-admin or seed-dev)", subcmd)
	}
}

func validateTargetDSN(dsn string, allowNonDev bool) error {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return errors.New("database DSN must not be empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return errors.New("database DSN must use postgres:// or postgresql://")
	}
	dbName := strings.TrimPrefix(parsed.Path, "/")
	if dbName == "" {
		return errors.New("database DSN must specify a database name")
	}
	if !allowNonDev && (dbName == "course_registration_test" || dbName == "course_registration_load") {
		return fmt.Errorf("refusing to run against isolated database %q without --allow-non-dev", dbName)
	}
	return nil
}

func parseBootstrapArgs(args []string, getenv func(string) string) (bootstrapOptions, error) {
	fs := flag.NewFlagSet("bootstrap-admin", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	defaultUser := strings.TrimSpace(getenv("BOOTSTRAP_ADMIN_USERNAME"))
	if defaultUser == "" {
		defaultUser = "admin"
	}
	username := fs.String("username", defaultUser, "admin username")
	password := fs.String("password", getenv("BOOTSTRAP_ADMIN_PASSWORD"), "admin password (>= 8 chars)")
	resetPassword := fs.Bool("reset-password", false, "update existing admin password hash and re-enable account")

	if err := fs.Parse(args); err != nil {
		return bootstrapOptions{}, err
	}

	trimmedUser := strings.TrimSpace(*username)
	if trimmedUser == "" {
		return bootstrapOptions{}, errors.New("bootstrap-admin: username must not be blank")
	}
	if len(*password) < minBootstrapPassLength {
		return bootstrapOptions{}, fmt.Errorf("bootstrap-admin: password must be at least %d characters (set --password or BOOTSTRAP_ADMIN_PASSWORD)", minBootstrapPassLength)
	}

	return bootstrapOptions{
		Username:      trimmedUser,
		Password:      *password,
		ResetPassword: *resetPassword,
	}, nil
}

func parseSeedArgs(args []string, getenv func(string) string) (seedOptions, error) {
	fs := flag.NewFlagSet("seed-dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	adminPass := getenv("DEV_ADMIN_PASSWORD")
	if adminPass == "" {
		adminPass = defaultDevAdminPass
	}
	studentPass := getenv("DEV_STUDENT_PASSWORD")
	if studentPass == "" {
		studentPass = defaultDevStudentPass
	}

	adminFlag := fs.String("admin-password", adminPass, "dev admin password")
	studentFlag := fs.String("student-password", studentPass, "dev student password")
	if err := fs.Parse(args); err != nil {
		return seedOptions{}, err
	}
	if len(*adminFlag) < minBootstrapPassLength || len(*studentFlag) < minBootstrapPassLength {
		return seedOptions{}, fmt.Errorf("seed-dev: passwords must be at least %d characters", minBootstrapPassLength)
	}
	return seedOptions{
		AdminPassword:   *adminFlag,
		StudentPassword: *studentFlag,
	}, nil
}

func openOwnerTx(ctx context.Context, dsn string) (*pgx.Conn, pgx.Tx, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("connect database: %w", err)
	}

	var isBenchmarkSeed bool
	if err := conn.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM iam.users
			WHERE username LIKE 'sv%' AND password_hash = '$argon2id$disabled-fixture'
		)
	`).Scan(&isBenchmarkSeed); err != nil {
		_ = conn.Close(ctx)
		return nil, nil, fmt.Errorf("check benchmark guard: %w", err)
	}
	if isBenchmarkSeed {
		_ = conn.Close(ctx)
		return nil, nil, errors.New("refusing to mutate benchmark-seeded database")
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		_ = conn.Close(ctx)
		return nil, nil, fmt.Errorf("begin tx: %w", err)
	}
	return conn, tx, nil
}

func execBootstrapAdmin(ctx context.Context, dsn string, opts bootstrapOptions, out io.Writer) error {
	hash, err := service.PasswordHash(opts.Password)
	if err != nil {
		return err
	}

	conn, tx, err := openOwnerTx(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(ctx)
		_ = conn.Close(ctx)
	}()

	var userID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO iam.users(username, password_hash, is_active)
		VALUES ($1, $2, true)
		ON CONFLICT ((lower(username))) DO UPDATE
		SET password_hash = CASE WHEN $3 THEN EXCLUDED.password_hash ELSE iam.users.password_hash END,
		    is_active     = CASE WHEN $3 THEN true ELSE iam.users.is_active END
		RETURNING id
	`, opts.Username, hash, opts.ResetPassword).Scan(&userID); err != nil {
		return fmt.Errorf("upsert admin user: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO iam.user_roles(user_id, role_code)
		VALUES ($1, 'admin')
		ON CONFLICT DO NOTHING
	`, userID); err != nil {
		return fmt.Errorf("grant admin role: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit bootstrap-admin: %w", err)
	}
	_, _ = fmt.Fprintf(out, "bootstrap-admin ready: user_id=%d username=%s\n", userID, opts.Username)
	return nil
}

func execSeedDev(ctx context.Context, dsn string, opts seedOptions, out io.Writer) error {
	adminHash, err := service.PasswordHash(opts.AdminPassword)
	if err != nil {
		return err
	}
	studentHash, err := service.PasswordHash(opts.StudentPassword)
	if err != nil {
		return err
	}

	conn, tx, err := openOwnerTx(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(ctx)
		_ = conn.Close(ctx)
	}()

	// 1. Academic baseline: faculty CNTT, major KTPM, cohort K25, 2 students.
	var facultyID, majorID, cohortID, stu1ID, stu2ID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO academic.faculties(code, name)
		VALUES ('CNTT', 'Khoa Công nghệ thông tin')
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name
		RETURNING id
	`).Scan(&facultyID); err != nil {
		return fmt.Errorf("seed faculty: %w", err)
	}

	if err := tx.QueryRow(ctx, `
		INSERT INTO academic.majors(faculty_id, code, name)
		VALUES ($1, 'KTPM', 'Kỹ thuật phần mềm')
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name
		RETURNING id
	`, facultyID).Scan(&majorID); err != nil {
		return fmt.Errorf("seed major: %w", err)
	}

	if err := tx.QueryRow(ctx, `
		INSERT INTO academic.cohorts(code, admission_year)
		VALUES ('K25', 2025)
		ON CONFLICT (code) DO UPDATE SET admission_year = EXCLUDED.admission_year
		RETURNING id
	`).Scan(&cohortID); err != nil {
		return fmt.Errorf("seed cohort: %w", err)
	}

	if err := tx.QueryRow(ctx, `
		INSERT INTO academic.students(student_code, full_name, cohort_id, major_id)
		VALUES ('SV001', 'Nguyễn Minh An', $1, $2)
		ON CONFLICT (student_code) DO UPDATE SET full_name = EXCLUDED.full_name
		RETURNING id
	`, cohortID, majorID).Scan(&stu1ID); err != nil {
		return fmt.Errorf("seed SV001: %w", err)
	}

	if err := tx.QueryRow(ctx, `
		INSERT INTO academic.students(student_code, full_name, cohort_id, major_id)
		VALUES ('SV002', 'Trần Thảo Vy', $1, $2)
		ON CONFLICT (student_code) DO UPDATE SET full_name = EXCLUDED.full_name
		RETURNING id
	`, cohortID, majorID).Scan(&stu2ID); err != nil {
		return fmt.Errorf("seed SV002: %w", err)
	}

	// 2. Users: admin + sv01 + sv02.
	if err := upsertDevUser(ctx, tx, "admin", adminHash, nil, "admin"); err != nil {
		return err
	}
	if err := upsertDevUser(ctx, tx, "sv01", studentHash, &stu1ID, "student"); err != nil {
		return err
	}
	if err := upsertDevUser(ctx, tx, "sv02", studentHash, &stu2ID, "student"); err != nil {
		return err
	}

	// 3. Open semester DEV-251 with class periods 1..10 and official window open.
	if _, err := tx.Exec(ctx, `INSERT INTO scheduling.academic_years(start_year) VALUES (2025) ON CONFLICT DO NOTHING`); err != nil {
		return fmt.Errorf("seed academic year: %w", err)
	}
	var semesterID int64
	err = tx.QueryRow(ctx, `SELECT id FROM scheduling.semesters WHERE code = 'DEV-251'`).Scan(&semesterID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			INSERT INTO scheduling.semesters(code, academic_year_start, term_no, week1_monday, teaching_weeks, default_max_credits)
			VALUES ('DEV-251', 2025, 1, '2025-09-01', 15, 21)
			RETURNING id
		`).Scan(&semesterID)
	}
	if err != nil {
		return fmt.Errorf("seed semester DEV-251: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 day',
		    closes_at = now() + interval '30 days'
		WHERE semester_id = $1 AND phase = 'official'
	`, semesterID); err != nil {
		return fmt.Errorf("open official registration period: %w", err)
	}

	for p := 1; p <= 10; p++ {
		startHour := 6 + p
		if _, err := tx.Exec(ctx, `
			INSERT INTO scheduling.class_periods(semester_id, period_no, starts_at, ends_at)
			VALUES ($1, $2, make_time($3, 0, 0), make_time($3, 50, 0))
			ON CONFLICT (semester_id, period_no) DO NOTHING
		`, semesterID, p, startHour); err != nil {
			return fmt.Errorf("seed class period %d: %w", p, err)
		}
	}

	// 4. Courses & offerings: CS101 (LT-TH) + MATH101 (LT-only).
	csCourseID, err := upsertCourse(ctx, tx, "CS101", "Cấu trúc dữ liệu và giải thuật", 4, true)
	if err != nil {
		return err
	}
	mathCourseID, err := upsertCourse(ctx, tx, "MATH101", "Đại số tuyến tính", 3, true)
	if err != nil {
		return err
	}

	csOfferingID, err := upsertOffering(ctx, tx, csCourseID, semesterID)
	if err != nil {
		return err
	}
	mathOfferingID, err := upsertOffering(ctx, tx, mathCourseID, semesterID)
	if err != nil {
		return err
	}

	csSecID, err := upsertSection(ctx, tx, csOfferingID, "L01", 2, true)
	if err != nil {
		return err
	}
	csLab1ID, err := upsertLab(ctx, tx, csSecID, "TH1", 1)
	if err != nil {
		return err
	}
	csLab2ID, err := upsertLab(ctx, tx, csSecID, "TH2", 2)
	if err != nil {
		return err
	}

	mathSec1ID, err := upsertSection(ctx, tx, mathOfferingID, "L01", 1, false)
	if err != nil {
		return err
	}
	mathSec2ID, err := upsertSection(ctx, tx, mathOfferingID, "L02", 5, false)
	if err != nil {
		return err
	}

	// 5. Weekly schedules (non-overlapping across sections/labs).
	for _, sched := range []struct {
		secID, firstP, lastP, weekday int64
		labID                         *int64
		room                          string
	}{
		{secID: csSecID, labID: nil, weekday: 1, firstP: 1, lastP: 2, room: "A101"},
		{secID: csSecID, labID: &csLab1ID, weekday: 3, firstP: 1, lastP: 2, room: "LAB1"},
		{secID: csSecID, labID: &csLab2ID, weekday: 4, firstP: 1, lastP: 2, room: "LAB2"},
		{secID: mathSec1ID, labID: nil, weekday: 2, firstP: 1, lastP: 3, room: "B201"},
		{secID: mathSec2ID, labID: nil, weekday: 5, firstP: 1, lastP: 3, room: "B202"},
	} {
		if err := ensureWeeklySchedule(ctx, tx, sched.secID, sched.labID, sched.weekday, sched.firstP, sched.lastP, sched.room); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed-dev: %w", err)
	}
	_, _ = fmt.Fprintf(out, "seed-dev ready: semester=DEV-251(id=%d) students=[sv01,sv02] offerings=[CS101(id=%d),MATH101(id=%d)]\n", semesterID, csOfferingID, mathOfferingID)
	return nil
}

func upsertDevUser(ctx context.Context, tx pgx.Tx, username, hash string, studentID *int64, role string) error {
	var userID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO iam.users(username, password_hash, student_id, is_active)
		VALUES ($1, $2, $3, true)
		ON CONFLICT ((lower(username))) DO UPDATE
		SET student_id = COALESCE(EXCLUDED.student_id, iam.users.student_id)
		RETURNING id
	`, username, hash, studentID).Scan(&userID); err != nil {
		return fmt.Errorf("upsert dev user %s: %w", username, err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO iam.user_roles(user_id, role_code) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, role); err != nil {
		return fmt.Errorf("grant role %s to %s: %w", role, username, err)
	}
	return nil
}

func upsertCourse(ctx context.Context, tx pgx.Tx, code, name string, credits int16, isCommon bool) (int64, error) {
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO catalog.courses(code, name, credits, is_common)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name
		RETURNING id
	`, code, name, credits, isCommon).Scan(&id); err != nil {
		return 0, fmt.Errorf("seed course %s: %w", code, err)
	}
	return id, nil
}

func upsertOffering(ctx context.Context, tx pgx.Tx, courseID, semesterID int64) (int64, error) {
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO scheduling.course_offerings(course_id, semester_id)
		VALUES ($1, $2)
		ON CONFLICT (semester_id, course_id) DO UPDATE SET course_id = EXCLUDED.course_id
		RETURNING id
	`, courseID, semesterID).Scan(&id); err != nil {
		return 0, fmt.Errorf("seed offering (%d,%d): %w", semesterID, courseID, err)
	}
	return id, nil
}

func upsertSection(ctx context.Context, tx pgx.Tx, offeringID int64, code string, capacity int16, hasLab bool) (int64, error) {
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (offering_id, code) DO UPDATE SET capacity = EXCLUDED.capacity
		RETURNING id
	`, offeringID, code, capacity, hasLab).Scan(&id); err != nil {
		return 0, fmt.Errorf("seed section %s: %w", code, err)
	}
	return id, nil
}

func upsertLab(ctx context.Context, tx pgx.Tx, sectionID int64, code string, capacity int16) (int64, error) {
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO scheduling.lab_sections(section_id, code, capacity)
		VALUES ($1, $2, $3)
		ON CONFLICT (section_id, code) DO UPDATE SET capacity = EXCLUDED.capacity
		RETURNING id
	`, sectionID, code, capacity).Scan(&id); err != nil {
		return 0, fmt.Errorf("seed lab %s: %w", code, err)
	}
	return id, nil
}

func ensureWeeklySchedule(ctx context.Context, tx pgx.Tx, sectionID int64, labID *int64, weekday, firstPeriod, lastPeriod int64, room string) error {
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM scheduling.section_schedules
			WHERE section_id = $1 AND lab_id IS NOT DISTINCT FROM $2
			  AND iso_weekday = $3 AND first_period = $4 AND last_period = $5
		)
	`, sectionID, labID, weekday, firstPeriod, lastPeriod).Scan(&exists); err != nil {
		return fmt.Errorf("check schedule: %w", err)
	}
	if exists {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO scheduling.section_schedules(section_id, lab_id, iso_weekday, first_period, last_period, first_week, last_week, room_code)
		VALUES ($1, $2, $3, $4, $5, 1, 15, $6)
	`, sectionID, labID, weekday, firstPeriod, lastPeriod, room); err != nil {
		return fmt.Errorf("insert schedule (%d): %w", sectionID, err)
	}
	return nil
}
