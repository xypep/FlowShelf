package templates

import "github.com/a-h/templ"

// FieldProps describes one labelled form input.
type FieldProps struct {
	Label        string
	Name         string
	Type         string // input type, defaults to "text"
	Value        string
	Hint         string
	Error        string
	Autocomplete string
	Placeholder  string
	Required     bool
	Optional     bool // show "(optional)" next to the label
	Autofocus    bool
	MinLength    int
	MaxLength    int
	// IDPrefix replaces the default "f-" when two forms on one page have
	// an input of the same name.
	IDPrefix string
}

// ID is the element id, derived from the field name.
func (f FieldProps) ID() string {
	if f.IDPrefix != "" {
		return f.IDPrefix + f.Name
	}
	return "f-" + f.Name
}

// InputType returns the input type with its default.
func (f FieldProps) InputType() string {
	if f.Type == "" {
		return "text"
	}
	return f.Type
}

// DescribedBy links hint and error text to the input for screen readers.
func (f FieldProps) DescribedBy() string {
	ids := ""
	if f.Hint != "" {
		ids = f.ID() + "-hint"
	}
	if f.Error != "" {
		if ids != "" {
			ids += " "
		}
		ids += f.ID() + "-error"
	}
	return ids
}

// ShownValue never echoes passwords back into the page.
func (f FieldProps) ShownValue() string {
	if f.Type == "password" {
		return ""
	}
	return f.Value
}

// noticeRole makes problems interrupt screen readers and everything else polite.
func noticeRole(kind string) string {
	if kind == "danger" {
		return "alert"
	}
	return "status"
}

// invalid marks a form control whose value was refused. The attribute
// needs its value: assistive technology reads a bare aria-invalid as
// "false".
func invalid(yes bool) templ.Attributes {
	if !yes {
		return nil
	}
	return templ.Attributes{"aria-invalid": "true"}
}
