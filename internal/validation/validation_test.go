package validation

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorIsStable(t *testing.T) {
	e := Errors{"slug": "is taken", "name": "is required"}
	if got := e.Error(); got != "name: is required; slug: is taken" {
		t.Errorf("Error() = %q", got)
	}
}

func TestOrNil(t *testing.T) {
	if err := (Errors{}).OrNil(); err != nil {
		t.Errorf("empty Errors must become nil, got %v", err)
	}
	var none Errors
	if err := none.OrNil(); err != nil {
		t.Errorf("nil Errors must become nil, got %v", err)
	}
	err := Errors{"name": "is required"}.OrNil()
	var fields Errors
	if !errors.As(fmt.Errorf("create: %w", err), &fields) || fields["name"] == "" {
		t.Error("wrapped Errors must be recoverable with errors.As")
	}
}

func TestAddKeepsTheFirstMessage(t *testing.T) {
	e := Errors{}
	e.Add("name", "is required")
	e.Add("name", "is too long")
	if e["name"] != "is required" {
		t.Errorf("name = %q, want the first message", e["name"])
	}
}
