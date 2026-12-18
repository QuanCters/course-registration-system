package entity

import "time"

// OfferingID identifies a course offering record.
type OfferingID int64

// SectionID identifies a course section record.
type SectionID int64

// LabID identifies a section lab record.
type LabID int64

// ClassOption represents a selectable section (and optional lab) option for an offering
// with current capacity, enrollment, and remaining seat counts.
type ClassOption struct {
	OfferingID        OfferingID
	SectionID         SectionID
	SectionCode       string
	LabID             *LabID
	LabCode           *string
	SectionCapacity   int16
	LabCapacity       *int16
	SectionEnrollment int32
	LabEnrollment     *int32
	SectionRemaining  int32
	LabRemaining      *int32
	AvailableSeats    int32
}

// SemesterPeriod describes a registration phase window and allowed actions for a semester.
type SemesterPeriod struct {
	PeriodID    int64
	Phase       string
	OpensAt     *time.Time
	ClosesAt    *time.Time
	CanRegister bool
	CanSwitch   bool
	CanCancel   bool
}

// SemesterSummary describes a semester, optional active registration period, and all phase windows.
type SemesterSummary struct {
	SemesterID           SemesterID
	Code                 string
	DefaultMaxCredits    int16
	MinCredits           *int16
	AcademicYearStart    *int16
	TermNo               *int16
	TermType             *string
	Week1Monday          *string
	TeachingWeeks        *int16
	EffectiveCreditLimit *int16
	ActivePeriod         *SemesterPeriod
	Periods              []SemesterPeriod
}

// OfferingSearchInput holds validated search and pagination parameters for listing offerings in a semester.
type OfferingSearchInput struct {
	SemesterID SemesterID
	Query      string
	Page       int32
	PageSize   int32
}

// CourseOfferingSummary summarizes an open course offering and its available seats.
type CourseOfferingSummary struct {
	OfferingID     OfferingID
	SemesterID     SemesterID
	CourseID       CourseID
	CourseCode     string
	CourseName     string
	Credits        int16
	IsCommon       bool
	SectionCount   int32
	AvailableSeats int32
}

// OfferingPage represents a paginated list of course offerings for a semester.
type OfferingPage struct {
	Items    []CourseOfferingSummary
	Page     int32
	PageSize int32
	Total    int64
}
