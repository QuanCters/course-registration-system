package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/alexedwards/argon2id"
)

type stubIAMStore struct {
	loginMaterialFn func(ctx context.Context, username string) (entity.LoginMaterial, error)
	openSessionFn   func(ctx context.Context, userID entity.UserID, authVersion entity.AuthVersion, tokenDigest []byte) (time.Time, error)
	logoutFn        func(ctx context.Context, digest middleware.SessionDigest) error
}

func (s *stubIAMStore) LoginMaterial(ctx context.Context, username string) (entity.LoginMaterial, error) {
	if s.loginMaterialFn == nil {
		return entity.LoginMaterial{}, entity.ErrInvalidCredentials
	}
	return s.loginMaterialFn(ctx, username)
}

func (s *stubIAMStore) OpenSession(ctx context.Context, userID entity.UserID, authVersion entity.AuthVersion, tokenDigest []byte) (time.Time, error) {
	if s.openSessionFn == nil {
		return time.Time{}, errors.New("unexpected OpenSession call")
	}
	return s.openSessionFn(ctx, userID, authVersion, tokenDigest)
}

func (s *stubIAMStore) Logout(ctx context.Context, digest middleware.SessionDigest) error {
	if s.logoutFn == nil {
		return nil
	}
	return s.logoutFn(ctx, digest)
}

func (s *stubIAMStore) Me(context.Context, middleware.SessionDigest) (entity.ActorProfile, error) {
	return entity.ActorProfile{}, nil
}

func TestPasswordHash(t *testing.T) {
	hash, err := PasswordHash("s3cret-pass!")
	if err != nil {
		t.Fatalf("PasswordHash() error = %v", err)
	}

	params, salt, key, err := argon2id.DecodeHash(hash)
	if err != nil {
		t.Fatalf("DecodeHash() error = %v", err)
	}
	if params.Memory != 19456 || params.Iterations != 2 || params.Parallelism != 1 || len(salt) != 16 || len(key) != 32 {
		t.Fatalf("unexpected argon2id params: %+v salt=%d key=%d", params, len(salt), len(key))
	}

	ok, err := argon2id.ComparePasswordAndHash("s3cret-pass!", hash)
	if err != nil || !ok {
		t.Fatalf("ComparePasswordAndHash(match) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = argon2id.ComparePasswordAndHash("wrong-pass", hash)
	if err != nil || ok {
		t.Fatalf("ComparePasswordAndHash(mismatch) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestLoginUnknownUserRunsDummyHashAndReturnsUnauthorized(t *testing.T) {
	openCalled := false
	svc := NewIAMService(&stubIAMStore{
		loginMaterialFn: func(context.Context, string) (entity.LoginMaterial, error) {
			return entity.LoginMaterial{}, entity.ErrInvalidCredentials
		},
		openSessionFn: func(context.Context, entity.UserID, entity.AuthVersion, []byte) (time.Time, error) {
			openCalled = true
			return time.Time{}, nil
		},
	}, 4)

	var dummyCalls int
	var gotDummyHash string
	origVerify := svc.verifyPassword
	svc.verifyPassword = func(password, hash string) (bool, error) {
		dummyCalls++
		gotDummyHash = hash
		return origVerify(password, hash)
	}

	_, err := svc.Login(context.Background(), "missing", "any-password")
	if !errors.Is(err, httpx.ErrUnauthorized) {
		t.Fatalf("err = %v, want errors.Is(httpx.ErrUnauthorized)", err)
	}
	if dummyCalls != 1 {
		t.Fatalf("dummy hash verify calls = %d, want 1", dummyCalls)
	}
	if gotDummyHash == "" {
		t.Fatal("expected non-empty dummy hash")
	}
	if openCalled {
		t.Fatal("OpenSession must not be called for unknown user")
	}
}
