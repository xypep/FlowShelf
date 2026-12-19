// Package registration implements how new accounts come into existence:
// invite links, self-registration with or without admin approval, depending
// on the configured registration mode.
package registration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/users"
)

// Invite is an invite row.
type Invite = store.Invite

// Limits for invite links.
const (
	DefaultInviteTTL = 7 * 24 * time.Hour
	MaxInviteTTL     = 90 * 24 * time.Hour
	noteMaxLen       = 100
)

var (
	// ErrClosed means self-registration is switched off.
	ErrClosed = errors.New("registration is closed")
	// ErrInviteRequired means the mode needs an invite link and none was given.
	ErrInviteRequired = errors.New("an invite link is required")
	// ErrInviteInvalid means the token matches no invite.
	ErrInviteInvalid = errors.New("invite link is not valid")
	// ErrInviteExpired means the invite's time is up.
	ErrInviteExpired = errors.New("invite link has expired")
	// ErrInviteUsed means someone already registered with the invite.
	ErrInviteUsed = errors.New("invite link has already been used")
	// ErrInviteRevoked means an admin withdrew the invite.
	ErrInviteRevoked = errors.New("invite link has been revoked")
	// ErrNotFound means no invite with that id exists (or it is no longer open).
	ErrNotFound = errors.New("invite not found")
)

// Service creates invites and registers accounts.
type Service struct {
	db    *sql.DB
	q     *store.Queries
	users *users.Service
	mode  config.Registration
	// Now is the clock; tests replace it to simulate expiry.
	Now func() time.Time
}

// NewService creates a Service for the given registration mode.
func NewService(conn *sql.DB, userService *users.Service, mode config.Registration) *Service {
	return &Service{db: conn, q: store.New(conn), users: userService, mode: mode, Now: time.Now}
}

// Mode returns the configured registration mode.
func (s *Service) Mode() config.Registration { return s.mode }

// CreateInvite stores a new single-use invite and returns its secret token.
// The token is shown to the admin once; only its hash is kept.
func (s *Service) CreateInvite(ctx context.Context, createdBy int64, role string, ttl time.Duration, note string) (string, Invite, error) {
	note = strings.TrimSpace(note)
	errs := users.FieldErrors{}
	if utf8.RuneCountInString(note) > noteMaxLen {
		errs.Add("note", "Use at most 100 characters.")
	}
	if ttl <= 0 || ttl > MaxInviteTTL {
		errs.Add("ttl", "Choose a validity between 1 hour and 90 days.")
	}
	target, err := s.q.GetRole(ctx, role)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		errs.Add("role", "Choose one of the existing roles.")
	case err != nil:
		return "", Invite{}, fmt.Errorf("look up role: %w", err)
	case target.Level == store.LevelAdmin:
		// Admin accounts are too powerful to hand out via a link that could leak.
		errs.Add("role", "Admins cannot be invited by link. Create the account directly instead.")
	}
	if len(errs) > 0 {
		return "", Invite{}, errs
	}

	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", Invite{}, fmt.Errorf("generate invite token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.Now()
	invite, err := s.q.CreateInvite(ctx, store.CreateInviteParams{
		TokenHash: hashToken(token),
		Role:      role,
		Note:      note,
		CreatedBy: &createdBy,
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
	})
	if err != nil {
		return "", Invite{}, fmt.Errorf("store invite: %w", err)
	}
	return token, invite, nil
}

// CheckInvite returns the invite for a token if it can still be used.
func (s *Service) CheckInvite(ctx context.Context, token string) (Invite, error) {
	if token == "" {
		return Invite{}, ErrInviteInvalid
	}
	invite, err := s.q.GetInviteByHash(ctx, hashToken(token))
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrInviteInvalid
	}
	if err != nil {
		return Invite{}, fmt.Errorf("look up invite: %w", err)
	}
	return invite, s.inviteState(invite)
}

// inviteState returns nil for an open invite or the reason it is closed.
func (s *Service) inviteState(invite Invite) error {
	switch {
	case invite.RevokedAt != nil:
		return ErrInviteRevoked
	case invite.UsedAt != nil:
		return ErrInviteUsed
	case invite.ExpiresAt <= s.Now().Unix():
		return ErrInviteExpired
	}
	return nil
}

// InviteStatus describes an invite for display: "open", "used", "revoked" or "expired".
func (s *Service) InviteStatus(invite Invite) string {
	switch s.inviteState(invite) {
	case ErrInviteRevoked:
		return "revoked"
	case ErrInviteUsed:
		return "used"
	case ErrInviteExpired:
		return "expired"
	}
	return "open"
}

// ListInvites returns all invites, newest first.
func (s *Service) ListInvites(ctx context.Context) ([]Invite, error) {
	invites, err := s.q.ListInvites(ctx)
	if err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	return invites, nil
}

// RevokeInvite withdraws an open invite.
func (s *Service) RevokeInvite(ctx context.Context, id int64) error {
	now := s.Now().Unix()
	changed, err := s.q.RevokeInvite(ctx, store.RevokeInviteParams{RevokedAt: &now, ID: id})
	if err != nil {
		return fmt.Errorf("revoke invite: %w", err)
	}
	if changed == 0 {
		return ErrNotFound
	}
	return nil
}

// Cleanup deletes invites that have been closed (used, revoked or expired)
// for more than 30 days.
func (s *Service) Cleanup(ctx context.Context) (int64, error) {
	cutoff := s.Now().Add(-30 * 24 * time.Hour).Unix()
	removed, err := s.q.DeleteStaleInvites(ctx, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete stale invites: %w", err)
	}
	return removed, nil
}

// Params is the input of a self-registration.
type Params struct {
	Username    string
	Email       string
	Password    string
	InviteToken string // empty when the visitor has no invite
}

// Register creates an account according to the registration mode:
//
//	invite           valid invite needed, account is active at once
//	approval         no invite needed, account waits for an admin
//	invite+approval  valid invite needed, account waits for an admin
//	closed           always refused
//
// A valid invite also decides the new account's role; without one the role
// is viewer. Creating the account and using up the invite happen in one
// transaction, so an invite can never yield two accounts.
func (s *Service) Register(ctx context.Context, p Params) (users.User, error) {
	if !s.mode.Open() {
		return users.User{}, ErrClosed
	}
	if s.mode.InviteRequired() && p.InviteToken == "" {
		return users.User{}, ErrInviteRequired
	}
	status := store.UserActive
	if s.mode.ApprovalRequired() {
		status = store.UserPending
	}

	var created users.User
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		role := store.RoleViewer
		var invite *Invite
		if p.InviteToken != "" {
			found, err := q.GetInviteByHash(ctx, hashToken(p.InviteToken))
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInviteInvalid
			}
			if err != nil {
				return fmt.Errorf("look up invite: %w", err)
			}
			if err := s.inviteState(found); err != nil {
				return err
			}
			invite, role = &found, found.Role
		}
		var err error
		created, err = s.users.CreateTx(ctx, tx, users.CreateParams{
			Username: p.Username, Email: p.Email, Password: p.Password, Role: role, Status: status,
		})
		if err != nil {
			return err
		}
		if invite == nil {
			return nil
		}
		now := s.Now().Unix()
		claimed, err := q.ClaimInvite(ctx, store.ClaimInviteParams{Now: &now, UserID: &created.ID, ID: invite.ID})
		if err != nil {
			return fmt.Errorf("claim invite: %w", err)
		}
		if claimed != 1 {
			return ErrInviteUsed
		}
		return nil
	})
	if err != nil {
		return users.User{}, err
	}
	return created, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
