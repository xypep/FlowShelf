package auth_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/auth"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/users"
)

type fixture struct {
	conn     *sql.DB
	sessions *auth.Sessions
	users    *users.Service
	queries  *store.Queries
	clock    *time.Time
	user     users.User
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	svc := users.NewService(conn)
	user, err := svc.Create(context.Background(), users.CreateParams{
		Username: "ada", Password: "a-long-enough-password", Role: store.RoleUploader, Status: store.UserActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	sessions := auth.NewSessions(conn, 24*time.Hour)
	sessions.Now = func() time.Time { return now }
	return fixture{conn: conn, sessions: sessions, users: svc, queries: store.New(conn), clock: &now, user: user}
}

func TestSessionLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	token, err := f.sessions.Create(ctx, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) < 40 {
		t.Errorf("token too short to be unguessable: %d chars", len(token))
	}
	identity, err := f.sessions.Lookup(ctx, token)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if identity.User.ID != f.user.ID || identity.Role.Key != store.RoleUploader || identity.Role.Level != store.LevelUploader {
		t.Errorf("identity = %+v", identity)
	}

	if err := f.sessions.Destroy(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Lookup(ctx, token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("after logout: %v, want ErrNoSession", err)
	}
}

func TestSessionTokenIsStoredHashed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token, _ := f.sessions.Create(ctx, f.user.ID)

	row, err := f.queries.GetSessionIdentity(ctx, token)
	if err == nil {
		t.Fatalf("the raw token is usable as a database key: %+v", row.Session)
	}
	var stored string
	if err := f.conn.QueryRowContext(ctx, `SELECT token_hash FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token || strings.Contains(stored, token) || len(stored) != 64 {
		t.Errorf("stored value %q should be a sha256 hex digest, not the token", stored)
	}
}

func TestUnknownAndEmptyTokens(t *testing.T) {
	f := newFixture(t)
	for _, token := range []string{"", "nope", strings.Repeat("A", 43)} {
		if _, err := f.sessions.Lookup(context.Background(), token); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("Lookup(%q) = %v, want ErrNoSession", token, err)
		}
	}
}

func TestSessionExpires(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token, _ := f.sessions.Create(ctx, f.user.ID)

	*f.clock = f.clock.Add(23 * time.Hour)
	if _, err := f.sessions.Lookup(ctx, token); err != nil {
		t.Fatalf("session should still be valid after 23h: %v", err)
	}
	// The lookup above slid the expiry: another 23h later it is still valid.
	*f.clock = f.clock.Add(23 * time.Hour)
	if _, err := f.sessions.Lookup(ctx, token); err != nil {
		t.Fatalf("sliding expiry did not extend the session: %v", err)
	}
	// Without activity for longer than the TTL it is gone for good.
	*f.clock = f.clock.Add(24*time.Hour + time.Second)
	if _, err := f.sessions.Lookup(ctx, token); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("expired session: %v, want ErrNoSession", err)
	}
	if n, _ := f.queries.CountUserSessions(ctx, f.user.ID); n != 0 {
		t.Errorf("expired session row was not removed (%d left)", n)
	}
}

func TestSessionEndsWhenAccountIsDisabled(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token, _ := f.sessions.Create(ctx, f.user.ID)
	if err := f.users.SetStatus(ctx, f.user.ID, store.UserDisabled); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Lookup(ctx, token); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("disabled account kept its session: %v", err)
	}
	// Re-enabling does not resurrect the old session.
	if err := f.users.SetStatus(ctx, f.user.ID, store.UserActive); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Lookup(ctx, token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("old session works again after re-enabling: %v", err)
	}
}

func TestDestroyOthersAndAll(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	keep, _ := f.sessions.Create(ctx, f.user.ID)
	other, _ := f.sessions.Create(ctx, f.user.ID)
	if keep == other {
		t.Fatal("two logins produced the same token")
	}

	if err := f.sessions.DestroyOthers(ctx, f.user.ID, keep); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Lookup(ctx, keep); err != nil {
		t.Errorf("current session was removed: %v", err)
	}
	if _, err := f.sessions.Lookup(ctx, other); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("other session survived: %v", err)
	}
	if err := f.sessions.DestroyAllForUser(ctx, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Lookup(ctx, keep); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("session survived DestroyAllForUser: %v", err)
	}
}

func TestCleanupRemovesOnlyExpired(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	old, _ := f.sessions.Create(ctx, f.user.ID)
	*f.clock = f.clock.Add(20 * time.Hour)
	fresh, _ := f.sessions.Create(ctx, f.user.ID)
	*f.clock = f.clock.Add(5 * time.Hour) // old is 25h idle, fresh 5h

	removed, err := f.sessions.Cleanup(ctx)
	if err != nil || removed != 1 {
		t.Fatalf("Cleanup = %d, %v; want 1", removed, err)
	}
	if _, err := f.sessions.Lookup(ctx, fresh); err != nil {
		t.Errorf("fresh session was removed: %v", err)
	}
	if _, err := f.sessions.Lookup(ctx, old); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("old session still valid: %v", err)
	}
}

func TestSessionsDeletedWithUser(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token, _ := f.sessions.Create(ctx, f.user.ID)
	if err := f.users.Delete(ctx, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Lookup(ctx, token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("session of deleted user: %v", err)
	}
}

func TestCSRFTokens(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	secret, err := auth.NewCSRFSecret()
	if err != nil {
		t.Fatal(err)
	}
	if !auth.ValidCSRFSecret(secret) {
		t.Errorf("generated secret %q is not considered valid", secret)
	}
	token := auth.CSRFToken(key, secret)

	if !auth.CheckCSRFToken(key, secret, token) {
		t.Error("matching token rejected")
	}
	other, _ := auth.NewCSRFSecret()
	// One character off. The replacement must differ from what is there:
	// a token that happens to end in "0" would otherwise stay the same.
	last := "0"
	if strings.HasSuffix(token, "0") {
		last = "1"
	}
	cases := []struct{ name, key, secret, token string }{
		{"wrong token", key, secret, token[:len(token)-1] + last},
		{"token of another visitor", key, secret, auth.CSRFToken(key, other)},
		{"token signed with another server key", key, secret, auth.CSRFToken(strings.Repeat("x", 32), secret)},
		{"empty token", key, secret, ""},
		{"empty secret", key, "", auth.CSRFToken(key, "")},
		{"secret used as token", key, secret, secret},
	}
	for _, tc := range cases {
		if auth.CheckCSRFToken(tc.key, tc.secret, tc.token) {
			t.Errorf("%s: accepted", tc.name)
		}
	}
	for _, bad := range []string{"", "short", strings.Repeat("!", 43)} {
		if auth.ValidCSRFSecret(bad) {
			t.Errorf("ValidCSRFSecret(%q) = true", bad)
		}
	}
}
