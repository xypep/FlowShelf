package registration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/users"
)

const password = "a-long-enough-password"

type fixture struct {
	conn  *sql.DB
	svc   *Service
	users *users.Service
	admin users.User
	clock *time.Time
}

func newFixture(t *testing.T, mode config.Registration) fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	userService := users.NewService(conn)
	admin, err := userService.Create(context.Background(), users.CreateParams{
		Username: "root", Password: password, Role: store.RoleAdmin, Status: store.UserActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc := NewService(conn, userService, mode)
	svc.Now = func() time.Time { return now }
	return fixture{conn: conn, svc: svc, users: userService, admin: admin, clock: &now}
}

func (f fixture) invite(t *testing.T, role string) string {
	t.Helper()
	token, _, err := f.svc.CreateInvite(context.Background(), f.admin.ID, role, DefaultInviteTTL, "")
	if err != nil {
		t.Fatalf("create invite: %v", err)
	}
	return token
}

func (f fixture) userCount(t *testing.T) int {
	t.Helper()
	list, err := f.users.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// One test per registration mode: with and without an invite.
func TestRegisterPerMode(t *testing.T) {
	cases := []struct {
		mode           config.Registration
		withoutInvite  error            // expected error when registering without invite
		statusNoInvite store.UserStatus // resulting status when that is allowed
		withInvite     error
		statusInvite   store.UserStatus
	}{
		{config.RegistrationInvite, ErrInviteRequired, "", nil, store.UserActive},
		{config.RegistrationApproval, nil, store.UserPending, nil, store.UserPending},
		{config.RegistrationInviteApproval, ErrInviteRequired, "", nil, store.UserPending},
		{config.RegistrationClosed, ErrClosed, "", ErrClosed, ""},
	}
	for _, tc := range cases {
		t.Run(string(tc.mode), func(t *testing.T) {
			f := newFixture(t, tc.mode)
			ctx := context.Background()

			user, err := f.svc.Register(ctx, Params{Username: "walkin", Password: password})
			if !errors.Is(err, tc.withoutInvite) {
				t.Fatalf("without invite: err = %v, want %v", err, tc.withoutInvite)
			}
			if err == nil {
				if user.Status != tc.statusNoInvite || user.Role != store.RoleViewer {
					t.Errorf("without invite: %s/%s, want %s/viewer", user.Status, user.Role, tc.statusNoInvite)
				}
			} else if f.userCount(t) != 1 {
				t.Errorf("refused registration still created an account")
			}

			token := f.invite(t, store.RoleUploader)
			user, err = f.svc.Register(ctx, Params{Username: "invited", Password: password, InviteToken: token})
			if !errors.Is(err, tc.withInvite) {
				t.Fatalf("with invite: err = %v, want %v", err, tc.withInvite)
			}
			if err != nil {
				return
			}
			if user.Status != tc.statusInvite {
				t.Errorf("with invite: status = %s, want %s", user.Status, tc.statusInvite)
			}
			if user.Role != store.RoleUploader {
				t.Errorf("with invite: role = %s, want the invite's role", user.Role)
			}
			// The account can sign in exactly when it is active.
			_, loginErr := f.users.Authenticate(ctx, "invited", password)
			if tc.statusInvite == store.UserActive && loginErr != nil {
				t.Errorf("active account cannot sign in: %v", loginErr)
			}
			if tc.statusInvite == store.UserPending && !errors.Is(loginErr, users.ErrPending) {
				t.Errorf("pending account: login err = %v, want ErrPending", loginErr)
			}
		})
	}
}

func TestPendingAccountWorksAfterApproval(t *testing.T) {
	f := newFixture(t, config.RegistrationApproval)
	ctx := context.Background()
	user, err := f.svc.Register(ctx, Params{Username: "newcomer", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.users.Approve(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.users.Authenticate(ctx, "newcomer", password); err != nil {
		t.Errorf("approved account cannot sign in: %v", err)
	}
}

func TestInviteIsSingleUse(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	ctx := context.Background()
	token := f.invite(t, store.RoleViewer)

	first, err := f.svc.Register(ctx, Params{Username: "first", Password: password, InviteToken: token})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Register(ctx, Params{Username: "second", Password: password, InviteToken: token}); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("second use: err = %v, want ErrInviteUsed", err)
	}
	if _, err := f.svc.CheckInvite(ctx, token); !errors.Is(err, ErrInviteUsed) {
		t.Errorf("CheckInvite after use: %v", err)
	}
	invites, _ := f.svc.ListInvites(ctx)
	if len(invites) != 1 || invites[0].UsedBy == nil || *invites[0].UsedBy != first.ID || invites[0].UsedAt == nil {
		t.Errorf("invite does not record who used it: %+v", invites)
	}
	if f.svc.InviteStatus(invites[0]) != "used" {
		t.Errorf("status = %s", f.svc.InviteStatus(invites[0]))
	}
}

// Many people clicking the same invite at once: exactly one account.
func TestInviteRace(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	token := f.invite(t, store.RoleViewer)
	const attempts = 8
	errs := make([]error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.svc.Register(context.Background(), Params{
				Username: fmt.Sprintf("racer%d", i), Password: password, InviteToken: token,
			})
		}(i)
	}
	wg.Wait()
	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
		} else if !errors.Is(err, ErrInviteUsed) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Errorf("%d registrations succeeded with one invite, want 1", succeeded)
	}
	if got := f.userCount(t); got != 2 { // admin + one winner
		t.Errorf("accounts = %d, want 2", got)
	}
}

func TestInviteExpires(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	ctx := context.Background()
	token, invite, err := f.svc.CreateInvite(ctx, f.admin.ID, store.RoleViewer, 48*time.Hour, "for Grace")
	if err != nil {
		t.Fatal(err)
	}
	if invite.Note != "for Grace" || invite.ExpiresAt != f.clock.Add(48*time.Hour).Unix() {
		t.Errorf("invite = %+v", invite)
	}

	*f.clock = f.clock.Add(47 * time.Hour)
	if _, err := f.svc.CheckInvite(ctx, token); err != nil {
		t.Fatalf("invite should still be valid: %v", err)
	}
	*f.clock = f.clock.Add(2 * time.Hour)
	if _, err := f.svc.CheckInvite(ctx, token); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("CheckInvite: %v, want ErrInviteExpired", err)
	}
	if _, err := f.svc.Register(ctx, Params{Username: "late", Password: password, InviteToken: token}); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("Register: %v, want ErrInviteExpired", err)
	}
	if f.userCount(t) != 1 {
		t.Error("expired invite created an account")
	}
}

func TestInviteRevoke(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	ctx := context.Background()
	token, invite, _ := f.svc.CreateInvite(ctx, f.admin.ID, store.RoleViewer, DefaultInviteTTL, "")

	if err := f.svc.RevokeInvite(ctx, invite.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Register(ctx, Params{Username: "late", Password: password, InviteToken: token}); !errors.Is(err, ErrInviteRevoked) {
		t.Fatalf("Register: %v, want ErrInviteRevoked", err)
	}
	if err := f.svc.RevokeInvite(ctx, invite.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking twice: %v, want ErrNotFound", err)
	}
	if err := f.svc.RevokeInvite(ctx, 4711); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking unknown invite: %v", err)
	}
}

func TestUnknownAndForgedTokens(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	ctx := context.Background()
	real := f.invite(t, store.RoleViewer)
	for _, token := range []string{"nope", real + "x", strings.ToUpper(real)} {
		if _, err := f.svc.CheckInvite(ctx, token); !errors.Is(err, ErrInviteInvalid) {
			t.Errorf("CheckInvite(%q) = %v, want ErrInviteInvalid", token, err)
		}
		if _, err := f.svc.Register(ctx, Params{Username: "sneaky", Password: password, InviteToken: token}); !errors.Is(err, ErrInviteInvalid) {
			t.Errorf("Register(%q) = %v, want ErrInviteInvalid", token, err)
		}
	}
	if _, err := f.svc.CheckInvite(ctx, ""); !errors.Is(err, ErrInviteInvalid) {
		t.Errorf("empty token: %v", err)
	}
}

// A failed registration (invalid form) must not burn the invite.
func TestInvalidFormKeepsInviteUsable(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	ctx := context.Background()
	token := f.invite(t, store.RoleViewer)

	_, err := f.svc.Register(ctx, Params{Username: "x", Password: "short", InviteToken: token})
	var fieldErrs users.FieldErrors
	if !errors.As(err, &fieldErrs) || fieldErrs["username"] == "" || fieldErrs["password"] == "" {
		t.Fatalf("err = %v, want field errors", err)
	}
	_, err = f.svc.Register(ctx, Params{Username: "root", Password: password, InviteToken: token})
	if !errors.As(err, &fieldErrs) || fieldErrs["username"] == "" {
		t.Fatalf("duplicate username: err = %v", err)
	}
	if _, err := f.svc.Register(ctx, Params{Username: "valid", Password: password, InviteToken: token}); err != nil {
		t.Fatalf("invite was burnt by failed attempts: %v", err)
	}
}

func TestInviteTokenIsStoredHashed(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	token := f.invite(t, store.RoleViewer)
	var stored string
	if err := f.conn.QueryRow(`SELECT token_hash FROM invites`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token || len(stored) != 64 {
		t.Errorf("stored value %q should be a sha256 digest, not the token", stored)
	}
	if len(token) < 30 {
		t.Errorf("token too short: %d", len(token))
	}
}

func TestCreateInviteValidation(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	ctx := context.Background()
	cases := []struct {
		name, role, note string
		ttl              time.Duration
		field            string
	}{
		{"unknown role", "wizard", "", DefaultInviteTTL, "role"},
		{"admin role", store.RoleAdmin, "", DefaultInviteTTL, "role"},
		{"zero ttl", store.RoleViewer, "", 0, "ttl"},
		{"negative ttl", store.RoleViewer, "", -time.Hour, "ttl"},
		{"ttl too long", store.RoleViewer, "", MaxInviteTTL + time.Hour, "ttl"},
		{"note too long", store.RoleViewer, strings.Repeat("n", 101), DefaultInviteTTL, "note"},
	}
	for _, tc := range cases {
		_, _, err := f.svc.CreateInvite(ctx, f.admin.ID, tc.role, tc.ttl, tc.note)
		var fieldErrs users.FieldErrors
		if !errors.As(err, &fieldErrs) || fieldErrs[tc.field] == "" {
			t.Errorf("%s: err = %v, want error for %q", tc.name, err, tc.field)
		}
	}
	if invites, _ := f.svc.ListInvites(ctx); len(invites) != 0 {
		t.Errorf("rejected invites were stored: %d", len(invites))
	}
	// Moderators may be invited.
	if _, _, err := f.svc.CreateInvite(ctx, f.admin.ID, store.RoleModerator, time.Hour, ""); err != nil {
		t.Errorf("moderator invite: %v", err)
	}
}

func TestCleanupRemovesOldClosedInvites(t *testing.T) {
	f := newFixture(t, config.RegistrationInvite)
	ctx := context.Background()
	f.invite(t, store.RoleViewer) // will expire and age out
	*f.clock = f.clock.Add(40 * 24 * time.Hour)
	fresh := f.invite(t, store.RoleViewer)

	removed, err := f.svc.Cleanup(ctx)
	if err != nil || removed != 1 {
		t.Fatalf("Cleanup = %d, %v; want 1", removed, err)
	}
	if _, err := f.svc.CheckInvite(ctx, fresh); err != nil {
		t.Errorf("open invite was removed: %v", err)
	}
}

// Admins can always create accounts directly, whatever the mode.
func TestAdminCreatesAccountsInEveryMode(t *testing.T) {
	for _, mode := range []config.Registration{
		config.RegistrationInvite, config.RegistrationApproval, config.RegistrationInviteApproval, config.RegistrationClosed,
	} {
		f := newFixture(t, mode)
		user, err := f.users.Create(context.Background(), users.CreateParams{
			Username: "direct", Password: password, Role: store.RoleUploader, Status: store.UserActive,
		})
		if err != nil || user.Status != store.UserActive {
			t.Errorf("mode %s: direct creation failed: %v", mode, err)
		}
		if _, err := f.users.Authenticate(context.Background(), "direct", password); err != nil {
			t.Errorf("mode %s: directly created account cannot sign in: %v", mode, err)
		}
	}
}
