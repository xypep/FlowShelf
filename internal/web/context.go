package web

import (
	"context"
	"net/http"

	"github.com/xypep/flowshelf/internal/auth"
)

type contextKey int

const (
	identityKey contextKey = iota
	csrfTokenKey
)

// identity returns the signed-in account for this request, or nil for an
// anonymous visitor.
func identity(r *http.Request) *auth.Identity {
	id, _ := r.Context().Value(identityKey).(*auth.Identity)
	return id
}

func withIdentity(r *http.Request, id *auth.Identity) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), identityKey, id))
}

// csrfToken returns the token pages must embed in forms for this visitor.
func csrfToken(r *http.Request) string {
	token, _ := r.Context().Value(csrfTokenKey).(string)
	return token
}
