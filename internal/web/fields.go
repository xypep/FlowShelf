package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// fieldTypeNames are the type names shown to admins, in the order of the
// type select.
var fieldTypeNames = []templates.FieldTypeOption{
	{Value: string(store.FieldText), Name: "Text"},
	{Value: string(store.FieldNumber), Name: "Number"},
	{Value: string(store.FieldSelect), Name: "Single choice"},
	{Value: string(store.FieldMultiSelect), Name: "Multiple choice"},
	{Value: string(store.FieldBool), Name: "Yes / No"},
	{Value: string(store.FieldDimensions), Name: "Size (W × H × D)"},
}

func fieldTypeName(t store.FieldType) string {
	for _, option := range fieldTypeNames {
		if option.Value == string(t) {
			return option.Name
		}
	}
	return string(t)
}

func categoryEditPath(id int64) string {
	return categoriesAdminPath + "/" + strconv.FormatInt(id, 10)
}

// fieldRows turns fields into list rows. from names the category a field
// comes from; it is nil for the category's own fields.
func fieldRows(list []fields.Field, from func(categoryID int64) *categories.Node) []templates.FieldRow {
	rows := make([]templates.FieldRow, 0, len(list))
	for i, f := range list {
		row := templates.FieldRow{
			ID: f.ID, Label: f.Label, Type: fieldTypeName(f.Type), Required: f.Required,
			First: i == 0, Last: i == len(list)-1,
		}
		switch {
		case f.HasOptions():
			labels := make([]string, len(f.Options))
			for j, o := range f.Options {
				labels[j] = o.Label
			}
			row.Detail = strings.Join(labels, ", ")
		case f.Unit != "":
			row.Detail = "in " + f.Unit
		}
		if from != nil {
			if node := from(f.CategoryID); node != nil {
				row.From, row.FromURL = node.Name, categoryEditPath(node.ID)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// categoryFieldRows loads the field lists of the category edit page: the
// category's own fields and the ones it inherits from above.
func (s *Server) categoryFieldRows(r *http.Request, tree *categories.Tree, node *categories.Node) (own, inherited []templates.FieldRow, err error) {
	effective, err := s.fields.Effective(r.Context(), node)
	if err != nil {
		return nil, nil, err
	}
	var ownFields, inheritedFields []fields.Field
	for _, f := range effective {
		if f.CategoryID == node.ID {
			ownFields = append(ownFields, f)
		} else {
			inheritedFields = append(inheritedFields, f)
		}
	}
	return fieldRows(ownFields, nil), fieldRows(inheritedFields, tree.ByID), nil
}

// splitLines returns the non-empty lines of a textarea.
func splitLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func (s *Server) handleFieldCreate(w http.ResponseWriter, r *http.Request) {
	categoryID, ok := categoryIDParam(r)
	if !ok {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	form := templates.FieldForm{
		Label: r.PostFormValue("label"), Type: r.PostFormValue("type"), Unit: r.PostFormValue("unit"),
		Options: r.PostFormValue("options"), Required: r.PostFormValue("required") != "",
	}
	created, err := s.fields.Define(r.Context(), categoryID, fields.Params{
		Label: form.Label, Type: store.FieldType(form.Type), Required: form.Required,
		Unit: form.Unit, Options: splitLines(form.Options),
	})
	var fieldErrs validation.Errors
	switch {
	case errors.As(err, &fieldErrs):
		form.Errors = fieldErrs
		s.renderCategoryEdit(w, r, http.StatusUnprocessableEntity, categoryID, nil, &form)
	case errors.Is(err, categories.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case err != nil:
		s.serverError(w, r, "create field", err)
	default:
		s.log.Info("field created", "field_id", created.ID, "category_id", categoryID, "by", subject(r).UserID)
		s.redirectWithFlash(w, r, categoryEditPath(categoryID), "field-created")
	}
}

func fieldIDParam(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "fieldID"), 10, 64)
	return id, err == nil && id > 0
}

// loadField resolves the {fieldID} parameter; it answers 404 itself.
func (s *Server) loadField(w http.ResponseWriter, r *http.Request) (fields.Field, bool) {
	id, ok := fieldIDParam(r)
	if !ok {
		s.renderError(w, r, http.StatusNotFound)
		return fields.Field{}, false
	}
	field, err := s.fields.Get(r.Context(), id)
	switch {
	case errors.Is(err, fields.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return fields.Field{}, false
	case err != nil:
		s.serverError(w, r, "load field", err)
		return fields.Field{}, false
	}
	return field, true
}

func optionInputName(id int64) string { return "opt-" + strconv.FormatInt(id, 10) }

// renderFieldEdit shows the edit page of a field. form is nil to show the
// stored values.
func (s *Server) renderFieldEdit(w http.ResponseWriter, r *http.Request, status int, field fields.Field, form *templates.FieldForm) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	node := tree.ByID(field.CategoryID)
	if node == nil {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	usage, err := s.fields.Usage(r.Context(), field.ID)
	if err != nil {
		s.serverError(w, r, "count field values", err)
		return
	}
	data := templates.FieldEdit{
		ID: field.ID, Name: field.Label, TypeName: fieldTypeName(field.Type),
		HasUnit: field.HasUnit(), HasOptions: field.HasOptions(),
		CategoryName: node.Name, CategoryURL: categoryEditPath(node.ID), Usage: usage,
	}
	if form == nil {
		form = &templates.FieldForm{Label: field.Label, Unit: field.Unit, Required: field.Required}
	}
	data.Form = *form
	for _, o := range field.Options {
		label := o.Label
		if form.Renamed != nil {
			label = form.Renamed[o.ID]
		}
		data.Options = append(data.Options, templates.FieldOptionInput{InputName: optionInputName(o.ID), Label: label, Stored: o.Label})
	}
	s.render(w, r, status, templates.FieldEditPage(s.pageWithFlash(w, r, "Edit field "+field.Label), data))
}

func (s *Server) handleFieldEdit(w http.ResponseWriter, r *http.Request) {
	if field, ok := s.loadField(w, r); ok {
		s.renderFieldEdit(w, r, http.StatusOK, field, nil)
	}
}

func (s *Server) handleFieldUpdate(w http.ResponseWriter, r *http.Request) {
	field, ok := s.loadField(w, r)
	if !ok {
		return
	}
	form := templates.FieldForm{
		Label: r.PostFormValue("label"), Unit: r.PostFormValue("unit"),
		Options: r.PostFormValue("options"), Required: r.PostFormValue("required") != "",
		Renamed: map[int64]string{},
	}
	for _, o := range field.Options {
		// An option whose input was not sent at all stays as it is.
		if values, sent := r.PostForm[optionInputName(o.ID)]; sent && len(values) > 0 {
			form.Renamed[o.ID] = values[0]
		} else {
			form.Renamed[o.ID] = o.Label
		}
	}
	err := s.fields.Update(r.Context(), field.ID, fields.Params{
		Label: form.Label, Required: form.Required, Unit: form.Unit,
		Options: splitLines(form.Options), Renamed: form.Renamed,
	})
	var fieldErrs validation.Errors
	switch {
	case errors.As(err, &fieldErrs):
		form.Errors = fieldErrs
		s.renderFieldEdit(w, r, http.StatusUnprocessableEntity, field, &form)
	case errors.Is(err, fields.ErrNotFound), errors.Is(err, categories.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case err != nil:
		s.serverError(w, r, "update field", err)
	default:
		s.log.Info("field updated", "field_id", field.ID, "by", subject(r).UserID)
		s.redirectWithFlash(w, r, categoryEditPath(field.CategoryID), "field-saved")
	}
}

// handleFieldShift moves a field one place up or down.
func (s *Server) handleFieldShift(direction int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		field, ok := s.loadField(w, r)
		if !ok {
			return
		}
		if err := s.fields.Shift(r.Context(), field.ID, direction); err != nil && !errors.Is(err, fields.ErrNotFound) {
			s.serverError(w, r, "reorder field", err)
			return
		}
		http.Redirect(w, r, categoryEditPath(field.CategoryID), http.StatusSeeOther)
	}
}

func (s *Server) handleFieldDelete(w http.ResponseWriter, r *http.Request) {
	field, ok := s.loadField(w, r)
	if !ok {
		return
	}
	if err := s.fields.Delete(r.Context(), field.ID); err != nil && !errors.Is(err, fields.ErrNotFound) {
		s.serverError(w, r, "delete field", err)
		return
	}
	s.log.Info("field deleted", "field_id", field.ID, "category_id", field.CategoryID, "by", subject(r).UserID)
	s.redirectWithFlash(w, r, categoryEditPath(field.CategoryID), "field-deleted")
}
