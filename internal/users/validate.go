package users

import (
	"net/mail"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Limits for account fields.
const (
	UsernameMinLen = 3
	UsernameMaxLen = 32
	PasswordMinLen = 10
	// PasswordMaxBytes caps hashing cost for absurdly long inputs.
	PasswordMaxBytes = 256
	emailMaxLen      = 254
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// FieldErrors maps a form field name to a message for the person filling in
// the form. It is returned as an error by operations that validate input.
type FieldErrors map[string]string

// Error lists the messages in a stable order.
func (e FieldErrors) Error() string {
	fields := make([]string, 0, len(e))
	for field := range e {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	parts := make([]string, 0, len(e))
	for _, field := range fields {
		parts = append(parts, field+": "+e[field])
	}
	return strings.Join(parts, "; ")
}

// Add records a message for field unless one is already present.
func (e FieldErrors) Add(field, message string) {
	if _, exists := e[field]; !exists {
		e[field] = message
	}
}

// NormalizeAndValidate trims the inputs and checks them. It returns the
// cleaned username, the e-mail (nil when empty) and any problems found.
func NormalizeAndValidate(username, email, password string) (string, *string, FieldErrors) {
	errs := FieldErrors{}
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(email)

	switch n := utf8.RuneCountInString(username); {
	case n < UsernameMinLen:
		errs.Add("username", "Use at least 3 characters.")
	case n > UsernameMaxLen:
		errs.Add("username", "Use at most 32 characters.")
	case !usernamePattern.MatchString(username):
		errs.Add("username", "Use letters, digits, dot, dash or underscore, starting with a letter or digit.")
	}

	var emailPtr *string
	if email != "" {
		if !validEmail(email) {
			errs.Add("email", "Enter a valid e-mail address or leave the field empty.")
		} else {
			emailPtr = &email
		}
	}

	validatePassword(errs, username, password)
	return username, emailPtr, errs
}

func validatePassword(errs FieldErrors, username, password string) {
	switch {
	case utf8.RuneCountInString(password) < PasswordMinLen:
		errs.Add("password", "Use at least 10 characters.")
	case len(password) > PasswordMaxBytes:
		errs.Add("password", "Use at most 256 characters.")
	case username != "" && strings.EqualFold(password, username):
		errs.Add("password", "The password must not be the same as the username.")
	}
}

func validEmail(email string) bool {
	if len(email) > emailMaxLen {
		return false
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return false // rejects "Name <a@b>" forms and comments
	}
	at := strings.LastIndex(email, "@")
	return at > 0 && strings.Contains(email[at+1:], ".")
}
