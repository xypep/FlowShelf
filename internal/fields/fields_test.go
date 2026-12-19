package fields

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/validation"
)

var ctx = context.Background()

type fixture struct {
	t     *testing.T
	db    *sql.DB
	q     *store.Queries
	cats  *categories.Service
	svc   *Service
	owner int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, q: store.New(conn), cats: categories.NewService(conn), svc: NewService(conn)}
	f.cats.OnMove(CheckMove)
	res, err := conn.Exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at)
		VALUES ('owner', 'x', 'active', 'uploader', 1, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	f.owner, _ = res.LastInsertId()
	return f
}

// category creates a category below parent (0 = top level).
func (f *fixture) category(parent int64, name string) int64 {
	f.t.Helper()
	p := categories.Params{Name: name, Visibility: store.CategoryInherit}
	if parent != 0 {
		p.ParentID = &parent
	}
	c, err := f.cats.Create(ctx, p)
	if err != nil {
		f.t.Fatalf("create category %q: %v", name, err)
	}
	return c.ID
}

func (f *fixture) node(id int64) *categories.Node {
	f.t.Helper()
	tree, err := f.cats.Tree(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return tree.ByID(id)
}

// define creates a field and fails the test on any error.
func (f *fixture) define(category int64, label string, typ store.FieldType, options ...string) Field {
	f.t.Helper()
	field, err := f.svc.Define(ctx, category, Params{Label: label, Type: typ, Options: options})
	if err != nil {
		f.t.Fatalf("define %q: %v", label, err)
	}
	return field
}

func (f *fixture) effective(category int64) []Field {
	f.t.Helper()
	fields, err := f.svc.Effective(ctx, f.node(category))
	if err != nil {
		f.t.Fatal(err)
	}
	return fields
}

func labels(fields []Field) string {
	names := make([]string, len(fields))
	for i, field := range fields {
		names[i] = field.Label
	}
	return strings.Join(names, ", ")
}

func optionLabels(field Field) string {
	names := make([]string, len(field.Options))
	for i, o := range field.Options {
		names[i] = o.Label
	}
	return strings.Join(names, ", ")
}

// entry files an entry in a category and stores the given field values.
func (f *fixture) entry(category int64, title string, values Values) int64 {
	f.t.Helper()
	e, err := f.q.CreateEntry(ctx, store.CreateEntryParams{
		CategoryID: category, OwnerID: f.owner, Title: title,
		Visibility: store.EntryPrivate, Status: store.EntryDraft, Now: 1,
	})
	if err != nil {
		f.t.Fatalf("create entry %q: %v", title, err)
	}
	if err := Save(ctx, f.q, e.ID, f.effective(category), values); err != nil {
		f.t.Fatalf("save values of %q: %v", title, err)
	}
	return e.ID
}

// matching runs the filter the way a listing does and returns the titles.
func (f *fixture) matching(category int64, query string) string {
	f.t.Helper()
	params, err := url.ParseQuery(query)
	if err != nil {
		f.t.Fatal(err)
	}
	where, args := ParseFilter(f.effective(category), params).Where("e.id")
	rows, err := f.db.QueryContext(ctx, "SELECT e.title FROM entries e WHERE 1 = 1"+where+" ORDER BY e.title", args...)
	if err != nil {
		f.t.Fatalf("filter %q: %v (sql: %s)", query, err, where)
	}
	defer rows.Close()
	var titles []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			f.t.Fatal(err)
		}
		titles = append(titles, title)
	}
	return strings.Join(titles, " ")
}

func fieldError(t *testing.T, err error, field string) string {
	t.Helper()
	var errs validation.Errors
	if !errors.As(err, &errs) {
		t.Fatalf("error = %v, want a validation error for %q", err, field)
	}
	if errs[field] == "" {
		t.Fatalf("no message for %q in %v", field, errs)
	}
	return errs[field]
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

// ---------- Definition ----------

func TestDefineFieldsOfEveryType(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")

	version := f.define(games, "  MC   version ", store.FieldSelect, "1.21", " 1.20 ", "", "1.21")
	if version.Label != "MC version" || optionLabels(version) != "1.21, 1.20" {
		t.Errorf("select: label %q, options %q", version.Label, optionLabels(version))
	}
	size, err := f.svc.Define(ctx, games, Params{Label: "Size", Type: store.FieldDimensions, Unit: " blocks ", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	if size.Unit != "blocks" || !size.Required {
		t.Errorf("dimensions: unit %q, required %v", size.Unit, size.Required)
	}
	f.define(games, "Author note", store.FieldText)
	f.define(games, "Players", store.FieldNumber)
	f.define(games, "Tags", store.FieldMultiSelect, "Redstone", "Farm")
	f.define(games, "Survival friendly", store.FieldBool)

	own, err := f.svc.Own(ctx, games)
	if err != nil {
		t.Fatal(err)
	}
	if got := labels(own); got != "MC version, Size, Author note, Players, Tags, Survival friendly" {
		t.Errorf("fields in order of creation = %q", got)
	}
	// A unit only makes sense for numbers and sizes, options only for selects.
	text, err := f.svc.Define(ctx, games, Params{Label: "Plain", Type: store.FieldText, Unit: "cm", Options: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if text.Unit != "" || len(text.Options) != 0 {
		t.Errorf("text field kept unit %q / options %v", text.Unit, text.Options)
	}
}

func TestDefineRejectsInvalidInput(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	f.define(games, "Version", store.FieldText)
	many := make([]string, MaxOptions+1)
	for i := range many {
		many[i] = fmt.Sprintf("option %d", i)
	}
	cases := []struct {
		name  string
		p     Params
		field string
	}{
		{"empty label", Params{Label: "   ", Type: store.FieldText}, "label"},
		{"long label", Params{Label: strings.Repeat("x", LabelMaxLen+1), Type: store.FieldText}, "label"},
		{"duplicate label", Params{Label: "version", Type: store.FieldNumber}, "label"},
		{"unknown type", Params{Label: "Other", Type: "date"}, "type"},
		{"missing type", Params{Label: "Other"}, "type"},
		{"long unit", Params{Label: "Other", Type: store.FieldNumber, Unit: strings.Repeat("u", UnitMaxLen+1)}, "unit"},
		{"select without options", Params{Label: "Other", Type: store.FieldSelect}, "options"},
		{"multiselect with blank options", Params{Label: "Other", Type: store.FieldMultiSelect, Options: []string{" ", ""}}, "options"},
		{"long option", Params{Label: "Other", Type: store.FieldSelect, Options: []string{strings.Repeat("o", OptionMaxLen+1)}}, "options"},
		{"too many options", Params{Label: "Other", Type: store.FieldSelect, Options: many}, "options"},
	}
	for _, c := range cases {
		_, err := f.svc.Define(ctx, games, c.p)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		fieldError(t, err, c.field)
	}
	if own, _ := f.svc.Own(ctx, games); len(own) != 1 {
		t.Errorf("rejected definitions left %d fields behind, want 1", len(own))
	}
	if _, err := f.svc.Define(ctx, 9999, Params{Label: "X", Type: store.FieldText}); !errors.Is(err, categories.ErrNotFound) {
		t.Errorf("unknown category: err = %v", err)
	}
}

func TestFieldLimitPerCategory(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	for i := 0; i < MaxFieldsPerLevel; i++ {
		f.define(games, fmt.Sprintf("Field %d", i), store.FieldText)
	}
	_, err := f.svc.Define(ctx, games, Params{Label: "One too many", Type: store.FieldText})
	fieldError(t, err, "label")
}

func TestFieldsAreInheritedBySubcategories(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	minecraft := f.category(games, "Minecraft")
	schematics := f.category(minecraft, "Schematics")
	media := f.category(0, "Media")

	f.define(games, "Platform", store.FieldText)
	f.define(minecraft, "MC version", store.FieldText)
	f.define(schematics, "Size", store.FieldDimensions)
	f.define(games, "Players", store.FieldNumber)
	f.define(media, "Artist", store.FieldText)

	cases := map[int64]string{
		games:      "Platform, Players",
		minecraft:  "Platform, Players, MC version",
		schematics: "Platform, Players, MC version, Size",
		media:      "Artist",
	}
	for category, want := range cases {
		if got := labels(f.effective(category)); got != want {
			t.Errorf("fields of %s = %q, want %q", f.node(category).Path, got, want)
		}
	}
	if own, _ := f.svc.Own(ctx, schematics); labels(own) != "Size" {
		t.Errorf("own fields of schematics = %q", labels(own))
	}
}

func TestFieldNameIsUniqueAlongABranch(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	minecraft := f.category(games, "Minecraft")
	schematics := f.category(minecraft, "Schematics")
	factorio := f.category(games, "Factorio")
	f.define(minecraft, "Version", store.FieldText)

	for name, category := range map[string]int64{"same": minecraft, "above": games, "below": schematics} {
		_, err := f.svc.Define(ctx, category, Params{Label: "VERSION", Type: store.FieldText})
		if err == nil {
			t.Errorf("%s: duplicate name accepted", name)
			continue
		}
		fieldError(t, err, "label")
	}
	// A sibling branch never shows both fields together, so the name is free there.
	if _, err := f.svc.Define(ctx, factorio, Params{Label: "Version", Type: store.FieldText}); err != nil {
		t.Errorf("sibling branch: %v", err)
	}
}

func TestMovingACategoryMustNotDuplicateAFieldName(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	minecraft := f.category(games, "Minecraft")
	schematics := f.category(minecraft, "Schematics")
	media := f.category(0, "Media")
	tools := f.category(0, "Tools")
	f.define(schematics, "Version", store.FieldText)
	f.define(media, "version", store.FieldNumber)

	// The clash sits one level below the category that moves.
	err := f.cats.Move(ctx, minecraft, &media)
	if msg := fieldError(t, err, "parent"); !strings.Contains(msg, "Version") {
		t.Errorf("message does not name the field: %q", msg)
	}
	if f.node(minecraft).Path != "games/minecraft" {
		t.Errorf("category moved despite the clash: %s", f.node(minecraft).Path)
	}
	if err := f.cats.Move(ctx, minecraft, &tools); err != nil {
		t.Errorf("move without clash: %v", err)
	}
	if err := f.cats.Move(ctx, minecraft, nil); err != nil {
		t.Errorf("move to the top level: %v", err)
	}
}

func TestUpdateField(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	f.define(games, "Platform", store.FieldText)
	size := f.define(games, "Size", store.FieldNumber)

	if err := f.svc.Update(ctx, size.ID, Params{Label: "Build size", Required: true, Unit: "blocks", Type: store.FieldText}); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.Get(ctx, size.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Label != "Build size" || !got.Required || got.Unit != "blocks" {
		t.Errorf("after update: %+v", got.CategoryField)
	}
	if got.Type != store.FieldNumber {
		t.Errorf("type changed to %s; the type of a field is fixed", got.Type)
	}
	// Keeping its own name is not a clash, taking another field's name is.
	if err := f.svc.Update(ctx, size.ID, Params{Label: "build SIZE"}); err != nil {
		t.Errorf("same name in other case: %v", err)
	}
	fieldError(t, f.svc.Update(ctx, size.ID, Params{Label: "platform"}), "label")
	fieldError(t, f.svc.Update(ctx, size.ID, Params{Label: ""}), "label")
	if err := f.svc.Update(ctx, 9999, Params{Label: "X"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown field: err = %v", err)
	}
}

func TestUpdateOptionsKeepsStoredValues(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	version := f.define(games, "Version", store.FieldSelect, "1.19", "1.20", "1.21")
	old, mid, latest := version.Options[0].ID, version.Options[1].ID, version.Options[2].ID
	onOld := f.entry(games, "on-old", Values{version.ID: {Options: []int64{old}}})
	onLatest := f.entry(games, "on-latest", Values{version.ID: {Options: []int64{latest}}})

	// Rename one, remove one, swap nothing, add two (one of them twice).
	err := f.svc.Update(ctx, version.ID, Params{
		Label:   "Version",
		Renamed: map[int64]string{latest: "1.21.4", old: " "},
		Options: []string{"1.22", "Snapshot", "snapshot"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := f.svc.Get(ctx, version.ID)
	if optionLabels(got) != "1.20, 1.21.4, 1.22, Snapshot" {
		t.Errorf("options = %q", optionLabels(got))
	}
	if got.Options[0].ID != mid || got.Options[1].ID != latest {
		t.Error("kept options changed their IDs")
	}
	fields := f.effective(games)
	if v, _ := Load(ctx, f.q, onLatest, fields); !reflect.DeepEqual(v[version.ID].Options, []int64{latest}) {
		t.Errorf("value of the renamed option = %v", v[version.ID])
	}
	if v, _ := Load(ctx, f.q, onOld, fields); len(v) != 0 {
		t.Errorf("value of the removed option survived: %v", v)
	}

	// Two options can swap their names in one go.
	if err := f.svc.Update(ctx, version.ID, Params{Label: "Version", Renamed: map[int64]string{mid: "1.21.4", latest: "1.20"}}); err != nil {
		t.Fatalf("swap names: %v", err)
	}
	got, _ = f.svc.Get(ctx, version.ID)
	if got.Options[0].Label != "1.21.4" || got.Options[1].Label != "1.20" {
		t.Errorf("after swap: %q", optionLabels(got))
	}
	// Renaming onto an existing name and removing every option are refused.
	fieldError(t, f.svc.Update(ctx, version.ID, Params{Label: "Version", Renamed: map[int64]string{mid: "1.22"}}), "options")
	all := map[int64]string{}
	for _, o := range got.Options {
		all[o.ID] = ""
	}
	fieldError(t, f.svc.Update(ctx, version.ID, Params{Label: "Version", Renamed: all}), "options")
	if after, _ := f.svc.Get(ctx, version.ID); len(after.Options) != 4 {
		t.Errorf("refused update changed the options: %q", optionLabels(after))
	}
}

func TestShiftFields(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	a := f.define(games, "A", store.FieldText)
	f.define(games, "B", store.FieldText)
	c := f.define(games, "C", store.FieldText)
	order := func() string {
		own, _ := f.svc.Own(ctx, games)
		return labels(own)
	}
	steps := []struct {
		id        int64
		direction int
		want      string
	}{
		{c.ID, -1, "A, C, B"},
		{c.ID, -1, "C, A, B"},
		{c.ID, -1, "C, A, B"}, // already first
		{a.ID, +1, "C, B, A"},
		{a.ID, +1, "C, B, A"}, // already last
	}
	for _, step := range steps {
		if err := f.svc.Shift(ctx, step.id, step.direction); err != nil {
			t.Fatal(err)
		}
		if got := order(); got != step.want {
			t.Errorf("order = %q, want %q", got, step.want)
		}
	}
	if err := f.svc.Shift(ctx, 9999, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown field: err = %v", err)
	}
}

func TestDeleteFieldRemovesItsValues(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	note := f.define(games, "Note", store.FieldText)
	players := f.define(games, "Players", store.FieldNumber)
	entry := f.entry(games, "e", Values{note.ID: {Text: "hello"}, players.ID: {Number: 4}})

	if n, _ := f.svc.Usage(ctx, note.ID); n != 1 {
		t.Errorf("usage = %d, want 1", n)
	}
	if err := f.svc.Delete(ctx, note.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, note.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: err = %v", err)
	}
	values, err := Load(ctx, f.q, entry, f.effective(games))
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 1 || values[players.ID].Number != 4 {
		t.Errorf("values after deleting the field = %v", values)
	}
	if _, err := f.q.GetEntry(ctx, entry); err != nil {
		t.Errorf("the entry itself must stay: %v", err)
	}
}

// ---------- Values ----------

func TestParseValues(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	note := f.define(games, "Note", store.FieldText)
	players := f.define(games, "Players", store.FieldNumber)
	version := f.define(games, "Version", store.FieldSelect, "1.20", "1.21")
	kinds := f.define(games, "Kind", store.FieldMultiSelect, "Redstone", "Farm", "House")
	survival := f.define(games, "Survival", store.FieldBool)
	size := f.define(games, "Size", store.FieldDimensions)
	fields := f.effective(games)
	v120, v121 := version.Options[0].ID, version.Options[1].ID
	redstone, farm, house := kinds.Options[0].ID, kinds.Options[1].ID, kinds.Options[2].ID

	form := url.Values{
		note.InputName():        {"  a   quiet\tnote "},
		players.InputName():     {" 1,5 "},
		version.InputName():     {id(v121)},
		kinds.InputName():       {id(house), id(redstone), id(house), ""},
		survival.InputName():    {"no"},
		size.InputName() + "_w": {"12"},
		size.InputName() + "_h": {"8.5"},
		"f9999":                 {"ignored"},
	}
	values, errs := Parse(fields, form, true)
	if errs != nil {
		t.Fatalf("errors: %v", errs)
	}
	want := Values{
		note.ID:     {Text: "a quiet note"},
		players.ID:  {Number: 1.5},
		version.ID:  {Options: []int64{v121}},
		kinds.ID:    {Options: []int64{redstone, house}}, // option order, no duplicates
		survival.ID: {Bool: false},
		size.ID:     {Size: [3]float64{12, 8.5, 0}},
	}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("values = %v\nwant     %v", values, want)
	}

	invalid := []struct {
		name  string
		field Field
		form  url.Values
	}{
		{"text too long", note, url.Values{note.InputName(): {strings.Repeat("x", TextMaxLen+1)}}},
		{"number with letters", players, url.Values{players.InputName(): {"12abc"}}},
		{"number as exponent", players, url.Values{players.InputName(): {"1e9"}}},
		{"number infinity", players, url.Values{players.InputName(): {"Inf"}}},
		{"number not a number", players, url.Values{players.InputName(): {"NaN"}}},
		{"number too large", players, url.Values{players.InputName(): {"10000000000000"}}},
		{"number with two commas", players, url.Values{players.InputName(): {"1,2,3"}}},
		{"select: unknown option", version, url.Values{version.InputName(): {"9999"}}},
		{"select: option of another field", version, url.Values{version.InputName(): {id(farm)}}},
		{"select: not a number", version, url.Values{version.InputName(): {"1.21"}}},
		{"select: two options", version, url.Values{version.InputName(): {id(v120), id(v121)}}},
		{"multiselect: unknown option", kinds, url.Values{kinds.InputName(): {id(farm), "9999"}}},
		{"bool: other word", survival, url.Values{survival.InputName(): {"maybe"}}},
		{"size: only width", size, url.Values{size.InputName() + "_w": {"3"}}},
		{"size: only depth", size, url.Values{size.InputName() + "_d": {"3"}}},
		{"size: zero", size, url.Values{size.InputName() + "_w": {"0"}, size.InputName() + "_h": {"2"}}},
		{"size: negative", size, url.Values{size.InputName() + "_w": {"4"}, size.InputName() + "_h": {"-2"}}},
		{"size: text", size, url.Values{size.InputName() + "_w": {"wide"}, size.InputName() + "_h": {"2"}}},
	}
	for _, c := range invalid {
		// Malformed input is refused even in a draft.
		values, errs := Parse(fields, c.form, false)
		if errs[c.field.InputName()] == "" {
			t.Errorf("%s: accepted (values %v, errors %v)", c.name, values, errs)
		}
		if _, stored := values[c.field.ID]; stored {
			t.Errorf("%s: a value was kept despite the error", c.name)
		}
		if len(errs) != 1 {
			t.Errorf("%s: errors on other fields: %v", c.name, errs)
		}
	}
}

func TestRequiredFieldsOnlyBlockACompleteEntry(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	types := map[string]store.FieldType{
		"Note": store.FieldText, "Players": store.FieldNumber, "Version": store.FieldSelect,
		"Kind": store.FieldMultiSelect, "Survival": store.FieldBool, "Size": store.FieldDimensions,
	}
	for label, typ := range types {
		p := Params{Label: label, Type: typ, Required: true}
		if typ == store.FieldSelect || typ == store.FieldMultiSelect {
			p.Options = []string{"a", "b"}
		}
		if _, err := f.svc.Define(ctx, games, p); err != nil {
			t.Fatal(err)
		}
	}
	f.define(games, "Optional", store.FieldText)
	fields := f.effective(games)

	if values, errs := Parse(fields, url.Values{}, false); errs != nil || len(values) != 0 {
		t.Errorf("draft: values %v, errors %v", values, errs)
	}
	_, errs := Parse(fields, url.Values{}, true)
	if len(errs) != len(types) {
		t.Errorf("complete: %d errors, want one per required field (%d): %v", len(errs), len(types), errs)
	}
	for _, field := range fields {
		if field.Required && errs[field.InputName()] == "" {
			t.Errorf("no message for required field %q", field.Label)
		}
	}
	// "No" is an answer: a required yes/no field accepts it.
	var survival Field
	for _, field := range fields {
		if field.Label == "Survival" {
			survival = field
		}
	}
	if _, errs := Parse([]Field{survival}, url.Values{survival.InputName(): {"no"}}, true); errs != nil {
		t.Errorf("required bool answered with no: %v", errs)
	}
}

func TestSaveAndLoadValues(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	minecraft := f.category(games, "Minecraft")
	media := f.category(0, "Media")
	note := f.define(games, "Note", store.FieldText)
	players := f.define(games, "Players", store.FieldNumber)
	kinds := f.define(minecraft, "Kind", store.FieldMultiSelect, "Redstone", "Farm", "House")
	survival := f.define(minecraft, "Survival", store.FieldBool)
	size := f.define(minecraft, "Size", store.FieldDimensions)
	flat := f.define(minecraft, "Footprint", store.FieldDimensions)
	artist := f.define(media, "Artist", store.FieldText)
	redstone, house := kinds.Options[0].ID, kinds.Options[2].ID

	stored := Values{
		note.ID:     {Text: "It's 100% \"fine\" <b>"},
		players.ID:  {Number: -2.25},
		kinds.ID:    {Options: []int64{redstone, house}},
		survival.ID: {Bool: true},
		size.ID:     {Size: [3]float64{12, 8, 3}},
		flat.ID:     {Size: [3]float64{16, 16, 0}},
		artist.ID:   {Text: "does not apply to this category"},
	}
	entry := f.entry(minecraft, "e", stored)
	fields := f.effective(minecraft)
	got, err := Load(ctx, f.q, entry, fields)
	if err != nil {
		t.Fatal(err)
	}
	want := Values{}
	for fieldID, value := range stored {
		if fieldID != artist.ID {
			want[fieldID] = value
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loaded = %v\nwant     %v", got, want)
	}

	// Saving again replaces everything, including values that were cleared.
	if err := Save(ctx, f.q, entry, fields, Values{players.ID: {Number: 7}, survival.ID: {Bool: false}}); err != nil {
		t.Fatal(err)
	}
	got, _ = Load(ctx, f.q, entry, fields)
	if !reflect.DeepEqual(got, Values{players.ID: {Number: 7}, survival.ID: {Bool: false}}) {
		t.Errorf("after replacing: %v", got)
	}
}

func TestFormatValues(t *testing.T) {
	kinds := Field{CategoryField: store.CategoryField{Type: store.FieldMultiSelect}, Options: []Option{{1, "Redstone"}, {2, "Farm"}}}
	cases := []struct {
		field Field
		value Value
		want  string
	}{
		{Field{CategoryField: store.CategoryField{Type: store.FieldText}}, Value{Text: "plain"}, "plain"},
		{Field{CategoryField: store.CategoryField{Type: store.FieldNumber}}, Value{Number: 12}, "12"},
		{Field{CategoryField: store.CategoryField{Type: store.FieldNumber, Unit: "m"}}, Value{Number: 1.5}, "1.5 m"},
		{Field{CategoryField: store.CategoryField{Type: store.FieldBool}}, Value{Bool: true}, "Yes"},
		{Field{CategoryField: store.CategoryField{Type: store.FieldBool}}, Value{}, "No"},
		{Field{CategoryField: store.CategoryField{Type: store.FieldDimensions, Unit: "blocks"}}, Value{Size: [3]float64{12, 8, 3}}, "12 × 8 × 3 blocks"},
		{Field{CategoryField: store.CategoryField{Type: store.FieldDimensions}}, Value{Size: [3]float64{16, 0.5, 0}}, "16 × 0.5"},
		{kinds, Value{Options: []int64{1, 2}}, "Redstone, Farm"},
		{kinds, Value{Options: []int64{2, 99}}, "Farm"},
	}
	for _, c := range cases {
		if got := Format(c.field, c.value); got != c.want {
			t.Errorf("Format(%s, %+v) = %q, want %q", c.field.Type, c.value, got, c.want)
		}
	}
}

// ---------- Filters ----------

// filterFixture files five builds with known values.
type filterFixture struct {
	*fixture
	games, minecraft                                 int64
	note, players, version, kinds, survival, size    Field
	v119, v120, v121, redstone, farm, house, unusedK int64
}

func newFilterFixture(t *testing.T) *filterFixture {
	f := &filterFixture{fixture: newFixture(t)}
	f.games = f.category(0, "Games")
	f.minecraft = f.category(f.games, "Minecraft")
	f.note = f.define(f.games, "Note", store.FieldText)
	f.players = f.define(f.games, "Players", store.FieldNumber)
	f.version = f.define(f.minecraft, "Version", store.FieldSelect, "1.19", "1.20", "1.21")
	f.kinds = f.define(f.minecraft, "Kind", store.FieldMultiSelect, "Redstone", "Farm", "House", "Unused")
	f.survival = f.define(f.minecraft, "Survival", store.FieldBool)
	f.size = f.define(f.minecraft, "Size", store.FieldDimensions)
	f.v119, f.v120, f.v121 = f.version.Options[0].ID, f.version.Options[1].ID, f.version.Options[2].ID
	f.redstone, f.farm, f.house, f.unusedK = f.kinds.Options[0].ID, f.kinds.Options[1].ID, f.kinds.Options[2].ID, f.kinds.Options[3].ID

	f.entry(f.minecraft, "alpha", Values{
		f.note.ID: {Text: "Iron farm, 100% afk"}, f.players.ID: {Number: 1},
		f.version.ID: {Options: []int64{f.v121}}, f.kinds.ID: {Options: []int64{f.redstone, f.farm}},
		f.survival.ID: {Bool: true}, f.size.ID: {Size: [3]float64{16, 20, 16}},
	})
	f.entry(f.minecraft, "bravo", Values{
		f.note.ID: {Text: "Starter house"}, f.players.ID: {Number: 4},
		f.version.ID: {Options: []int64{f.v120}}, f.kinds.ID: {Options: []int64{f.house}},
		f.survival.ID: {Bool: true}, f.size.ID: {Size: [3]float64{9, 6, 11}},
	})
	f.entry(f.minecraft, "charlie", Values{
		f.note.ID: {Text: "under_score door"}, f.players.ID: {Number: 2.5},
		f.version.ID: {Options: []int64{f.v121}}, f.kinds.ID: {Options: []int64{f.redstone}},
		f.survival.ID: {Bool: false}, f.size.ID: {Size: [3]float64{3, 3, 0}},
	})
	f.entry(f.minecraft, "delta", Values{
		f.kinds.ID: {Options: []int64{f.redstone, f.farm, f.house}}, f.players.ID: {Number: 0},
	})
	f.entry(f.minecraft, "echo", Values{})
	return f
}

func TestFilterQueries(t *testing.T) {
	f := newFilterFixture(t)
	n := func(field Field) string { return field.InputName() }
	cases := []struct {
		name  string
		query string
		want  string
	}{
		{"no filter", "", "alpha bravo charlie delta echo"},

		{"text contains", n(f.note) + "=farm", "alpha"},
		{"text ignores case", n(f.note) + "=STARTER", "bravo"},
		{"text: percent is literal", n(f.note) + "=100%25", "alpha"},
		{"text: percent is no wildcard", n(f.note) + "=i%25m", ""},
		{"text: underscore is literal", n(f.note) + "=under_score", "charlie"},
		{"text: underscore is no wildcard", n(f.note) + "=under_scor_", ""},
		{"text: no match", n(f.note) + "=castle", ""},

		{"number from", n(f.players) + "_min=2", "bravo charlie"},
		{"number up to", n(f.players) + "_max=1", "alpha delta"},
		{"number between", n(f.players) + "_min=1&" + n(f.players) + "_max=2.5", "alpha charlie"},
		{"number with decimal comma", n(f.players) + "_min=2,5&" + n(f.players) + "_max=2,5", "charlie"},
		{"number: zero is a value", n(f.players) + "_max=0", "delta"},

		{"select one", n(f.version) + "=" + id(f.v121), "alpha charlie"},
		{"select any of", n(f.version) + "=" + id(f.v120) + "&" + n(f.version) + "=" + id(f.v121), "alpha bravo charlie"},
		{"select: unused option", n(f.version) + "=" + id(f.v119), ""},

		{"multiselect one", n(f.kinds) + "=" + id(f.redstone), "alpha charlie delta"},
		{"multiselect must have all", n(f.kinds) + "=" + id(f.redstone) + "&" + n(f.kinds) + "=" + id(f.farm), "alpha delta"},
		{"multiselect all three", n(f.kinds) + "=" + id(f.redstone) + "&" + n(f.kinds) + "=" + id(f.farm) + "&" + n(f.kinds) + "=" + id(f.house), "delta"},
		{"multiselect: unused option", n(f.kinds) + "=" + id(f.unusedK), ""},

		{"bool yes", n(f.survival) + "=yes", "alpha bravo"},
		{"bool no leaves out unanswered", n(f.survival) + "=no", "charlie"},

		{"size: width up to", n(f.size) + "_w_max=9", "bravo charlie"},
		{"size: fits in a box", n(f.size) + "_w_max=16&" + n(f.size) + "_h_max=20&" + n(f.size) + "_d_max=16", "alpha bravo"},
		{"size: height from", n(f.size) + "_h_min=6", "alpha bravo"},
		{"size: depth bound leaves out flat builds", n(f.size) + "_d_min=1", "alpha bravo"},

		{"conditions combine", n(f.version) + "=" + id(f.v121) + "&" + n(f.survival) + "=yes", "alpha"},
		{"conditions combine to nothing", n(f.version) + "=" + id(f.v120) + "&" + n(f.kinds) + "=" + id(f.redstone), ""},
		{"three conditions", n(f.kinds) + "=" + id(f.redstone) + "&" + n(f.players) + "_min=1&" + n(f.note) + "=door", "charlie"},
	}
	for _, c := range cases {
		if got := f.matching(f.minecraft, c.query); got != c.want {
			t.Errorf("%s (%s) = %q, want %q", c.name, c.query, got, c.want)
		}
	}
}

func TestFilterIgnoresWhatItDoesNotUnderstand(t *testing.T) {
	f := newFilterFixture(t)
	n := func(field Field) string { return field.InputName() }
	all := "alpha bravo charlie delta echo"
	ignored := []string{
		"f9999=x",                       // no such field
		n(f.players) + "_min=many",      // not a number
		n(f.players) + "_min=1%3BDROP",  // not a number either
		n(f.version) + "=9999",          // no such option
		n(f.version) + "=" + id(f.farm), // option of another field
		n(f.version) + "=1.21",          // label instead of ID
		n(f.survival) + "=maybe",        // neither yes nor no
		n(f.size) + "_x_max=3",          // no such axis
		n(f.note) + "=+++",              // only whitespace
		n(f.players) + "=3",             // a number field has no exact parameter
		"q=farm&page=2&sort=new",        // other parameters of the page
	}
	for _, query := range ignored {
		if got := f.matching(f.minecraft, query); got != all {
			t.Errorf("%q narrowed the list to %q", query, got)
		}
	}
	// Input that tries to break out of the query is only ever a value.
	hostile := n(f.note) + "=" + url.QueryEscape(`' OR '1'='1`)
	if got := f.matching(f.minecraft, hostile); got != "" {
		t.Errorf("quote in a filter matched %q", got)
	}
}

func TestFilterOnlyKnowsTheFieldsOfTheCategory(t *testing.T) {
	f := newFilterFixture(t)
	// Seen from "Games", the Minecraft fields are not on offer: their
	// parameters do nothing, the inherited ones still work.
	query := f.version.InputName() + "=" + id(f.v121)
	if got := f.matching(f.games, query); got != "alpha bravo charlie delta echo" {
		t.Errorf("field of a subcategory filtered the parent listing: %q", got)
	}
	if got := f.matching(f.games, f.players.InputName()+"_min=4"); got != "bravo" {
		t.Errorf("inherited field = %q, want bravo", got)
	}
}

func TestFilterQueryRoundTrip(t *testing.T) {
	f := newFilterFixture(t)
	fields := f.effective(f.minecraft)
	n := func(field Field) string { return field.InputName() }
	raw := url.Values{
		n(f.note):             {"  iron   farm "},
		n(f.players) + "_min": {"1,5"},
		n(f.version):          {id(f.v121), id(f.v120), "9999"},
		n(f.kinds):            {id(f.farm)},
		n(f.survival):         {"no"},
		n(f.size) + "_w_max":  {"16"},
		n(f.size) + "_d_min":  {"2"},
		"page":                {"3"},
	}
	filter := ParseFilter(fields, raw)
	if len(filter) != 6 {
		t.Fatalf("%d conditions, want 6", len(filter))
	}
	canonical := filter.Query()
	want := url.Values{
		n(f.note):             {"iron farm"},
		n(f.players) + "_min": {"1.5"},
		n(f.version):          {id(f.v120), id(f.v121)},
		n(f.kinds):            {id(f.farm)},
		n(f.survival):         {"no"},
		n(f.size) + "_w_max":  {"16"},
		n(f.size) + "_d_min":  {"2"},
	}
	if !reflect.DeepEqual(canonical, want) {
		t.Errorf("canonical query = %v\nwant             %v", canonical, want)
	}
	// Parsing the canonical form gives the same filter again.
	if again := ParseFilter(fields, canonical); !reflect.DeepEqual(again, filter) {
		t.Error("canonical query does not parse back to the same filter")
	}
	if where, args := (Filter{}).Where("e.id"); where != "" || args != nil {
		t.Errorf("empty filter produced SQL %q %v", where, args)
	}
}

// Encode writes values back as the form inputs Parse reads: what was stored
// shows up in the edit form and survives saving unchanged.
func TestEncodeIsTheInverseOfParse(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games")
	text := f.define(games, "Version", store.FieldText)
	number := f.define(games, "Players", store.FieldNumber)
	yes := f.define(games, "Survival", store.FieldBool)
	no := f.define(games, "Mods", store.FieldBool)
	unset := f.define(games, "Tested", store.FieldBool)
	one := f.define(games, "Kind", store.FieldSelect, "Iron", "Gold")
	many := f.define(games, "Biomes", store.FieldMultiSelect, "Plains", "Desert", "Ocean")
	flat := f.define(games, "Footprint", store.FieldDimensions)
	deep := f.define(games, "Size", store.FieldDimensions)
	all := f.effective(games)

	values := Values{
		text.ID:   {Text: "1.21 & <more>"},
		number.ID: {Number: 12.5},
		yes.ID:    {Bool: true},
		no.ID:     {Bool: false},
		one.ID:    {Options: []int64{one.Options[1].ID}},
		many.ID:   {Options: []int64{many.Options[0].ID, many.Options[2].ID}},
		flat.ID:   {Size: [3]float64{16, 9, 0}},
		deep.ID:   {Size: [3]float64{1.5, 2, 3}},
	}
	form := Encode(all, values)
	if _, ok := form[unset.InputName()]; ok {
		t.Errorf("a field without a value got an input: %v", form[unset.InputName()])
	}
	if got := form.Get(number.InputName()); got != "12.5" {
		t.Errorf("number input = %q", got)
	}
	if got := form.Get(flat.AxisNames()[2]); got != "" {
		t.Errorf("depth that was not given = %q", got)
	}
	back, errs := Parse(all, form, true)
	if errs != nil {
		t.Fatalf("encoded values do not parse: %v", errs)
	}
	if !reflect.DeepEqual(back, values) {
		t.Errorf("round trip changed the values:\n got  %+v\n want %+v", back, values)
	}
	if got := Encode(all, Values{}); len(got) != 0 {
		t.Errorf("no values encode to %v", got)
	}
}
