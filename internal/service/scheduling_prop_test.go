package service

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/quick"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

type propSchedulingStore struct {
	called   bool
	lastArgs entity.OfferingSearchInput
}

func (s *propSchedulingStore) ListClassOptions(context.Context, middleware.SessionDigest, entity.OfferingID) ([]entity.ClassOption, error) {
	return nil, nil
}

func (s *propSchedulingStore) ListSemesters(context.Context, middleware.SessionDigest) ([]entity.SemesterSummary, error) {
	return nil, nil
}

func (s *propSchedulingStore) ListSemesterOfferings(_ context.Context, _ middleware.SessionDigest, input entity.OfferingSearchInput) (entity.OfferingPage, error) {
	s.called = true
	s.lastArgs = input
	return entity.OfferingPage{Page: input.Page, PageSize: input.PageSize}, nil
}

func TestPropertyListSemesterOfferingsPaginationNeverOverflowsInt32(t *testing.T) {
	prop := func(rawPage, rawPageSize int32, nearOverflow bool) bool {
		page := rawPage
		pageSize := rawPageSize
		if nearOverflow {
			pageSize = 100
			// Probe exact int32 multiplication boundary near math.MaxInt32/100 (21474836)
			page = math.MaxInt32/100 + 1 + (rawPage & 0x3f)
		}

		store := &propSchedulingStore{}
		svc := NewSchedulingService(store)
		_, err := svc.ListSemesterOfferings(context.Background(), middleware.SessionDigest{}, entity.OfferingSearchInput{
			SemesterID: 1,
			Page:       page,
			PageSize:   pageSize,
		})

		if store.called {
			in := store.lastArgs
			if in.Page < 1 || in.PageSize < 1 || in.PageSize > 100 {
				t.Logf("repo called with invalid normalized args: %+v", in)
				return false
			}
			offset64 := int64(in.Page-1) * int64(in.PageSize)
			if offset64 < 0 || offset64 > math.MaxInt32 {
				t.Logf("int32 offset overflow leaked to repo: page=%d size=%d offset=%d", in.Page, in.PageSize, offset64)
				return false
			}
			return err == nil
		}

		return errors.Is(err, httpx.ErrInvalidRequest)
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 500}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}

func TestPropertyListSemesterOfferingsQueryRuneLimit(t *testing.T) {
	prop := func(runeCount uint8, useMultibyte bool) bool {
		n := int(runeCount % 140)
		ch := "a"
		if useMultibyte {
			ch = "ệ" // 3 bytes per rune; must check runes, not byte len
		}
		q := strings.Repeat(ch, n)

		store := &propSchedulingStore{}
		svc := NewSchedulingService(store)
		_, err := svc.ListSemesterOfferings(context.Background(), middleware.SessionDigest{}, entity.OfferingSearchInput{
			SemesterID: 1,
			Query:      q,
			Page:       1,
			PageSize:   20,
		})
		if n > 100 {
			return !store.called && errors.Is(err, httpx.ErrInvalidRequest)
		}
		return store.called && err == nil
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 200}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}
