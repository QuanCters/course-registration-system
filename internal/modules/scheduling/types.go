package scheduling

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
