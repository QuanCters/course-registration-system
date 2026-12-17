package httpx

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	retryMinBackoff = 5 * time.Millisecond
	retryMaxBackoff = 15 * time.Millisecond
)

// RetryOnSerializationConflict retries fn up to maxAttempts total attempts only when fn returns
// a PostgreSQL serialization failure (SQLSTATE 40001), waiting a short jittered backoff between attempts
// and stopping immediately if ctx is cancelled.
func RetryOnSerializationConflict(ctx context.Context, maxAttempts int, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return fmt.Errorf("retry callback is nil: %w", ErrInvalidRequest)
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		err = fn()
		if err == nil {
			return nil
		}

		if !isSerializationConflict(err) || attempt == maxAttempts-1 {
			return err
		}

		timer := time.NewTimer(retryBackoff())
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}

	return err
}

func isSerializationConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40001"
}

func retryBackoff() time.Duration {
	spread := int(retryMaxBackoff - retryMinBackoff)
	return retryMinBackoff + time.Duration(rand.IntN(spread+1))
}
