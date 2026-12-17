package registration

import "time"

// SemesterID identifies an academic semester record.
type SemesterID int64

// OfferingID identifies a course offering record.
type OfferingID int64

// SectionID identifies a course section record.
type SectionID int64

// LabID identifies a section lab record.
type LabID int64

// EnrollmentID identifies a student enrollment record.
type EnrollmentID int64

// StudentID identifies a student profile record.
type StudentID int64

// CourseID identifies a course catalog record.
type CourseID int64

// RequestSectionInput holds validated parameters for requesting or switching a section.
type RequestSectionInput struct {
	SectionID  SectionID
	LabID      *LabID
	ExistingID *EnrollmentID
}

// Receipt represents the audit registration receipt returned by api.request_section.
type Receipt struct {
	TurnNo       int64
	Accepted     bool
	ResultCode   string
	Detail       string
	EnrollmentID *EnrollmentID
	PolicyCode   string
}

// Enrollment represents a student's enrollment row for a semester.
type Enrollment struct {
	EnrollmentID EnrollmentID
	OfferingID   OfferingID
	SectionID    SectionID
	LabID        *LabID
	Credits      int16
	Status       string
}

// UnderfilledSection represents an underfilled section candidate for registrar review.
type UnderfilledSection struct {
	SectionID      SectionID
	SectionCode    string
	OfferingID     OfferingID
	SemesterID     SemesterID
	CourseID       CourseID
	Capacity       int16
	MinEnrollment  *int16
	ActiveCount    int32
	RemainingSeats int32
	CancelledAt    *time.Time
	HasResults     bool
	Underfilled    bool
	MissingCount   int32
}

// CorequisiteReview represents an enrollment requiring registrar corequisite review after cancellations.
type CorequisiteReview struct {
	EnrollmentID        EnrollmentID
	StudentID           StudentID
	SectionID           SectionID
	LabID               *LabID
	SemesterID          SemesterID
	CourseID            CourseID
	GroupNo             int32
	CancelledSectionIDs []SectionID
	LastCancellationAt  time.Time
	MissingRequirement  string
}

// CancelUnderfilledInput holds validated parameters for cancelling an underfilled section.
type CancelUnderfilledInput struct {
	SectionID SectionID
	Reason    string
}
