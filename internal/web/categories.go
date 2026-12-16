package web

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

const categoriesAdminPath = "/settings/categories"

// ---- Public pages ----------------------------------------------------------

// categoryLinks turns the nodes the visitor may see into list rows.
func categoryLinks(nodes []*categories.Node, s authz.Subject) []templates.CategoryLink {
	visible := categories.Visible(nodes, s)
	links := make([]templates.CategoryLink, 0, len(visible))
	for _, n := range visible {
		links = append(links, templates.CategoryLink{
			Name: n.Name, URL: n.URL(), Description: n.Description,
			Restricted:    n.Audience.Restricted(),
			Subcategories: len(categories.Visible(n.Children, s)),
		})
	}
	return links
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	view := templates.HomeView{
		Categories:          categoryLinks(tree.Roots(), subject(r)),
		CanManageCategories: authz.Can(subject(r), authz.ManageCategories),
	}
	s.render(w, r, http.StatusOK, templates.Home(s.page(r, ""), view))
}

// visibleCategory resolves the category addressed by /c/<path>. A category
// the visitor may not see is reported exactly like one that does not exist.
func (s *Server) visibleCategory(w http.ResponseWriter, r *http.Request) (*categories.Node, bool) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return nil, false
	}
	node := tree.ByPath(strings.Trim(chi.URLParam(r, "*"), "/"))
	if node == nil || !authz.CanSee(subject(r), node.Audience) {
		s.renderError(w, r, http.StatusNotFound)
		return nil, false
	}
	return node, true
}

func (s *Server) handleCategoryPage(w http.ResponseWriter, r *http.Request) {
	node, ok := s.visibleCategory(w, r)
	if !ok {
		return
	}
	who := subject(r)
	listing, err := s.entries.List(r.Context(), who, entries.ListOptions{Category: node, Page: pageParam(r)})
	if err != nil {
		s.serverError(w, r, "list entries", err)
		return
	}
	view := templates.CategoryView{
		ID: node.ID, Name: node.Name, Description: node.Description,
		Restricted: node.Audience.Restricted(),
		Children:   categoryLinks(node.Children, who),
		Entries:    entryRows(listing, who),
		Pager:      pagerOf(listing, node.URL()),
		CanCreate:  authz.CanFileIn(who, node.Audience),
	}
	for _, ancestor := range node.Ancestors() {
		view.Crumbs = append(view.Crumbs, templates.Crumb{Name: ancestor.Name, URL: ancestor.URL()})
	}
	if authz.Can(who, authz.ManageCategories) {
		view.EditURL = categoriesAdminPath + "/" + strconv.FormatInt(node.ID, 10)
	}
	s.render(w, r, http.StatusOK, templates.CategoryPage(s.pageWithFlash(w, r, node.Name), view))
}

// ---- Administration --------------------------------------------------------

// ruleLabel describes a category's own visibility setting.
func ruleLabel(n *categories.Node, roleNames map[string]string) string {
	switch n.Visibility {
	case store.CategoryMembers:
		return "Members only"
	case store.CategoryRoles:
		return "Only " + joinRoleNames(n.Roles, roleNames)
	}
	return ""
}

// inheritedLabel describes the rule a category gets from its ancestors, if
// that rule restricts it.
func inheritedLabel(n *categories.Node, roleNames map[string]string) string {
	if n.Parent == nil || !n.Parent.Audience.Restricted() {
		return ""
	}
	inherited := n.Parent.Audience
	if inherited.Roles == nil {
		return "members only"
	}
	keys := make([]string, 0, len(inherited.Roles))
	for key := range inherited.Roles {
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return "admins only"
	}
	return "only " + joinRoleNames(keys, roleNames)
}

func joinRoleNames(keys []string, roleNames map[string]string) string {
	names := make([]string, 0, len(keys))
	for _, key := range keys {
		if name := roleNames[key]; name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func categoryRows(nodes []*categories.Node, roleNames map[string]string) []templates.CategoryRow {
	rows := make([]templates.CategoryRow, 0, len(nodes))
	for i, n := range nodes {
		rows = append(rows, templates.CategoryRow{
			ID: n.ID, Name: n.Name, URL: n.URL(),
			Rule: ruleLabel(n, roleNames), Inherited: inheritedLabel(n, roleNames), Upload: uploadLabel(n),
			First: i == 0, Last: i == len(nodes)-1,
			Children: categoryRows(n.Children, roleNames),
		})
	}
	return rows
}

// uploadLabel names the upload rules a category sets itself ("" = none).
func uploadLabel(n *categories.Node) string {
	var parts []string
	if n.UploadMaxBytes != nil {
		parts = append(parts, "Up to "+templates.FormatBytes(*n.UploadMaxBytes))
	}
	if n.UploadTypes != "" {
		parts = append(parts, n.UploadTypes)
	}
	return strings.Join(parts, " · ")
}

// parentOptions lists every category as a possible parent. When editing, the
// category itself and its subtree are disabled.
func parentOptions(tree *categories.Tree, editing *categories.Node) []templates.CategoryOption {
	options := make([]templates.CategoryOption, 0, tree.Len())
	tree.Walk(func(n *categories.Node) {
		names := make([]string, 0, n.Depth+1)
		for _, ancestor := range n.Ancestors() {
			names = append(names, ancestor.Name)
		}
		names = append(names, n.Name)
		options = append(options, templates.CategoryOption{
			ID: n.ID, Label: strings.Join(names, " / "),
			Disabled: editing != nil && n.IsWithin(editing),
		})
	})
	return options
}

// roleOptions loads the roles for selects and checkbox groups.
func (s *Server) roleOptions(r *http.Request) ([]templates.RoleOption, map[string]string, error) {
	roles, err := s.users.ListRoles(r.Context())
	if err != nil {
		return nil, nil, err
	}
	options := make([]templates.RoleOption, 0, len(roles))
	names := make(map[string]string, len(roles))
	for _, role := range roles {
		options = append(options, templates.RoleOption{
			Key: role.Key, Name: role.Name, Level: string(role.Level),
			IsCustom: role.IsCustom, IsAdmin: role.Key == store.RoleAdmin,
		})
		names[role.Key] = role.Name
	}
	return options, names, nil
}

// categoryFormFrom reads the submitted form.
func categoryFormFrom(r *http.Request, id int64) (templates.CategoryForm, categories.Params) {
	form := templates.CategoryForm{
		ID:          id,
		Name:        r.PostFormValue("name"),
		Slug:        r.PostFormValue("slug"),
		Description: r.PostFormValue("description"),
		Visibility:  r.PostFormValue("visibility"),
		Roles:       map[string]bool{},
		UploadLimit: r.PostFormValue("upload_limit"),
		UploadTypes: r.PostFormValue("upload_types"),
	}
	params := categories.Params{
		Name: form.Name, Slug: form.Slug, Description: form.Description,
		Visibility:  store.CategoryVisibility(form.Visibility),
		Roles:       r.PostForm["roles"],
		UploadLimit: form.UploadLimit, UploadTypes: form.UploadTypes,
	}
	for _, key := range params.Roles {
		form.Roles[key] = true
	}
	if raw := r.PostFormValue("parent"); raw != "" {
		// An unparsable value becomes an ID that cannot exist, so the
		// service reports it as a problem with the parent field.
		parent, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parent <= 0 {
			parent = -1
		}
		form.ParentID = parent
		params.ParentID = &parent
	}
	return form, params
}

func (s *Server) renderCategoriesAdmin(w http.ResponseWriter, r *http.Request, status int, form templates.CategoryForm) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	roles, roleNames, err := s.roleOptions(r)
	if err != nil {
		s.serverError(w, r, "load roles", err)
		return
	}
	data := templates.CategoriesAdmin{
		Tree:    categoryRows(tree.Roots(), roleNames),
		Parents: parentOptions(tree, nil),
		Roles:   roles,
		Form:    form,
	}
	s.render(w, r, status, templates.CategoriesAdminPage(s.pageWithFlash(w, r, "Categories"), data))
}

func (s *Server) handleCategoriesAdmin(w http.ResponseWriter, r *http.Request) {
	form := templates.CategoryForm{Visibility: string(store.CategoryInherit)}
	if parent, err := strconv.ParseInt(r.URL.Query().Get("parent"), 10, 64); err == nil && parent > 0 {
		form.ParentID = parent
	}
	s.renderCategoriesAdmin(w, r, http.StatusOK, form)
}

func (s *Server) handleCategoryCreate(w http.ResponseWriter, r *http.Request) {
	form, params := categoryFormFrom(r, 0)
	created, err := s.categories.Create(r.Context(), params)
	var fieldErrs validation.Errors
	if errors.As(err, &fieldErrs) {
		form.Errors = fieldErrs
		s.renderCategoriesAdmin(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	if err != nil {
		s.serverError(w, r, "create category", err)
		return
	}
	s.log.Info("category created", "category_id", created.ID, "by", subject(r).UserID)
	s.redirectWithFlash(w, r, categoriesAdminPath, "category-created")
}

func categoryIDParam(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	return id, err == nil && id > 0
}

// renderCategoryEdit shows the edit page. form is nil to show the stored
// values; fieldForm is the state of the "Add field" form, nil when untouched.
func (s *Server) renderCategoryEdit(w http.ResponseWriter, r *http.Request, status int, id int64, form *templates.CategoryForm, fieldForm *templates.FieldForm) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	node := tree.ByID(id)
	if node == nil {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	roles, _, err := s.roleOptions(r)
	if err != nil {
		s.serverError(w, r, "load roles", err)
		return
	}
	if form == nil {
		stored := node.Params()
		form = &templates.CategoryForm{
			ID: node.ID, Name: node.Name, Slug: node.Slug, Description: node.Description,
			Visibility: string(node.Visibility), Roles: map[string]bool{},
			UploadLimit: stored.UploadLimit, UploadTypes: stored.UploadTypes,
		}
		if node.ParentID != nil {
			form.ParentID = *node.ParentID
		}
		for _, key := range node.Roles {
			form.Roles[key] = true
		}
	}
	own, inherited, err := s.categoryFieldRows(r, tree, node)
	if err != nil {
		s.serverError(w, r, "load fields", err)
		return
	}
	data := templates.CategoryEdit{
		Name: node.Name, URL: node.URL(),
		Parents: parentOptions(tree, node), Roles: roles, Form: *form,
		HasChildren: len(node.Children) > 0,
		Fields:      own, InheritedFields: inherited,
		FieldTypes: fieldTypeNames, FieldForm: templates.FieldForm{Type: string(store.FieldText)},
	}
	if fieldForm != nil {
		data.FieldForm = *fieldForm
	}
	s.render(w, r, status, templates.CategoryEditPage(s.pageWithFlash(w, r, "Edit "+node.Name), data))
}

func (s *Server) handleCategoryEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := categoryIDParam(r)
	if !ok {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	s.renderCategoryEdit(w, r, http.StatusOK, id, nil, nil)
}

func (s *Server) handleCategoryUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := categoryIDParam(r)
	if !ok {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	form, params := categoryFormFrom(r, id)
	err := s.categories.Update(r.Context(), id, params)
	var fieldErrs validation.Errors
	switch {
	case errors.As(err, &fieldErrs):
		form.Errors = fieldErrs
	case errors.Is(err, categories.ErrCycle):
		form.Errors = map[string]string{"parent": "A category cannot be moved into itself or one of its subcategories."}
	case errors.Is(err, categories.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return
	case err != nil:
		s.serverError(w, r, "update category", err)
		return
	}
	if form.Errors != nil {
		s.renderCategoryEdit(w, r, http.StatusUnprocessableEntity, id, &form, nil)
		return
	}
	s.log.Info("category updated", "category_id", id, "by", subject(r).UserID)
	s.redirectWithFlash(w, r, categoriesAdminPath, "category-saved")
}

// handleCategoryShift moves a category one place up or down.
func (s *Server) handleCategoryShift(direction int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := categoryIDParam(r)
		if !ok {
			s.renderError(w, r, http.StatusNotFound)
			return
		}
		err := s.categories.Shift(r.Context(), id, direction)
		switch {
		case errors.Is(err, categories.ErrNotFound):
			s.redirectWithFlash(w, r, categoriesAdminPath, "not-found")
		case err != nil:
			s.serverError(w, r, "reorder category", err)
		default:
			http.Redirect(w, r, categoriesAdminPath, http.StatusSeeOther)
		}
	}
}

func (s *Server) handleCategoryDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := categoryIDParam(r)
	if !ok {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	err := s.categories.Delete(r.Context(), id)
	switch {
	case errors.Is(err, categories.ErrNotFound):
		s.redirectWithFlash(w, r, categoriesAdminPath, "not-found")
	case errors.Is(err, categories.ErrHasChildren):
		s.redirectWithFlash(w, r, categoriesAdminPath, "category-has-children")
	case errors.Is(err, categories.ErrNotEmpty):
		s.redirectWithFlash(w, r, categoriesAdminPath, "category-not-empty")
	case err != nil:
		s.serverError(w, r, "delete category", err)
	default:
		s.log.Info("category deleted", "category_id", id, "by", subject(r).UserID)
		s.redirectWithFlash(w, r, categoriesAdminPath, "category-deleted")
	}
}
