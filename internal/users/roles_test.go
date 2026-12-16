package users

import (
	"context"
	"errors"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
)

func TestSeededRoles(t *testing.T) {
	s := newService(t)
	roles, err := s.ListRoles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		key    string
		level  store.RoleLevel
		custom bool
	}{
		{store.RoleAdmin, store.LevelAdmin, false},
		{store.RoleModerator, store.LevelModerator, false},
		{store.RoleUploader, store.LevelUploader, false},
		{store.RoleViewer, store.LevelViewer, false},
		{store.RoleCustom1, store.LevelViewer, true},
		{store.RoleCustom2, store.LevelViewer, true},
	}
	if len(roles) != len(want) {
		t.Fatalf("got %d roles, want %d", len(roles), len(want))
	}
	for i, w := range want {
		if roles[i].Key != w.key || roles[i].Level != w.level || roles[i].IsCustom != w.custom {
			t.Errorf("role %d = %+v, want %+v", i, roles[i], w)
		}
	}
}

func TestUpdateCustomRole(t *testing.T) {
	s := newService(t)
	ctx := context.Background()

	if err := s.UpdateCustomRole(ctx, store.RoleCustom1, "  Family  ", store.LevelUploader); err != nil {
		t.Fatalf("rename custom role: %v", err)
	}
	roles, _ := s.ListRoles(ctx)
	if roles[4].Name != "Family" || roles[4].Level != store.LevelUploader {
		t.Errorf("custom1 = %+v", roles[4])
	}

	cases := []struct {
		name, key, newName string
		level              store.RoleLevel
		field              string // expected failing field
		notFound           bool
	}{
		{"built-in role", store.RoleViewer, "Guests", store.LevelViewer, "", true},
		{"admin role", store.RoleAdmin, "Boss", store.LevelViewer, "", true},
		{"unknown role", "custom9", "Nine", store.LevelViewer, "", true},
		{"empty name", store.RoleCustom2, "   ", store.LevelViewer, "name", false},
		{"too long", store.RoleCustom2, "abcdefghijklmnopqrstuvwxyzabcdefg", store.LevelViewer, "name", false},
		{"name of built-in role", store.RoleCustom2, "admin", store.LevelViewer, "name", false},
		{"name of other custom role", store.RoleCustom2, "FAMILY", store.LevelViewer, "name", false},
		{"moderator rights", store.RoleCustom2, "Helpers", store.LevelModerator, "level", false},
		{"admin rights", store.RoleCustom2, "Helpers", store.LevelAdmin, "level", false},
		{"made-up level", store.RoleCustom2, "Helpers", "owner", "level", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := s.UpdateCustomRole(ctx, tc.key, tc.newName, tc.level)
			if tc.notFound {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("err = %v, want ErrNotFound", err)
				}
				return
			}
			if fieldError(t, err, tc.field) == "" {
				t.Fatalf("err = %v, want error for %q", err, tc.field)
			}
		})
	}
	// Nothing above may have changed a role.
	after, _ := s.ListRoles(ctx)
	if after[0].Name != "Admin" || after[3].Name != "Viewer" || after[5].Name != "Custom role 2" || after[5].Level != store.LevelViewer {
		t.Errorf("roles changed by rejected updates: %+v", after)
	}
	// Keeping its own name while changing the level is fine.
	if err := s.UpdateCustomRole(ctx, store.RoleCustom1, "Family", store.LevelViewer); err != nil {
		t.Errorf("same name, new level: %v", err)
	}
}

func quotaOf(t *testing.T, s *Service, key string) *int64 {
	t.Helper()
	roles, err := s.ListRoles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range roles {
		if role.Key == key {
			return role.QuotaBytes
		}
	}
	t.Fatalf("no role %q", key)
	return nil
}

func TestSetQuotas(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	// Nobody is limited at first.
	for _, key := range []string{store.RoleAdmin, store.RoleModerator, store.RoleUploader, store.RoleViewer, store.RoleCustom1} {
		if q := quotaOf(t, s, key); q != nil {
			t.Errorf("role %s starts with quota %d", key, *q)
		}
	}

	err := s.SetQuotas(ctx, map[string]string{store.RoleUploader: " 20 gb ", store.RoleCustom1: "500MB"})
	if err != nil {
		t.Fatal(err)
	}
	if q := quotaOf(t, s, store.RoleUploader); q == nil || *q != 20<<30 {
		t.Errorf("uploader quota = %v", q)
	}
	if q := quotaOf(t, s, store.RoleCustom1); q == nil || *q != 500<<20 {
		t.Errorf("custom role quota = %v", q)
	}
	if q := quotaOf(t, s, store.RoleModerator); q != nil {
		t.Errorf("a role that was not named got quota %d", *q)
	}

	// An empty value lifts the limit; roles that are not named keep theirs.
	if err := s.SetQuotas(ctx, map[string]string{store.RoleUploader: "  "}); err != nil {
		t.Fatal(err)
	}
	if q := quotaOf(t, s, store.RoleUploader); q != nil {
		t.Errorf("uploader quota after clearing = %d", *q)
	}
	if q := quotaOf(t, s, store.RoleCustom1); q == nil || *q != 500<<20 {
		t.Errorf("custom role quota changed to %v", q)
	}
}

func TestSetQuotasRejectsWhatItCannotRead(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	for _, typed := range []string{"lots", "0", "0 GB", "-5 GB", "5 XB", "99999999 TB"} {
		err := s.SetQuotas(ctx, map[string]string{store.RoleUploader: typed, store.RoleModerator: "1 GB"})
		var fields FieldErrors
		if !errors.As(err, &fields) || fields[store.RoleUploader] == "" || fields[store.RoleModerator] != "" {
			t.Errorf("%q: error = %v", typed, err)
		}
		// One bad value saves nothing, also not the good one beside it.
		if q := quotaOf(t, s, store.RoleModerator); q != nil {
			t.Errorf("%q: the valid value was saved anyway", typed)
		}
	}
	if err := s.SetQuotas(ctx, map[string]string{"wizard": "1 GB"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown role: %v", err)
	}
}
