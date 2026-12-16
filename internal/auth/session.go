package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/xypep/flowshelf/internal/store"
)

// ErrNoSession means the token does not belong to a usable session: unknown,
// expired, or its account is no longer active.
var ErrNoSession = errors.New("auth: no valid session")

// refreshAfter limits how often a session row is rewritten: activity within
// this window does not touch the database again.
const refreshAfter = 5 * time.Minute

// Identity is the signed-in account together with its role.
type Identity struct {
	User store.User
	Role store.Role
}

// Sessions creates, validates and removes login sessions.
type Sessions struct {
	q   *store.Queries
	ttl time.Duration
	// Now is the clock; tests replace it to simulate expiry.
	Now func() time.Time
}

// NewSessions returns a session manager whose sessions expire after ttl
// without activity.
func NewSessions(conn *sql.DB, ttl time.Duration) *Sessions {
	return &Sessions{q: store.New(conn), ttl: ttl, Now: time.Now}
}

// TTL is the idle lifetime of a session.
func (s *Sessions) TTL() time.Duration { return s.ttl }

// Create starts a session for the user and returns the secret token to put
// into the cookie. Every login gets a fresh token (no session fixation).
func (s *Sessions) Create(ctx context.Context, userID int64) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.Now()
	err := s.q.CreateSession(ctx, store.CreateSessionParams{
		TokenHash:  hashToken(token),
		UserID:     userID,
		CreatedAt:  now.Unix(),
		LastSeenAt: now.Unix(),
		ExpiresAt:  now.Add(s.ttl).Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("store session: %w", err)
	}
	return token, nil
}

// Lookup returns the identity behind a session token. Sessions slide: use
// extends the expiry. A session whose account is not active is removed.
func (s *Sessions) Lookup(ctx context.Context, token string) (Identity, error) {
	if token == "" {
		return Identity{}, ErrNoSession
	}
	hash := hashToken(token)
	row, err := s.q.GetSessionIdentity(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Identity{}, ErrNoSession
	}
	if err != nil {
		return Identity{}, fmt.Errorf("look up session: %w", err)
	}
	now := s.Now()
	if row.Session.ExpiresAt <= now.Unix() || row.User.Status != store.UserActive {
		if err := s.q.DeleteSession(ctx, hash); err != nil {
			return Identity{}, fmt.Errorf("remove stale session: %w", err)
		}
		return Identity{}, ErrNoSession
	}
	if now.Unix()-row.Session.LastSeenAt >= int64(refreshAfter/time.Second) {
		err := s.q.TouchSession(ctx, store.TouchSessionParams{
			LastSeenAt: now.Unix(), ExpiresAt: now.Add(s.ttl).Unix(), ID: row.Session.ID,
		})
		if err != nil {
			return Identity{}, fmt.Errorf("refresh session: %w", err)
		}
	}
	return Identity{User: row.User, Role: row.Role}, nil
}

// Destroy ends the session with the given token (logout).
func (s *Sessions) Destroy(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	if err := s.q.DeleteSession(ctx, hashToken(token)); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DestroyAllForUser signs the user out everywhere.
func (s *Sessions) DestroyAllForUser(ctx context.Context, userID int64) error {
	if err := s.q.DeleteUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}

// DestroyOthers signs the user out everywhere except the current session,
// e.g. after a password change.
func (s *Sessions) DestroyOthers(ctx context.Context, userID int64, keepToken string) error {
	err := s.q.DeleteOtherUserSessions(ctx, store.DeleteOtherUserSessionsParams{UserID: userID, TokenHash: hashToken(keepToken)})
	if err != nil {
		return fmt.Errorf("delete other sessions: %w", err)
	}
	return nil
}

// Cleanup removes expired sessions and returns how many were deleted.
func (s *Sessions) Cleanup(ctx context.Context) (int64, error) {
	n, err := s.q.DeleteExpiredSessions(ctx, s.Now().Unix())
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
