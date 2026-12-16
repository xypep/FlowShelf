// Package users manages accounts: creation, validation, status and role changes.
package users

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/xypep/flowshelf/internal/auth"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
)

// User is an account row.
type User = store.User

var (
	// ErrNotFound means no account matched.
	ErrNotFound = errors.New("user not found")
	// ErrInvalidCredentials is returned for an unknown user or a wrong
	// password alike, so the response never reveals which one it was.
	ErrInvalidCredentials = errors.New("invalid username or password")
	// ErrPending means the account still waits for admin approval.
	ErrPending = errors.New("account is waiting for approval")
	// ErrDisabled means an admin has blocked the account.
	ErrDisabled = errors.New("account is disabled")
	// ErrLastAdmin protects the instance from locking itself out.
	ErrLastAdmin = errors.New("this is the last active admin; promote another admin first")
	// ErrInvalidTransition means the requested status change is not allowed.
	ErrInvalidTransition = errors.New("status change not allowed")
)

// Service provides account operations on top of the database.
type Service struct {
	db  *sql.DB
	q   *store.Queries
	now func() time.Time
}

// NewService creates a Service.
func NewService(conn *sql.DB) *Service {
	return &Service{db: conn, q: store.New(conn), now: time.Now}
}

// CreateParams describes a new account.
type CreateParams struct {
	Username string
	Email    string // optional
	Password string
	Role     string
	Status   store.UserStatus
}

// Create validates the input and stores a new account. Validation problems
// come back as FieldErrors.
func (s *Service) Create(ctx context.Context, p CreateParams) (User, error) {
	var created User
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		created, err = s.CreateTx(ctx, tx, p)
		return err
	})
	return created, err
}

// CreateTx is Create inside a caller-owned transaction, so account creation
// can be combined atomically with other steps (first-run setup, invites).
func (s *Service) CreateTx(ctx context.Context, tx *sql.Tx, p CreateParams) (User, error) {
	q := s.q.WithTx(tx)
	username, email, errs := NormalizeAndValidate(p.Username, p.Email, p.Password)
	if _, err := q.GetRole(ctx, p.Role); errors.Is(err, sql.ErrNoRows) {
		errs.Add("role", "Choose one of the existing roles.")
	} else if err != nil {
		return User{}, fmt.Errorf("look up role: %w", err)
	}
	if !validStatus(p.Status) {
		errs.Add("status", "Unknown account status.")
	}
	if len(errs) > 0 {
		return User{}, errs
	}
	if _, err := q.GetUserByUsername(ctx, username); err == nil {
		return User{}, FieldErrors{"username": "This username is already taken."}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("check username: %w", err)
	}

	hash, err := auth.HashPassword(p.Password)
	if err != nil {
		return User{}, fmt.Errorf("hash password: %w", err)
	}
	now := s.now().Unix()
	user, err := q.CreateUser(ctx, store.CreateUserParams{
		Username: username, Email: email, PasswordHash: hash,
		Status: p.Status, Role: p.Role, CreatedAt: now, UpdatedAt: now,
	})
	if db.IsUniqueViolation(err) {
		// Username was checked above, so the remaining unique column is the e-mail.
		return User{}, FieldErrors{"email": "This e-mail address is already in use."}
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

// Get returns the account with the given id.
func (s *Service) Get(ctx context.Context, id int64) (User, error) {
	user, err := s.q.GetUser(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user: %w", err)
	}
	return user, nil
}

// GetByUsername returns the account with the given name (case-insensitive).
func (s *Service) GetByUsername(ctx context.Context, username string) (User, error) {
	user, err := s.q.GetUserByUsername(ctx, username)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user: %w", err)
	}
	return user, nil
}

// List returns all accounts ordered by name.
func (s *Service) List(ctx context.Context) ([]User, error) {
	list, err := s.q.ListUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return list, nil
}

// ListPending returns accounts waiting for approval, oldest first.
func (s *Service) ListPending(ctx context.Context) ([]User, error) {
	list, err := s.q.ListUsersByStatus(ctx, store.UserPending)
	if err != nil {
		return nil, fmt.Errorf("list pending users: %w", err)
	}
	return list, nil
}

// AdminExists reports whether at least one admin account exists (any status).
func (s *Service) AdminExists(ctx context.Context) (bool, error) {
	n, err := s.q.CountAdmins(ctx)
	if err != nil {
		return false, fmt.Errorf("count admins: %w", err)
	}
	return n > 0, nil
}

// dummyHash lets Authenticate spend the same time on unknown usernames as on
// known ones, so response timing does not reveal which accounts exist.
var dummyHash = func() string {
	h, err := auth.HashPassword("flowshelf-timing-equaliser")
	if err != nil {
		panic(err)
	}
	return h
}()

// Authenticate checks a username/password pair and returns the account when
// it may sign in. The password is verified before the status is looked at, so
// only someone who knows the password learns that an account is pending or
// disabled.
func (s *Service) Authenticate(ctx context.Context, username, password string) (User, error) {
	user, err := s.q.GetUserByUsername(ctx, username)
	if errors.Is(err, sql.ErrNoRows) {
		_, _, _ = auth.VerifyPassword(dummyHash, password)
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, fmt.Errorf("look up user: %w", err)
	}
	ok, needsRehash, err := auth.VerifyPassword(user.PasswordHash, password)
	if err != nil {
		return User{}, fmt.Errorf("verify password of user %d: %w", user.ID, err)
	}
	if !ok {
		return User{}, ErrInvalidCredentials
	}
	switch user.Status {
	case store.UserPending:
		return User{}, ErrPending
	case store.UserDisabled:
		return User{}, ErrDisabled
	}
	now := s.now().Unix()
	if needsRehash {
		if hash, err := auth.HashPassword(password); err == nil {
			_ = s.q.UpdateUserPassword(ctx, store.UpdateUserPasswordParams{PasswordHash: hash, UpdatedAt: now, ID: user.ID})
		}
	}
	if err := s.q.TouchUserLogin(ctx, store.TouchUserLoginParams{LastLoginAt: &now, ID: user.ID}); err != nil {
		return User{}, fmt.Errorf("record login: %w", err)
	}
	user.LastLoginAt = &now
	return user, nil
}

// allowedTransitions lists every permitted status change. A pending account
// is approved (active) or rejected (deleted); it can never be "re-pended".
var allowedTransitions = map[store.UserStatus][]store.UserStatus{
	store.UserPending:  {store.UserActive, store.UserDisabled},
	store.UserActive:   {store.UserDisabled},
	store.UserDisabled: {store.UserActive},
}

// SetStatus changes an account's status if the transition is allowed.
func (s *Service) SetStatus(ctx context.Context, id int64, status store.UserStatus) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		user, err := q.GetUser(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get user: %w", err)
		}
		if user.Status == status {
			return nil
		}
		if !transitionAllowed(user.Status, status) {
			return fmt.Errorf("%w: %s → %s", ErrInvalidTransition, user.Status, status)
		}
		if status == store.UserDisabled {
			if err := s.guardLastAdmin(ctx, q, user); err != nil {
				return err
			}
		}
		if err := q.UpdateUserStatus(ctx, store.UpdateUserStatusParams{Status: status, UpdatedAt: s.now().Unix(), ID: id}); err != nil {
			return fmt.Errorf("update status: %w", err)
		}
		return nil
	})
}

// Approve activates a pending account.
func (s *Service) Approve(ctx context.Context, id int64) error {
	return s.SetStatus(ctx, id, store.UserActive)
}

// SetRole assigns a different role.
func (s *Service) SetRole(ctx context.Context, id int64, role string) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		user, err := q.GetUser(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get user: %w", err)
		}
		target, err := q.GetRole(ctx, role)
		if errors.Is(err, sql.ErrNoRows) {
			return FieldErrors{"role": "Choose one of the existing roles."}
		}
		if err != nil {
			return fmt.Errorf("look up role: %w", err)
		}
		if target.Level != store.LevelAdmin {
			if err := s.guardLastAdmin(ctx, q, user); err != nil {
				return err
			}
		}
		if err := q.UpdateUserRole(ctx, store.UpdateUserRoleParams{Role: role, UpdatedAt: s.now().Unix(), ID: id}); err != nil {
			return fmt.Errorf("update role: %w", err)
		}
		return nil
	})
}

// SetPassword replaces an account's password after validating it.
func (s *Service) SetPassword(ctx context.Context, id int64, password string) error {
	user, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	errs := FieldErrors{}
	validatePassword(errs, user.Username, password)
	if len(errs) > 0 {
		return errs
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if err := s.q.UpdateUserPassword(ctx, store.UpdateUserPasswordParams{PasswordHash: hash, UpdatedAt: s.now().Unix(), ID: id}); err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	return nil
}

// Delete removes an account. It is used to reject pending registrations.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		user, err := q.GetUser(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get user: %w", err)
		}
		if err := s.guardLastAdmin(ctx, q, user); err != nil {
			return err
		}
		if err := q.DeleteUser(ctx, id); err != nil {
			return fmt.Errorf("delete user: %w", err)
		}
		return nil
	})
}

// guardLastAdmin refuses changes that would leave the instance without any
// active admin.
func (s *Service) guardLastAdmin(ctx context.Context, q *store.Queries, user User) error {
	if user.Status != store.UserActive {
		return nil
	}
	role, err := q.GetRole(ctx, user.Role)
	if err != nil {
		return fmt.Errorf("look up role: %w", err)
	}
	if role.Level != store.LevelAdmin {
		return nil
	}
	admins, err := q.CountActiveAdmins(ctx)
	if err != nil {
		return fmt.Errorf("count admins: %w", err)
	}
	if admins <= 1 {
		return ErrLastAdmin
	}
	return nil
}

func transitionAllowed(from, to store.UserStatus) bool {
	for _, allowed := range allowedTransitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

func validStatus(s store.UserStatus) bool {
	return s == store.UserPending || s == store.UserActive || s == store.UserDisabled
}
