package users

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
)

// Role is a role row.
type Role = store.Role

const roleNameMaxLen = 32

// ListRoles returns all roles in display order.
func (s *Service) ListRoles(ctx context.Context) ([]Role, error) {
	roles, err := s.q.ListRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	return roles, nil
}

// UpdateCustomRole renames one of the two placeholder roles and sets whether
// it grants viewer or uploader rights. Built-in roles cannot be changed, and
// a custom role can never be given moderator or admin rights.
func (s *Service) UpdateCustomRole(ctx context.Context, key, name string, level store.RoleLevel) error {
	name = strings.TrimSpace(name)
	errs := FieldErrors{}
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		errs.Add("name", "Enter a name for the role.")
	case n > roleNameMaxLen:
		errs.Add("name", "Use at most 32 characters.")
	}
	if level != store.LevelViewer && level != store.LevelUploader {
		errs.Add("level", "Custom roles can have viewer or uploader rights.")
	}
	roles, err := s.ListRoles(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, role := range roles {
		if role.Key == key {
			found = role.IsCustom
			continue
		}
		if strings.EqualFold(role.Name, name) {
			errs.Add("name", "Another role already has this name.")
		}
	}
	if !found {
		return ErrNotFound
	}
	if len(errs) > 0 {
		return errs
	}
	changed, err := s.q.UpdateCustomRole(ctx, store.UpdateCustomRoleParams{Name: name, Level: level, Key: key})
	if err != nil {
		return fmt.Errorf("update role: %w", err)
	}
	if changed == 0 {
		return ErrNotFound
	}
	return nil
}

// SetQuotas stores how much one member of each role may keep in total, as
// typed by an admin ("20 GB"); an empty value lifts the limit. inputs maps
// role keys to what was typed; roles that are not named stay as they are.
// Values that cannot be read come back as FieldErrors keyed by role key,
// and nothing is saved then.
func (s *Service) SetQuotas(ctx context.Context, inputs map[string]string) error {
	errs := FieldErrors{}
	quotas := make(map[string]*int64, len(inputs))
	for key, typed := range inputs {
		typed = strings.TrimSpace(typed)
		if typed == "" {
			quotas[key] = nil
			continue
		}
		size, err := limits.ParseBytes(typed)
		switch {
		case err != nil:
			errs.Add(key, "Enter a size with a unit, for example 20 GB, or leave the field empty.")
		case size <= 0:
			errs.Add(key, "Enter a size above zero, or leave the field empty for no limit.")
		default:
			quotas[key] = &size
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		for key, quota := range quotas {
			changed, err := q.SetRoleQuota(ctx, store.SetRoleQuotaParams{QuotaBytes: quota, Key: key})
			if err != nil {
				return fmt.Errorf("set quota of role %s: %w", key, err)
			}
			if changed == 0 {
				return ErrNotFound
			}
		}
		return nil
	})
}
