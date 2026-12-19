package fields

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/xypep/flowshelf/internal/store"
)

// Range is an inclusive numeric range; a nil bound is open.
type Range struct {
	Min, Max *float64
}

func (r Range) empty() bool { return r.Min == nil && r.Max == nil }

// Condition narrows a listing by one field.
type Condition struct {
	Field Field
	// Text matches text fields that contain it (case-insensitive for ASCII).
	Text string
	// Options are option IDs. A select field matches any of them, a
	// multiselect field must have all of them.
	Options []int64
	// Bool matches yes/no fields.
	Bool *bool
	// Ranges bound a number ([0]) or the width, height and depth of a
	// dimensions field.
	Ranges [3]Range
}

// Filter is a set of conditions that must all hold.
type Filter []Condition

// Query parameter suffixes of numeric ranges.
const (
	minSuffix = "_min"
	maxSuffix = "_max"
)

// ParseFilter reads filter conditions for the given fields from a URL
// query. The parameters follow the form control names:
//
//	f<ID>=text            text contains
//	f<ID>=<option ID>     select / multiselect (repeatable)
//	f<ID>=yes|no          bool
//	f<ID>_min, f<ID>_max  number range
//	f<ID>_w_min … _d_max  dimension ranges
//
// A URL can be edited by hand, so anything unknown or malformed is ignored
// instead of reported: the listing then simply is not narrowed by it.
func ParseFilter(fields []Field, query url.Values) Filter {
	var filter Filter
	for _, f := range fields {
		name := f.InputName()
		cond := Condition{Field: f}
		active := false
		switch f.Type {
		case store.FieldText:
			cond.Text = collapse(query.Get(name))
			if len(cond.Text) > TextMaxLen {
				cond.Text = ""
			}
			active = cond.Text != ""
		case store.FieldBool:
			switch query.Get(name) {
			case "yes":
				yes := true
				cond.Bool, active = &yes, true
			case "no":
				no := false
				cond.Bool, active = &no, true
			}
		case store.FieldSelect, store.FieldMultiSelect:
			cond.Options = knownOptionIDs(f, query[name])
			active = len(cond.Options) > 0
		case store.FieldNumber:
			cond.Ranges[0] = parseRange(query, name)
			active = !cond.Ranges[0].empty()
		case store.FieldDimensions:
			for i, axis := range axes {
				cond.Ranges[i] = parseRange(query, name+axis)
				active = active || !cond.Ranges[i].empty()
			}
		}
		if active {
			filter = append(filter, cond)
		}
	}
	return filter
}

func parseRange(query url.Values, name string) Range {
	var r Range
	if n, ok := parseNumber(strings.TrimSpace(query.Get(name + minSuffix))); ok {
		r.Min = &n
	}
	if n, ok := parseNumber(strings.TrimSpace(query.Get(name + maxSuffix))); ok {
		r.Max = &n
	}
	return r
}

// knownOptionIDs keeps the IDs that belong to the field, in option order.
func knownOptionIDs(f Field, raw []string) []int64 {
	chosen := map[int64]bool{}
	for _, item := range raw {
		if id, err := strconv.ParseInt(strings.TrimSpace(item), 10, 64); err == nil {
			chosen[id] = true
		}
	}
	var ids []int64
	for _, o := range f.Options {
		if chosen[o.ID] {
			ids = append(ids, o.ID)
		}
	}
	return ids
}

// Query returns the filter as URL parameters, for links that keep it
// (paging, sorting).
func (f Filter) Query() url.Values {
	query := url.Values{}
	for _, cond := range f {
		name := cond.Field.InputName()
		switch cond.Field.Type {
		case store.FieldText:
			query.Set(name, cond.Text)
		case store.FieldBool:
			if *cond.Bool {
				query.Set(name, "yes")
			} else {
				query.Set(name, "no")
			}
		case store.FieldSelect, store.FieldMultiSelect:
			for _, id := range cond.Options {
				query.Add(name, strconv.FormatInt(id, 10))
			}
		case store.FieldNumber:
			setRange(query, name, cond.Ranges[0])
		case store.FieldDimensions:
			for i, axis := range axes {
				setRange(query, name+axis, cond.Ranges[i])
			}
		}
	}
	return query
}

func setRange(query url.Values, name string, r Range) {
	if r.Min != nil {
		query.Set(name+minSuffix, FormatNumber(*r.Min))
	}
	if r.Max != nil {
		query.Set(name+maxSuffix, FormatNumber(*r.Max))
	}
}

// Where returns SQL that narrows a query over entries to those matching the
// filter, plus its arguments. entryID is the column holding the entry's ID
// in the outer query, for example "e.id". The result starts with " AND " or
// is empty, so it can be appended to an existing WHERE clause.
//
// Only fixed SQL text and placeholders are produced; every value from the
// request travels as an argument.
func (f Filter) Where(entryID string) (string, []any) {
	var sql strings.Builder
	var args []any
	exists := func(fieldID int64, condition string, values ...any) {
		sql.WriteString(" AND EXISTS (SELECT 1 FROM entry_field_values v WHERE v.entry_id = ")
		sql.WriteString(entryID)
		sql.WriteString(" AND v.field_id = ? AND ")
		sql.WriteString(condition)
		sql.WriteString(")")
		args = append(args, fieldID)
		args = append(args, values...)
	}
	for _, cond := range f {
		id := cond.Field.ID
		switch cond.Field.Type {
		case store.FieldText:
			exists(id, `v.text_value LIKE ? ESCAPE '\'`, "%"+escapeLike(cond.Text)+"%")
		case store.FieldBool:
			flag := 0.0
			if *cond.Bool {
				flag = 1
			}
			exists(id, "v.num_value = ?", flag)
		case store.FieldSelect:
			marks := strings.TrimSuffix(strings.Repeat("?, ", len(cond.Options)), ", ")
			values := make([]any, len(cond.Options))
			for i, option := range cond.Options {
				values[i] = option
			}
			exists(id, "v.option_id IN ("+marks+")", values...)
		case store.FieldMultiSelect:
			for _, option := range cond.Options {
				exists(id, "v.option_id = ?", option)
			}
		case store.FieldNumber, store.FieldDimensions:
			var parts []string
			var values []any
			for i, column := range [3]string{"v.num_value", "v.num_value2", "v.num_value3"} {
				if r := cond.Ranges[i]; r.Min != nil {
					parts = append(parts, column+" >= ?")
					values = append(values, *r.Min)
				}
				if r := cond.Ranges[i]; r.Max != nil {
					parts = append(parts, column+" <= ?")
					values = append(values, *r.Max)
				}
			}
			exists(id, strings.Join(parts, " AND "), values...)
		}
	}
	return sql.String(), args
}

// escapeLike makes user text literal inside a LIKE pattern.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
