package fields

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// Value is what an entry stores for one field. Which member is used depends
// on the field's type.
type Value struct {
	Text    string     // text
	Number  float64    // number
	Bool    bool       // bool
	Options []int64    // select (exactly one) and multiselect, option IDs
	Size    [3]float64 // dimensions: width, height, depth; depth 0 = not given
}

// Values maps field IDs to values. A field without a value is absent.
type Values map[int64]Value

// Suffixes of the three inputs of a dimensions field.
var axes = [3]string{"_w", "_h", "_d"}

// Parse reads the values of the given fields from a submitted form.
//
// Text, number and select fields use the control name f<ID>; a multiselect
// sends f<ID> once per chosen option; a bool sends "yes" or "no"; a
// dimensions field uses f<ID>_w, f<ID>_h and f<ID>_d.
//
// Malformed input is always an error. Required fields are only enforced
// when complete is true, so a draft can be saved half filled.
func Parse(fields []Field, form url.Values, complete bool) (Values, validation.Errors) {
	values := Values{}
	errs := validation.Errors{}
	for _, f := range fields {
		value, filled, problem := parseOne(f, form)
		switch {
		case problem != "":
			errs.Add(f.InputName(), problem)
		case filled:
			values[f.ID] = value
		case complete && f.Required:
			errs.Add(f.InputName(), requiredMessage(f))
		}
	}
	if len(errs) == 0 {
		return values, nil
	}
	return values, errs
}

func requiredMessage(f Field) string {
	if f.HasOptions() || f.Type == store.FieldBool {
		return "Choose a value."
	}
	return "Enter a value."
}

// parseOne returns the value, whether anything was entered, and a message
// when the input is not acceptable.
func parseOne(f Field, form url.Values) (Value, bool, string) {
	name := f.InputName()
	switch f.Type {
	case store.FieldText:
		text := collapse(form.Get(name))
		switch {
		case text == "":
			return Value{}, false, ""
		case utf8.RuneCountInString(text) > TextMaxLen:
			return Value{}, false, fmt.Sprintf("Use at most %d characters.", TextMaxLen)
		case strings.IndexFunc(text, unicode.IsControl) >= 0:
			return Value{}, false, "Remove the control characters."
		}
		return Value{Text: text}, true, ""

	case store.FieldNumber:
		raw := strings.TrimSpace(form.Get(name))
		if raw == "" {
			return Value{}, false, ""
		}
		n, ok := parseNumber(raw)
		if !ok {
			return Value{}, false, "Enter a number, for example 12 or 1.5."
		}
		return Value{Number: n}, true, ""

	case store.FieldBool:
		switch strings.ToLower(strings.TrimSpace(form.Get(name))) {
		case "":
			return Value{}, false, ""
		case "yes":
			return Value{Bool: true}, true, ""
		case "no":
			return Value{Bool: false}, true, ""
		}
		return Value{}, false, "Choose yes or no."

	case store.FieldSelect, store.FieldMultiSelect:
		ids, ok := optionIDs(f, form[name])
		switch {
		case !ok:
			return Value{}, false, "Choose from the list."
		case len(ids) == 0:
			return Value{}, false, ""
		case f.Type == store.FieldSelect && len(ids) > 1:
			return Value{}, false, "Choose only one."
		}
		return Value{Options: ids}, true, ""

	case store.FieldDimensions:
		var size [3]float64
		entered := 0
		for i, axis := range axes {
			raw := strings.TrimSpace(form.Get(name + axis))
			if raw == "" {
				continue
			}
			n, ok := parseNumber(raw)
			if !ok || n <= 0 {
				return Value{}, false, "Enter sizes as numbers above zero."
			}
			size[i] = n
			entered++
		}
		switch {
		case entered == 0:
			return Value{}, false, ""
		case size[0] == 0 || size[1] == 0:
			return Value{}, false, "Enter at least width and height."
		}
		return Value{Size: size}, true, ""
	}
	return Value{}, false, ""
}

// parseNumber accepts "12", "1.5" and the decimal comma "1,5". It rejects
// anything that is not a plain finite number.
func parseNumber(raw string) (float64, bool) {
	raw = strings.Replace(raw, ",", ".", 1)
	for _, r := range raw {
		// ParseFloat would also take "inf", "nan", hex floats and exponents.
		if (r < '0' || r > '9') && r != '.' && r != '-' && r != '+' {
			return 0, false
		}
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > NumberLimit {
		return 0, false
	}
	return n, true
}

// optionIDs turns submitted option IDs into a list without duplicates, in
// the field's option order. ok is false when one of them does not belong to
// the field. Empty strings (the "no choice" item of a select) are skipped.
func optionIDs(f Field, raw []string) ([]int64, bool) {
	chosen := map[int64]bool{}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		id, err := strconv.ParseInt(item, 10, 64)
		if err != nil {
			return nil, false
		}
		if _, known := f.Option(id); !known {
			return nil, false
		}
		chosen[id] = true
	}
	ids := make([]int64, 0, len(chosen))
	for _, o := range f.Options {
		if chosen[o.ID] {
			ids = append(ids, o.ID)
		}
	}
	return ids, true
}

// Save replaces the stored field values of an entry. Values of fields that
// are not in fields are dropped: they do not apply to the entry's category.
// It is meant to run inside the transaction that saves the entry.
func Save(ctx context.Context, q *store.Queries, entryID int64, fields []Field, values Values) error {
	if err := q.DeleteEntryFieldValues(ctx, entryID); err != nil {
		return fmt.Errorf("clear field values: %w", err)
	}
	for _, f := range fields {
		value, ok := values[f.ID]
		if !ok {
			continue
		}
		for position, row := range rowsFor(f, value) {
			row.EntryID, row.FieldID, row.Position = entryID, f.ID, int64(position)
			if err := q.InsertEntryFieldValue(ctx, row); err != nil {
				return fmt.Errorf("store field value: %w", err)
			}
		}
	}
	return nil
}

// rowsFor maps a value onto table rows (see the column comment in the
// migration).
func rowsFor(f Field, v Value) []store.InsertEntryFieldValueParams {
	switch f.Type {
	case store.FieldText:
		return []store.InsertEntryFieldValueParams{{TextValue: &v.Text}}
	case store.FieldNumber:
		return []store.InsertEntryFieldValueParams{{NumValue: &v.Number}}
	case store.FieldBool:
		flag := 0.0
		if v.Bool {
			flag = 1
		}
		return []store.InsertEntryFieldValueParams{{NumValue: &flag}}
	case store.FieldDimensions:
		row := store.InsertEntryFieldValueParams{NumValue: &v.Size[0], NumValue2: &v.Size[1]}
		if v.Size[2] > 0 {
			row.NumValue3 = &v.Size[2]
		}
		return []store.InsertEntryFieldValueParams{row}
	case store.FieldSelect, store.FieldMultiSelect:
		rows := make([]store.InsertEntryFieldValueParams, 0, len(v.Options))
		for _, id := range v.Options {
			rows = append(rows, store.InsertEntryFieldValueParams{OptionID: &id})
		}
		return rows
	}
	return nil
}

// Load reads the stored values of an entry for the given fields.
func Load(ctx context.Context, q *store.Queries, entryID int64, fields []Field) (Values, error) {
	rows, err := q.ListEntryFieldValues(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list field values: %w", err)
	}
	byID := make(map[int64]Field, len(fields))
	for _, f := range fields {
		byID[f.ID] = f
	}
	values := Values{}
	for _, row := range rows {
		f, ok := byID[row.FieldID]
		if !ok {
			continue
		}
		v := values[f.ID]
		switch f.Type {
		case store.FieldText:
			v.Text = deref(row.TextValue)
		case store.FieldNumber:
			v.Number = deref(row.NumValue)
		case store.FieldBool:
			v.Bool = deref(row.NumValue) != 0
		case store.FieldDimensions:
			v.Size = [3]float64{deref(row.NumValue), deref(row.NumValue2), deref(row.NumValue3)}
		case store.FieldSelect, store.FieldMultiSelect:
			if row.OptionID == nil {
				continue
			}
			v.Options = append(v.Options, *row.OptionID)
		}
		values[f.ID] = v
	}
	return values, nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// Format renders a value for display, for example "1.5 m", "Yes",
// "Redstone, Farm" or "12 × 8 × 3 blocks".
func Format(f Field, v Value) string {
	withUnit := func(s string) string {
		if f.Unit == "" {
			return s
		}
		return s + " " + f.Unit
	}
	switch f.Type {
	case store.FieldText:
		return v.Text
	case store.FieldNumber:
		return withUnit(FormatNumber(v.Number))
	case store.FieldBool:
		if v.Bool {
			return "Yes"
		}
		return "No"
	case store.FieldDimensions:
		parts := []string{FormatNumber(v.Size[0]), FormatNumber(v.Size[1])}
		if v.Size[2] > 0 {
			parts = append(parts, FormatNumber(v.Size[2]))
		}
		return withUnit(strings.Join(parts, " × "))
	case store.FieldSelect, store.FieldMultiSelect:
		labels := make([]string, 0, len(v.Options))
		for _, id := range v.Options {
			if o, ok := f.Option(id); ok {
				labels = append(labels, o.Label)
			}
		}
		return strings.Join(labels, ", ")
	}
	return ""
}

// FormatNumber writes a number without trailing zeros: 12, 1.5, 0.25.
func FormatNumber(n float64) string {
	return strconv.FormatFloat(n, 'f', -1, 64)
}

// Encode is the inverse of Parse: it turns stored values back into the form
// inputs that produce them, to pre-fill the entry form.
func Encode(fields []Field, values Values) url.Values {
	form := url.Values{}
	for _, f := range fields {
		v, ok := values[f.ID]
		if !ok {
			continue
		}
		name := f.InputName()
		switch f.Type {
		case store.FieldText:
			form.Set(name, v.Text)
		case store.FieldNumber:
			form.Set(name, FormatNumber(v.Number))
		case store.FieldBool:
			if v.Bool {
				form.Set(name, "yes")
			} else {
				form.Set(name, "no")
			}
		case store.FieldSelect, store.FieldMultiSelect:
			for _, id := range v.Options {
				form.Add(name, strconv.FormatInt(id, 10))
			}
		case store.FieldDimensions:
			for i, axis := range axes {
				if v.Size[i] > 0 {
					form.Set(name+axis, FormatNumber(v.Size[i]))
				}
			}
		}
	}
	return form
}

// AxisNames returns the three input names of a dimensions field: width,
// height and depth.
func (f Field) AxisNames() [3]string {
	name := f.InputName()
	return [3]string{name + axes[0], name + axes[1], name + axes[2]}
}
