package users

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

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
