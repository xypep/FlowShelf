package templates

import "strconv"

// ToastsID names the place at the bottom of every page where short
// messages appear. HTMXConfig sends failed requests there.
const ToastsID = "toasts"

// ErrorView is what an error page says: what happened, why, and the one
// thing to do next.
type ErrorView struct {
	// Status is the HTTP status code, shown small above the heading.
	Status  int
	Heading string
	Message string
	// ActionLabel and ActionURL are the single way out of the page.
	ActionLabel string
	ActionURL   string
}

// Code is the status as text.
func (v ErrorView) Code() string { return strconv.Itoa(v.Status) }

// IsToast reports whether a flash message is a short confirmation that
// may go away by itself. Warnings and errors stay on the page.
func (f Flash) IsToast() bool { return f.Kind == "success" }
