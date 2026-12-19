package users

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
)

const goodPassword = "a-long-enough-password"

func newService(t *testing.T) *Service {
	t.Helper()
	return NewService(testutil.NewDB(t))
}

func mustCreate(t *testing.T, s *Service, name, role string, status store.UserStatus) User {
	t.Helper()
	user, err := s.Create(context.Background(), CreateParams{
		Username: name, Password: goodPassword, Role: role, Status: status,
	})
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return user
}

func fieldError(t *testing.T, err error, field string) string {
	t.Helper()
	var errs FieldErrors
	if !errors.As(err, &errs) {
		t.Fatalf("err = %v, want FieldErrors", err)
	}
	return errs[field]
}

func TestValidation(t *testing.T) {
	cases := []struct {
		name, username, email, password string
		field                           string // expected failing field, "" = valid
	}{
		{"valid minimal", "abc", "", goodPassword, ""},
		{"valid with email", "Ada.Lovelace-1", "ada@example.org", goodPassword, ""},
		{"trimmed", "  ada  ", "  ada@example.org ", goodPassword, ""},
		{"username too short", "ab", "", goodPassword, "username"},
		{"username too long", strings.Repeat("a", 33), "", goodPassword, "username"},
		{"username with space", "ada lovelace", "", goodPassword, "username"},
		{"username starts with dash", "-ada", "", goodPassword, "username"},
		{"username with slash", "ada/root", "", goodPassword, "username"},
		{"username with html", "<b>ada</b>", "", goodPassword, "username"},
		{"username unicode", "ädä", "", goodPassword, "username"},
		{"email without domain dot", "abc", "ada@localhost", goodPassword, "email"},
		{"email without at", "abc", "ada.example.org", goodPassword, "email"},
		{"email with display name", "abc", "Ada <ada@example.org>", goodPassword, "email"},
		{"password too short", "abc", "", "short", "password"},
		{"password nine chars", "abc", "", "123456789", "password"},
		{"password too long", "abc", "", strings.Repeat("p", 257), "password"},
		{"password equals username", "longusername", "", "LongUserName", "password"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, errs := NormalizeAndValidate(tc.username, tc.email, tc.password)
			if tc.field == "" {
				if len(errs) != 0 {
					t.Fatalf("unexpected errors: %v", errs)
				}
				return
			}
			if errs[tc.field] == "" {
				t.Fatalf("expected an error for %q, got %v", tc.field, errs)
			}
		})
	}
}

func TestPasswordLengthCountsCharactersNotBytes(t *testing.T) {
	// Ten characters, thirty bytes: must be accepted.
	if _, _, errs := NormalizeAndValidate("abc", "", "密码密码密码密码密码"); errs["password"] != "" {
		t.Errorf("10-character unicode password rejected: %v", errs)
	}
}

func TestCreateStoresHashNotPassword(t *testing.T) {
	s := newService(t)
	user, err := s.Create(context.Background(), CreateParams{
		Username: "  ada ", Email: "ada@example.org", Password: goodPassword,
		Role: store.RoleUploader, Status: store.UserActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != "ada" || user.Email == nil || *user.Email != "ada@example.org" {
		t.Errorf("stored user = %+v", user)
	}
	if user.Status != store.UserActive || user.Role != store.RoleUploader {
		t.Errorf("status/role = %s/%s", user.Status, user.Role)
	}
	if !strings.HasPrefix(user.PasswordHash, "$argon2id$") {
		t.Errorf("password is not stored as argon2id: %q", user.PasswordHash)
	}
	if strings.Contains(user.PasswordHash, goodPassword) {
		t.Error("stored hash contains the plain password")
	}
	if user.CreatedAt == 0 || user.LastLoginAt != nil {
		t.Errorf("timestamps wrong: %+v", user)
	}
}

func TestCreateRejectsDuplicates(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, CreateParams{Username: "ada", Email: "ada@example.org", Password: goodPassword, Role: store.RoleViewer, Status: store.UserActive}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Create(ctx, CreateParams{Username: "ADA", Password: goodPassword, Role: store.RoleViewer, Status: store.UserActive})
	if msg := fieldError(t, err, "username"); !strings.Contains(msg, "already taken") {
		t.Errorf("duplicate username (different case): %v", err)
	}
	_, err = s.Create(ctx, CreateParams{Username: "grace", Email: "ADA@example.org", Password: goodPassword, Role: store.RoleViewer, Status: store.UserActive})
	if msg := fieldError(t, err, "email"); !strings.Contains(msg, "already in use") {
		t.Errorf("duplicate email (different case): %v", err)
	}
	// Two accounts without e-mail must both be possible.
	mustCreate(t, s, "noemail1", store.RoleViewer, store.UserActive)
	mustCreate(t, s, "noemail2", store.RoleViewer, store.UserActive)
}

func TestCreateRejectsUnknownRoleAndStatus(t *testing.T) {
	s := newService(t)
	_, err := s.Create(context.Background(), CreateParams{Username: "ada", Password: goodPassword, Role: "superuser", Status: "banned"})
	if fieldError(t, err, "role") == "" || fieldError(t, err, "status") == "" {
		t.Errorf("err = %v, want role and status errors", err)
	}
}

func TestAuthenticate(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "ada", store.RoleViewer, store.UserActive)
	mustCreate(t, s, "waiting", store.RoleViewer, store.UserPending)
	mustCreate(t, s, "blocked", store.RoleViewer, store.UserDisabled)

	user, err := s.Authenticate(ctx, "Ada", goodPassword)
	if err != nil {
		t.Fatalf("valid login failed: %v", err)
	}
	if user.Username != "ada" || user.LastLoginAt == nil {
		t.Errorf("returned user = %+v", user)
	}
	if stored, _ := s.Get(ctx, user.ID); stored.LastLoginAt == nil {
		t.Error("last login was not recorded")
	}

	cases := []struct {
		username, password string
		want               error
	}{
		{"ada", "wrong-password-123", ErrInvalidCredentials},
		{"nobody", goodPassword, ErrInvalidCredentials},
		{"", "", ErrInvalidCredentials},
		{"waiting", goodPassword, ErrPending},
		{"blocked", goodPassword, ErrDisabled},
		// Status must not leak without the right password.
		{"waiting", "wrong-password-123", ErrInvalidCredentials},
		{"blocked", "wrong-password-123", ErrInvalidCredentials},
	}
	for _, tc := range cases {
		if _, err := s.Authenticate(ctx, tc.username, tc.password); !errors.Is(err, tc.want) {
			t.Errorf("Authenticate(%q) = %v, want %v", tc.username, err, tc.want)
		}
	}
}

func TestStatusTransitions(t *testing.T) {
	type step struct {
		to   store.UserStatus
		want error
	}
	cases := []struct {
		name  string
		start store.UserStatus
		steps []step
	}{
		{"approve pending", store.UserPending, []step{{store.UserActive, nil}}},
		{"block pending", store.UserPending, []step{{store.UserDisabled, nil}}},
		{"disable and re-enable", store.UserActive, []step{{store.UserDisabled, nil}, {store.UserActive, nil}}},
		{"active cannot become pending", store.UserActive, []step{{store.UserPending, ErrInvalidTransition}}},
		{"disabled cannot become pending", store.UserDisabled, []step{{store.UserPending, ErrInvalidTransition}}},
		{"same status is a no-op", store.UserActive, []step{{store.UserActive, nil}}},
		{"unknown status", store.UserActive, []step{{"banned", ErrInvalidTransition}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newService(t)
			ctx := context.Background()
			user := mustCreate(t, s, "subject", store.RoleViewer, tc.start)
			current := tc.start
			for _, st := range tc.steps {
				err := s.SetStatus(ctx, user.ID, st.to)
				if !errors.Is(err, st.want) {
					t.Fatalf("SetStatus(%s → %s) = %v, want %v", current, st.to, err, st.want)
				}
				if err == nil {
					current = st.to
				}
				if got, _ := s.Get(ctx, user.ID); got.Status != current {
					t.Fatalf("stored status = %s, want %s", got.Status, current)
				}
			}
		})
	}
}

func TestSetStatusUnknownUser(t *testing.T) {
	s := newService(t)
	if err := s.SetStatus(context.Background(), 4711, store.UserActive); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestLastAdminIsProtected(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	admin := mustCreate(t, s, "root", store.RoleAdmin, store.UserActive)

	if err := s.SetStatus(ctx, admin.ID, store.UserDisabled); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("disable last admin: %v, want ErrLastAdmin", err)
	}
	if err := s.SetRole(ctx, admin.ID, store.RoleViewer); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demote last admin: %v, want ErrLastAdmin", err)
	}
	if err := s.Delete(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete last admin: %v, want ErrLastAdmin", err)
	}

	// A disabled second admin does not count as a safety net.
	second := mustCreate(t, s, "backup", store.RoleAdmin, store.UserDisabled)
	if err := s.SetStatus(ctx, admin.ID, store.UserDisabled); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("disable last *active* admin: %v, want ErrLastAdmin", err)
	}

	// With a second active admin every change is allowed.
	if err := s.SetStatus(ctx, second.ID, store.UserActive); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRole(ctx, admin.ID, store.RoleViewer); err != nil {
		t.Errorf("demote with a second admin: %v", err)
	}
}

func TestSetRole(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	user := mustCreate(t, s, "ada", store.RoleViewer, store.UserActive)

	if err := s.SetRole(ctx, user.ID, store.RoleModerator); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, user.ID); got.Role != store.RoleModerator {
		t.Errorf("role = %s", got.Role)
	}
	if err := s.SetRole(ctx, user.ID, "wizard"); fieldError(t, err, "role") == "" {
		t.Errorf("unknown role accepted: %v", err)
	}
	if err := s.SetRole(ctx, 4711, store.RoleViewer); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
}

func TestSetPassword(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	user := mustCreate(t, s, "ada", store.RoleViewer, store.UserActive)

	if err := s.SetPassword(ctx, user.ID, "short"); fieldError(t, err, "password") == "" {
		t.Errorf("short password accepted: %v", err)
	}
	if err := s.SetPassword(ctx, user.ID, "a-brand-new-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "ada", goodPassword); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("old password still works: %v", err)
	}
	if _, err := s.Authenticate(ctx, "ada", "a-brand-new-password"); err != nil {
		t.Errorf("new password rejected: %v", err)
	}
}

func TestDeleteAndListing(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "root", store.RoleAdmin, store.UserActive)
	pending := mustCreate(t, s, "newcomer", store.RoleViewer, store.UserPending)

	if exists, err := s.AdminExists(ctx); err != nil || !exists {
		t.Errorf("AdminExists = %v, %v", exists, err)
	}
	list, err := s.ListPending(ctx)
	if err != nil || len(list) != 1 || list[0].ID != pending.ID {
		t.Fatalf("ListPending = %+v, %v", list, err)
	}
	if err := s.Delete(ctx, pending.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, pending.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted user still readable: %v", err)
	}
	if all, _ := s.List(ctx); len(all) != 1 {
		t.Errorf("List = %d users, want 1", len(all))
	}
}

func TestAdminExistsOnFreshDatabase(t *testing.T) {
	s := newService(t)
	if exists, err := s.AdminExists(context.Background()); err != nil || exists {
		t.Errorf("AdminExists on empty database = %v, %v", exists, err)
	}
}
