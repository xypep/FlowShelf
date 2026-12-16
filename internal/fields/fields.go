// Package fields manages the extra fields an admin defines per category
// (for example "MC version" or "Build size"), the values entries store for
// them and the filters visitors apply to those values.
//
// A field belongs to one category and applies to that category and
// everything below it.
package fields

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// Limits for field definitions and values.
const (
	LabelMaxLen       = 40
	UnitMaxLen        = 16
	OptionMaxLen      = 60
	MaxOptions        = 100
	MaxFieldsPerLevel = 50
	TextMaxLen        = 200
	// NumberLimit bounds numbers to what a float64 stores exactly enough
	// for display and comparison.
	NumberLimit = 1e12
)

// Errors returned by the service.
var ErrNotFound = errors.New("field not found")

// Option is one choice of a select or multiselect field.
type Option struct {
	ID    int64
	Label string
}

// Field is a field definition with its options.
type Field struct {
	store.CategoryField
	Options []Option
}

// HasOptions reports whether the field's values are chosen from options.
func (f Field) HasOptions() bool {
	return f.Type == store.FieldSelect || f.Type == store.FieldMultiSelect
}

// HasUnit reports whether a unit ("blocks", "cm") makes sense for the field.
func (f Field) HasUnit() bool {
	return f.Type == store.FieldNumber || f.Type == store.FieldDimensions
}

// InputName is the name of the field's form control and query parameter.
func (f Field) InputName() string { return "f" + strconv.FormatInt(f.ID, 10) }

// Option returns the option with the given ID.
func (f Field) Option(id int64) (Option, bool) {
	for _, o := range f.Options {
		if o.ID == id {
			return o, true
		}
	}
	return Option{}, false
}

// ValidType reports whether t is one of the supported field types.
func ValidType(t store.FieldType) bool {
	switch t {
	case store.FieldText, store.FieldNumber, store.FieldSelect, store.FieldMultiSelect, store.FieldBool, store.FieldDimensions:
		return true
	}
	return false
}

// Params are the editable properties of a field.
type Params struct {
	Label    string
	Type     store.FieldType // only read when defining a field
	Required bool
	Unit     string
	// Options are the labels of options to add.
	Options []string
	// Renamed changes existing options when updating: option ID → new
	// label. An empty label removes the option together with its values.
	Renamed map[int64]string
}

// Service manages field definitions.
type Service struct {
	db  *sql.DB
	q   *store.Queries
	now func() time.Time
}

// NewService creates a Service.
func NewService(conn *sql.DB) *Service {
	return &Service{db: conn, q: store.New(conn), now: time.Now}
}

// Own returns the fields defined directly on a category, in display order.
func (s *Service) Own(ctx context.Context, categoryID int64) ([]Field, error) {
	return load(ctx, s.q, []int64{categoryID})
}

// Effective returns every field that applies to the category: the fields of
// its ancestors from the top down, then its own.
func (s *Service) Effective(ctx context.Context, node *categories.Node) ([]Field, error) {
	return load(ctx, s.q, lineageIDs(node))
}

// EffectiveIn is Effective inside a running transaction.
func EffectiveIn(ctx context.Context, q *store.Queries, node *categories.Node) ([]Field, error) {
	return load(ctx, q, lineageIDs(node))
}

// Get returns one field.
func (s *Service) Get(ctx context.Context, id int64) (Field, error) {
	return get(ctx, s.q, id)
}

// Usage counts the entries that store a value for the field.
func (s *Service) Usage(ctx context.Context, id int64) (int64, error) {
	n, err := s.q.CountEntriesWithField(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("count field values: %w", err)
	}
	return n, nil
}

// Define adds a field at the end of the category's own fields.
func (s *Service) Define(ctx context.Context, categoryID int64, p Params) (Field, error) {
	var created Field
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		node := tree.ByID(categoryID)
		if node == nil {
			return categories.ErrNotFound
		}
		errs := validation.Errors{}
		p = clean(p, errs)
		if !ValidType(p.Type) {
			errs.Add("type", "Choose a field type.")
		}
		own, err := load(ctx, q, []int64{categoryID})
		if err != nil {
			return err
		}
		if len(own) >= MaxFieldsPerLevel {
			errs.Add("label", fmt.Sprintf("A category can define at most %d fields.", MaxFieldsPerLevel))
		}
		if err := checkLabelFree(ctx, q, node, 0, p.Label, errs); err != nil {
			return err
		}
		options := Field{CategoryField: store.CategoryField{Type: p.Type}}
		labels := mergeOptions(options, p, errs)
		if !options.HasUnit() {
			p.Unit = ""
		}
		if err := errs.OrNil(); err != nil {
			return err
		}
		position, err := q.MaxFieldSort(ctx, categoryID)
		if err != nil {
			return fmt.Errorf("field position: %w", err)
		}
		row, err := q.CreateField(ctx, store.CreateFieldParams{
			CategoryID: categoryID, Label: p.Label, Type: p.Type, Required: p.Required,
			Unit: p.Unit, Sort: position + 1, Now: s.now().Unix(),
		})
		if err != nil {
			return fmt.Errorf("insert field: %w", err)
		}
		created = Field{CategoryField: row}
		for i, label := range labels {
			opt, err := q.CreateFieldOption(ctx, store.CreateFieldOptionParams{FieldID: row.ID, Label: label.Label, Sort: int64(i + 1)})
			if err != nil {
				return fmt.Errorf("insert field option: %w", err)
			}
			created.Options = append(created.Options, Option{ID: opt.ID, Label: opt.Label})
		}
		return nil
	})
	return created, err
}

// Update changes a field's label, required flag, unit and options. The type
// of a field is fixed: stored values would lose their meaning.
func (s *Service) Update(ctx context.Context, id int64, p Params) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		field, err := get(ctx, q, id)
		if err != nil {
			return err
		}
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		node := tree.ByID(field.CategoryID)
		if node == nil {
			return categories.ErrNotFound
		}
		errs := validation.Errors{}
		p = clean(p, errs)
		if err := checkLabelFree(ctx, q, node, id, p.Label, errs); err != nil {
			return err
		}
		wanted := mergeOptions(field, p, errs)
		if !field.HasUnit() {
			p.Unit = ""
		}
		if err := errs.OrNil(); err != nil {
			return err
		}
		if err := q.UpdateField(ctx, store.UpdateFieldParams{
			Label: p.Label, Required: p.Required, Unit: p.Unit, UpdatedAt: s.now().Unix(), ID: id,
		}); err != nil {
			return fmt.Errorf("update field: %w", err)
		}
		return syncOptions(ctx, q, field, wanted)
	})
}

// Shift moves the field one place up (direction < 0) or down among the
// fields of its category. At the edge nothing happens.
func (s *Service) Shift(ctx context.Context, id int64, direction int) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		field, err := get(ctx, q, id)
		if err != nil {
			return err
		}
		siblings, err := load(ctx, q, []int64{field.CategoryID})
		if err != nil {
			return err
		}
		index := 0
		for i, sibling := range siblings {
			if sibling.ID == id {
				index = i
			}
		}
		target := index + 1
		if direction < 0 {
			target = index - 1
		}
		if target < 0 || target >= len(siblings) {
			return nil
		}
		siblings[index], siblings[target] = siblings[target], siblings[index]
		for i, sibling := range siblings {
			if err := q.SetFieldSort(ctx, store.SetFieldSortParams{Sort: int64(i + 1), ID: sibling.ID}); err != nil {
				return fmt.Errorf("reorder fields: %w", err)
			}
		}
		return nil
	})
}

// Delete removes a field together with every value entries stored for it.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := s.q.DeleteField(ctx, id)
	if err != nil {
		return fmt.Errorf("delete field: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CheckMove is a categories.MoveCheck: a category cannot move below a parent
// when a field name would then exist twice along one branch.
func CheckMove(ctx context.Context, q *store.Queries, node, newParent *categories.Node) error {
	if newParent == nil {
		return nil
	}
	moving, err := load(ctx, q, subtreeIDs(node))
	if err != nil {
		return err
	}
	above, err := load(ctx, q, lineageIDs(newParent))
	if err != nil {
		return err
	}
	for _, a := range above {
		for _, m := range moving {
			if strings.EqualFold(a.Label, m.Label) {
				return validation.Errors{"parent": fmt.Sprintf(
					"The field %q exists both here and under the new parent. Rename or delete one of them first.", m.Label)}
			}
		}
	}
	return nil
}

// lineageIDs lists the category and its ancestors, top level first.
func lineageIDs(node *categories.Node) []int64 {
	ids := make([]int64, 0, 8)
	for _, a := range node.Ancestors() {
		ids = append(ids, a.ID)
	}
	return append(ids, node.ID)
}

// subtreeIDs lists the category and everything below it.
func subtreeIDs(node *categories.Node) []int64 {
	ids := []int64{node.ID}
	for _, child := range node.Children {
		ids = append(ids, subtreeIDs(child)...)
	}
	return ids
}

// load returns the fields of the given categories with their options, in
// the order of categoryIDs and, within a category, in display order.
func load(ctx context.Context, q *store.Queries, categoryIDs []int64) ([]Field, error) {
	rows, err := q.ListFieldsOfCategories(ctx, categoryIDs)
	if err != nil {
		return nil, fmt.Errorf("list fields: %w", err)
	}
	byCategory := make(map[int64][]Field, len(categoryIDs))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		byCategory[row.CategoryID] = append(byCategory[row.CategoryID], Field{CategoryField: row})
		ids = append(ids, row.ID)
	}
	options, err := q.ListFieldOptions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list field options: %w", err)
	}
	optionsOf := make(map[int64][]Option, len(ids))
	for _, o := range options {
		optionsOf[o.FieldID] = append(optionsOf[o.FieldID], Option{ID: o.ID, Label: o.Label})
	}
	fields := make([]Field, 0, len(rows))
	for _, categoryID := range categoryIDs {
		for _, f := range byCategory[categoryID] {
			f.Options = optionsOf[f.ID]
			fields = append(fields, f)
		}
	}
	return fields, nil
}

func get(ctx context.Context, q *store.Queries, id int64) (Field, error) {
	row, err := q.GetField(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Field{}, ErrNotFound
	}
	if err != nil {
		return Field{}, fmt.Errorf("load field: %w", err)
	}
	options, err := q.ListFieldOptions(ctx, []int64{id})
	if err != nil {
		return Field{}, fmt.Errorf("list field options: %w", err)
	}
	field := Field{CategoryField: row}
	for _, o := range options {
		field.Options = append(field.Options, Option{ID: o.ID, Label: o.Label})
	}
	return field, nil
}

// clean normalises label and unit and records what is wrong with them.
func clean(p Params, errs validation.Errors) Params {
	p.Label = collapse(p.Label)
	p.Unit = collapse(p.Unit)
	switch {
	case p.Label == "":
		errs.Add("label", "Enter a name.")
	case utf8.RuneCountInString(p.Label) > LabelMaxLen:
		errs.Add("label", fmt.Sprintf("Use at most %d characters.", LabelMaxLen))
	}
	if utf8.RuneCountInString(p.Unit) > UnitMaxLen {
		errs.Add("unit", fmt.Sprintf("Use at most %d characters.", UnitMaxLen))
	}
	return p
}

// checkLabelFree makes sure no other field along the branch (above, on and
// below the category) carries the label: a category never shows two fields
// with the same name.
func checkLabelFree(ctx context.Context, q *store.Queries, node *categories.Node, selfID int64, label string, errs validation.Errors) error {
	if label == "" {
		return nil
	}
	ids := append(lineageIDs(node), subtreeIDs(node)[1:]...)
	others, err := load(ctx, q, ids)
	if err != nil {
		return err
	}
	for _, other := range others {
		if other.ID != selfID && strings.EqualFold(other.Label, label) {
			if other.CategoryID == node.ID {
				errs.Add("label", "This category already has a field with this name.")
			} else {
				errs.Add("label", "A category above or below this one already has a field with this name.")
			}
			break
		}
	}
	return nil
}

// mergeOptions works out the option list the field should end up with:
// existing options (renamed, or dropped when renamed to nothing) followed by
// the new ones. Options without an ID are new.
func mergeOptions(field Field, p Params, errs validation.Errors) []Option {
	if !field.HasOptions() {
		return nil
	}
	var wanted []Option
	seen := map[string]bool{}
	add := func(o Option) {
		switch {
		case utf8.RuneCountInString(o.Label) > OptionMaxLen:
			errs.Add("options", fmt.Sprintf("Use at most %d characters per option.", OptionMaxLen))
		case seen[strings.ToLower(o.Label)]:
			if o.ID != 0 {
				// Two existing options would get the same name.
				errs.Add("options", fmt.Sprintf("The option %q is listed twice.", o.Label))
			}
		default:
			seen[strings.ToLower(o.Label)] = true
			wanted = append(wanted, o)
		}
	}
	for _, existing := range field.Options {
		label := existing.Label
		if renamed, ok := p.Renamed[existing.ID]; ok {
			label = collapse(renamed)
		}
		if label != "" {
			add(Option{ID: existing.ID, Label: label})
		}
	}
	for _, label := range p.Options {
		if label = collapse(label); label != "" {
			add(Option{Label: label})
		}
	}
	switch {
	case len(wanted) == 0:
		errs.Add("options", "Enter at least one option.")
	case len(wanted) > MaxOptions:
		errs.Add("options", fmt.Sprintf("Use at most %d options.", MaxOptions))
	}
	return wanted
}

// syncOptions brings the stored options in line with wanted. Removing an
// option also removes the values that pointed at it (foreign key cascade).
func syncOptions(ctx context.Context, q *store.Queries, field Field, wanted []Option) error {
	if !field.HasOptions() {
		return nil
	}
	keep := make(map[int64]string, len(wanted))
	for _, o := range wanted {
		if o.ID != 0 {
			keep[o.ID] = o.Label
		}
	}
	// Remove first: a new or renamed option may reuse a freed name.
	for _, existing := range field.Options {
		if _, ok := keep[existing.ID]; !ok {
			if err := q.DeleteFieldOption(ctx, store.DeleteFieldOptionParams{ID: existing.ID, FieldID: field.ID}); err != nil {
				return fmt.Errorf("delete field option: %w", err)
			}
		}
	}
	// Two options may swap names; a placeholder avoids a transient clash
	// with the unique index. No real label starts with a tab: labels are
	// stored with collapsed whitespace.
	for _, existing := range field.Options {
		if label, ok := keep[existing.ID]; ok && label != existing.Label {
			placeholder := "\t" + strconv.FormatInt(existing.ID, 10)
			if err := q.RenameFieldOption(ctx, store.RenameFieldOptionParams{Label: placeholder, ID: existing.ID, FieldID: field.ID}); err != nil {
				return fmt.Errorf("rename field option: %w", err)
			}
		}
	}
	for _, existing := range field.Options {
		if label, ok := keep[existing.ID]; ok && label != existing.Label {
			if err := q.RenameFieldOption(ctx, store.RenameFieldOptionParams{Label: label, ID: existing.ID, FieldID: field.ID}); err != nil {
				return fmt.Errorf("rename field option: %w", err)
			}
		}
	}
	next, err := q.MaxFieldOptionSort(ctx, field.ID)
	if err != nil {
		return fmt.Errorf("field option position: %w", err)
	}
	for _, o := range wanted {
		if o.ID == 0 {
			next++
			if _, err := q.CreateFieldOption(ctx, store.CreateFieldOptionParams{FieldID: field.ID, Label: o.Label, Sort: next}); err != nil {
				return fmt.Errorf("insert field option: %w", err)
			}
		}
	}
	return nil
}

// collapse trims the text and turns every run of whitespace into one space.
func collapse(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
