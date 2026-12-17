package scheduling

// ClassOptionsResponse is the JSON response payload for GET /api/v1/offerings/:id/sections.
type ClassOptionsResponse struct {
	Items []ClassOptionResponse `json:"items"`
}

// ClassOptionResponse is a single section/lab registration option in ClassOptionsResponse.
type ClassOptionResponse struct {
	OfferingID        int64   `json:"offering_id"`
	SectionID         int64   `json:"section_id"`
	SectionCode       string  `json:"section_code"`
	LabID             *int64  `json:"lab_id"`
	LabCode           *string `json:"lab_code"`
	SectionCapacity   int16   `json:"section_capacity"`
	LabCapacity       *int16  `json:"lab_capacity"`
	SectionEnrollment int32   `json:"section_enrollment"`
	LabEnrollment     *int32  `json:"lab_enrollment"`
	SectionRemaining  int32   `json:"section_remaining"`
	LabRemaining      *int32  `json:"lab_remaining"`
	AvailableSeats    int32   `json:"available_seats"`
}

func toClassOptionsResponse(options []ClassOption) ClassOptionsResponse {
	// Always allocate a non-nil slice so empty responses serialize as {"items":[]} rather than null.
	items := make([]ClassOptionResponse, 0, len(options))
	for _, opt := range options {
		items = append(items, ClassOptionResponse{
			OfferingID:        int64(opt.OfferingID),
			SectionID:         int64(opt.SectionID),
			SectionCode:       opt.SectionCode,
			LabID:             convertPtr[LabID, int64](opt.LabID),
			LabCode:           copyPtr(opt.LabCode),
			SectionCapacity:   opt.SectionCapacity,
			LabCapacity:       copyPtr(opt.LabCapacity),
			SectionEnrollment: opt.SectionEnrollment,
			LabEnrollment:     copyPtr(opt.LabEnrollment),
			SectionRemaining:  opt.SectionRemaining,
			LabRemaining:      copyPtr(opt.LabRemaining),
			AvailableSeats:    opt.AvailableSeats,
		})
	}
	return ClassOptionsResponse{Items: items}
}

func copyPtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func convertPtr[From ~int64, To ~int64](src *From) *To {
	if src == nil {
		return nil
	}
	v := To(*src)
	return &v
}
