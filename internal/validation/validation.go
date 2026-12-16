// Package validation holds the error type services use to report problems
// with individual form fields.
package validation

import (
	"sort"
	"strings"
)

// Errors maps a form field name to a message for the person filling in the
// form. Operations that validate input return it as an error.
type Errors map[string]string

// Error lists the messages in a stable order.
func (e Errors) Error() string {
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

// Add records a message for field unless one is already present, so the
// first problem found is the one shown.
func (e Errors) Add(field, message string) {
	if _, exists := e[field]; !exists {
		e[field] = message
	}
}

// OrNil returns e as an error, or nil when no field has a problem. It avoids
// the classic trap of a non-nil error holding an empty map.
func (e Errors) OrNil() error {
	if len(e) == 0 {
		return nil
	}
	return e
}
