package dao

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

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

func convertSlice[From ~int64, To ~int64](src []From) []To {
	// Always allocate a non-nil slice so downstream JSON arrays serialize as [] rather than null.
	out := make([]To, 0, len(src))
	for _, v := range src {
		out = append(out, To(v))
	}
	return out
}

func timestamptzPtr(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	t := ts.Time
	return &t
}
