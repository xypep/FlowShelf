package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	sizes "github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/markdown"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/internal/youtube"
	"github.com/xypep/flowshelf/web/templates"
)

// ---- Reading the form --------------------------------------------------------

// positiveID parses an ID from user input; anything else becomes 0.
func positiveID(raw string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// entryInput reads the submitted entry form.
func (s *Server) entryInput(r *http.Request) entries.Input {
	in := entries.Input{
		CategoryID:     positiveID(r.PostFormValue("category")),
		Title:          r.PostFormValue("title"),
		Description:    r.PostFormValue("description"),
		Visibility:     store.EntryVisibility(r.PostFormValue("visibility")),
		OriginalAuthor: r.PostFormValue("original_author"),
		SourceURL:      r.PostFormValue("source_url"),
		License:        r.PostFormValue("license"),
		Videos:         r.PostFormValue("videos"),
		Tags:           tagInput(r.PostForm),
		Uploads:        r.PostForm["upload"],
		VersionLabel:   r.PostFormValue("version"),
		Changelog:      r.PostFormValue("changelog"),
		Images:         r.PostForm["image"],
		Cover:          positiveID(r.PostFormValue("cover")),
		Form:           r.PostForm,
		Publish:        r.PostFormValue("action") == "publish",
	}
	for _, raw := range r.PostForm["remove_file"] {
		if id := positiveID(raw); id != 0 {
			in.RemoveFiles = append(in.RemoveFiles, id)
		}
	}
	if body := r.PostFormValue("text_body"); body != "" || r.PostFormValue("text_title") != "" {
		in.Texts = []entries.TextInput{{Title: r.PostFormValue("text_title"), Format: r.PostFormValue("text_format"), Body: body}}
	}
	for _, raw := range r.PostForm["remove_text"] {
		if id := positiveID(raw); id != 0 {
			in.RemoveTexts = append(in.RemoveTexts, id)
		}
	}
	for _, raw := range r.PostForm["remove_image"] {
		if id := positiveID(raw); id != 0 {
			in.RemoveImages = append(in.RemoveImages, id)
		}
	}
	// A checkbox that is not ticked sends nothing: the hidden field tells
	// "switched off" from "not part of this form".
	if r.PostFormValue("keep_versions_offered") != "" {
		keep := r.PostFormValue("keep_versions") != ""
		in.KeepVersions = &keep
	}
	// The switch is only part of the form on an instance open to visitors
	// without an account. Elsewhere the stored setting is left alone.
	if s.accessMode() == authz.Public && r.PostFormValue("anonymous_download_offered") != "" {
		allowed := r.PostFormValue("anonymous_download") != ""
		in.AnonymousDownload = &allowed
	}
	return in
}

// inputOf turns a stored entry back into form input, for the edit page.
func inputOf(e entries.Entry) entries.Input {
	links := make([]string, len(e.Videos))
	for i, id := range e.Videos {
		links[i] = youtube.WatchURL(id)
	}
	in := entries.Input{
		CategoryID: e.CategoryID, Title: e.Title, Description: e.Description, Visibility: e.Visibility,
		OriginalAuthor: e.OriginalAuthor, SourceURL: e.SourceUrl, License: e.License,
		AnonymousDownload: &e.AnonymousDownload,
		KeepVersions:      &e.KeepVersions,
		Videos:            strings.Join(links, "\n"),
		Tags:              strings.Join(e.Tags, ", "),
		Form:              fields.Encode(e.Fields, e.Values),
		Publish:           e.Published(),
	}
	if len(e.Versions) > 0 {
		in.VersionLabel, in.Changelog = e.Versions[0].Label, e.Versions[0].Changelog
	}
	return in
}

// ---- Building the form -------------------------------------------------------

// categoryPath is the full name of a category: "Games / Minecraft".
func categoryPath(n *categories.Node) string {
	names := make([]string, 0, n.Depth+1)
	for _, ancestor := range n.Ancestors() {
		names = append(names, ancestor.Name)
	}
	return strings.Join(append(names, n.Name), " / ")
}

// fileableCategories lists the categories the subject may put an entry in.
func fileableCategories(tree *categories.Tree, who authz.Subject) []templates.CategoryOption {
	var options []templates.CategoryOption
	tree.Walk(func(n *categories.Node) {
		if authz.CanSee(who, n.Audience) {
			options = append(options, templates.CategoryOption{ID: n.ID, Label: categoryPath(n)})
		}
	})
	return options
}

var axisLabels = [3]string{"Width", "Height", "Depth"}

// entryFieldInputs prepares the inputs of a category's fields, filled with
// what was submitted (or stored).
func entryFieldInputs(defs []fields.Field, form url.Values, errs validation.Errors) []templates.EntryFieldInput {
	inputs := make([]templates.EntryFieldInput, 0, len(defs))
	for _, f := range defs {
		name := f.InputName()
		input := templates.EntryFieldInput{
			Name: name, Label: f.Label, Kind: string(f.Type), Unit: f.Unit, Required: f.Required,
			Value: form.Get(name), Error: errs[name],
		}
		chosen := map[string]bool{}
		for _, value := range form[name] {
			chosen[value] = true
		}
		for _, option := range f.Options {
			value := strconv.FormatInt(option.ID, 10)
			input.Options = append(input.Options, templates.EntryFieldOption{Value: value, Label: option.Label, Selected: chosen[value]})
		}
		for i, axis := range f.AxisNames() {
			input.Axes[i] = templates.EntryAxis{Name: axis, Label: axisLabels[i], Value: form.Get(axis)}
		}
		inputs = append(inputs, input)
	}
	return inputs
}

// entryFieldset returns legend and inputs for the fields of a category, or
// nothing when the category is unknown or hidden from the subject.
func (s *Server) entryFieldset(ctx context.Context, tree *categories.Tree, who authz.Subject, categoryID int64, form url.Values, errs validation.Errors) (string, []templates.EntryFieldInput, error) {
	node := tree.ByID(categoryID)
	if node == nil || !authz.CanSee(who, node.Audience) {
		return "", nil, nil
	}
	defs, err := s.fields.Effective(ctx, node)
	if err != nil {
		return "", nil, err
	}
	return node.Name + " fields", entryFieldInputs(defs, form, errs), nil
}

// formTarget is the entry a form is about: nothing for a new entry.
type formTarget struct {
	id int64
	// published says how the entry is stored at the moment.
	published bool
	files     []store.EntryFile
	images    []store.EntryImage
	// texts are the text contents of the current version.
	texts []entries.Text
	// versions are its versions, newest first; files are those of the
	// first one.
	versions []templates.EntryVersion
}

func targetOf(e entries.Entry) formTarget {
	return formTarget{id: e.ID, published: e.Published(), files: e.Files, images: e.Images, texts: e.Texts, versions: versionViews(e)}
}

// textsForm builds the text contents part of the entry form: the texts the
// entry has (with the removals a returned form asked for) and the one
// being added, if the category takes texts.
func textsForm(target formTarget, node *categories.Node, in entries.Input, errs validation.Errors) templates.EntryTextsForm {
	form := templates.EntryTextsForm{
		EntryID: target.id, Allowed: node != nil && node.TextsAllowed(), Errors: errs,
		Format: entries.FormatBlueprint,
	}
	if len(in.Texts) > 0 {
		form.Title, form.Format, form.Body = in.Texts[0].Title, in.Texts[0].Format, in.Texts[0].Body
	}
	removing := map[int64]bool{}
	for _, id := range in.RemoveTexts {
		removing[id] = true
	}
	for _, text := range target.texts {
		form.Texts = append(form.Texts, templates.EntryFormText{
			ID: text.ID, Name: text.Name(), Kind: entries.FormatName(text.Format), Size: text.Size, Remove: removing[text.ID],
		})
	}
	return form
}

// stagedUploads lists the finished uploads of one kind that a form names,
// so a form that comes back with problems keeps them.
func (s *Server) stagedUploads(r *http.Request, kind string, ids []string) []templates.EntryFormUpload {
	var staged []templates.EntryFormUpload
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		upload, err := s.uploads.Get(r.Context(), subject(r), id)
		if err != nil || !upload.Complete || upload.Kind != kind {
			continue // gone or unfinished: the form already says so
		}
		staged = append(staged, templates.EntryFormUpload{ID: upload.ID, Name: upload.Filename, Size: upload.Size})
	}
	return staged
}

// formImages lists the pictures of the entry for the edit form, with the
// choices of a form that came back: which to remove, which is the cover.
func formImages(target formTarget, in entries.Input) []templates.EntryFormImage {
	removing := map[int64]bool{}
	for _, id := range in.RemoveImages {
		removing[id] = true
	}
	list := make([]templates.EntryFormImage, 0, len(target.images))
	chosen := false
	for _, image := range target.images {
		item := templates.EntryFormImage{
			ID: image.ID, Size: image.Size, Width: image.Width, Height: image.Height,
			Thumbnail: templates.PictureOf(target.id, image.ID, int(image.Width), int(image.Height)),
			Remove:    removing[image.ID], Cover: image.ID == in.Cover,
		}
		chosen = chosen || item.Cover
		list = append(list, item)
	}
	if !chosen && len(list) > 0 {
		list[0].Cover = true // the first picture is the cover
	}
	return list
}

// pictureHint turns the rules for pictures into what the form shows.
func pictureHint(rules sizes.Rules) templates.UploadHintData {
	return templates.UploadHintData{MaxBytes: rules.MaxBytes, Types: rules.Types.String()}
}

// renderEntryForm shows the entry form for a new entry (zero target) or an
// existing one.
func (s *Server) renderEntryForm(w http.ResponseWriter, r *http.Request, status int, target formTarget, in entries.Input, errs validation.Errors) {
	s.renderEntryFormWith(w, r, status, target, in, errs, nil)
}

// renderEntryFormWith shows the entry form; on the smart import tab with
// the pasted text beside it. smart is nil unless the text was just read.
func (s *Server) renderEntryFormWith(w http.ResponseWriter, r *http.Request, status int, target formTarget, in entries.Input, errs validation.Errors, smart *smartState) {
	id, published := target.id, target.published
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	who := subject(r)
	form := templates.EntryForm{
		ID: id, Categories: fileableCategories(tree, who),
		Title: in.Title, Description: in.Description, Visibility: string(in.Visibility),
		OriginalAuthor: in.OriginalAuthor, SourceURL: in.SourceURL, License: in.License,
		Videos: in.Videos, Tags: tagField(in.Tags, errs["tags"]),
		AnonymousDownload:       in.AnonymousDownload != nil && *in.AnonymousDownload,
		OffersAnonymousDownload: s.accessMode() == authz.Public,
		Published:               published,
		Errors:                  errs,
		NotSaved:                status == http.StatusUnprocessableEntity,
		Uploads:                 s.stagedUploads(r, uploads.KindFile, in.Uploads),
		ImageUploads:            s.stagedUploads(r, uploads.KindImage, in.Images),
		ImageRules:              pictureHint(s.uploads.PictureRules()),
		VersionLabel:            in.VersionLabel,
		Changelog:               in.Changelog,
		// Older versions are kept unless the form says otherwise.
		KeepVersions: in.KeepVersions == nil || *in.KeepVersions,
		Versions:     target.versions,
	}
	if len(target.versions) > 0 {
		form.CurrentVersion = target.versions[0].Label
	}
	form.Images = formImages(target, in)
	removing := map[int64]bool{}
	for _, fileID := range in.RemoveFiles {
		removing[fileID] = true
	}
	for _, file := range target.files {
		form.Files = append(form.Files, templates.EntryFormFile{ID: file.ID, Name: file.Name, Size: file.Size, Remove: removing[file.ID]})
	}
	var chosen *categories.Node
	if node := tree.ByID(in.CategoryID); node != nil && authz.CanSee(who, node.Audience) {
		form.CategoryID, chosen = node.ID, node
	}
	form.Texts = textsForm(target, chosen, in, errs)
	if form.Upload, err = s.uploadHint(r.Context(), tree, who, form.CategoryID); err != nil {
		s.serverError(w, r, "load upload rules", err)
		return
	}
	if form.Storage, err = s.storageLine(r.Context(), who); err != nil {
		s.serverError(w, r, "load storage use", err)
		return
	}
	if form.FieldsLegend, form.Fields, err = s.entryFieldset(r.Context(), tree, who, form.CategoryID, in.Form, errs); err != nil {
		s.serverError(w, r, "load category fields", err)
		return
	}
	if id == 0 && (smart != nil || smartRequested(r)) {
		if smart == nil {
			smart = &smartState{text: r.PostFormValue("source_text")}
		}
		smart.pageURL = r.PostFormValue("page_url")
		defs, err := s.fieldsOf(r.Context(), tree, who, form.CategoryID)
		if err != nil {
			s.serverError(w, r, "load category fields", err)
			return
		}
		form.Smart = smartPanel(*smart, defs, form.Fields)
	}
	title := "New entry"
	if id != 0 {
		title = "Edit entry"
	}
	s.render(w, r, status, templates.EntryFormPage(s.pageWithFlash(w, r, title), form))
}

// refreshes reports whether the form was sent to be shown again, not to
// be saved: without JavaScript "Load fields" and "Add tag" work this way,
// and so does the Enter key, which triggers the first of them.
func refreshes(r *http.Request) bool {
	action := r.PostFormValue("action")
	return action == "fields" || action == "tags"
}

// refreshProblems are the problems worth showing on a form that was only
// refreshed: those of the tags just added. Everything else waits until
// the form is saved.
func refreshProblems(in entries.Input) validation.Errors {
	if problem := tagProblem(in.Tags); problem != "" {
		return validation.Errors{"tags": problem}
	}
	return nil
}

// ---- Create ------------------------------------------------------------------

func (s *Server) handleEntryNew(w http.ResponseWriter, r *http.Request) {
	in := entries.Input{
		CategoryID: positiveID(r.URL.Query().Get("category")),
		// Nothing becomes visible by accident: the form starts on "Private".
		Visibility: store.EntryPrivate,
		Form:       url.Values{},
	}
	s.renderEntryForm(w, r, http.StatusOK, formTarget{}, in, nil)
}

func (s *Server) handleEntryCreate(w http.ResponseWriter, r *http.Request) {
	in := s.entryInput(r)
	if refreshes(r) {
		s.renderEntryForm(w, r, http.StatusOK, formTarget{}, in, refreshProblems(in))
		return
	}
	id, err := s.entries.Create(r.Context(), subject(r), in)
	var problems validation.Errors
	switch {
	case errors.As(err, &problems):
		s.renderEntryForm(w, r, http.StatusUnprocessableEntity, formTarget{}, in, problems)
	case errors.Is(err, entries.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "create entry", err)
	default:
		s.fetchThumbnailsOf(id)
		if len(in.Images) > 0 {
			s.warmImagesOf(id)
		}
		s.redirectWithFlash(w, r, templates.EntryURL(id), savedFlash(in.Publish, false))
	}
}

// savedFlash picks the message after saving an entry.
func savedFlash(publish, wasPublished bool) string {
	switch {
	case publish && !wasPublished:
		return "entry-published"
	case publish:
		return "entry-saved"
	case wasPublished:
		return "entry-unpublished"
	}
	return "entry-draft-saved"
}

// handleEntryFields answers the category select of the entry form: it
// returns the inputs for the fields of the chosen category, keeping what
// was already typed into fields both categories share.
func (s *Server) handleEntryFields(w http.ResponseWriter, r *http.Request) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest)
		return
	}
	who, categoryID := subject(r), positiveID(r.PostFormValue("category"))
	legend, inputs, err := s.entryFieldset(r.Context(), tree, who, categoryID, r.PostForm, nil)
	if err != nil {
		s.serverError(w, r, "load category fields", err)
		return
	}
	hint, err := s.uploadHint(r.Context(), tree, who, categoryID)
	if err != nil {
		s.serverError(w, r, "load upload rules", err)
		return
	}
	// The texts the entry has stay on the form whatever the category.
	var target formTarget
	if id := positiveID(r.PostFormValue("entry_id")); id != 0 {
		if entry, err := s.entries.Get(r.Context(), who, id); err == nil && authz.CanOn(who, authz.EditEntry, entry.OwnerID) {
			target = targetOf(entry)
		}
	}
	node := tree.ByID(categoryID)
	if node != nil && !authz.CanSee(who, node.Audience) {
		node = nil
	}
	texts := textsForm(target, node, s.entryInput(r), nil)
	var smart []templates.SmartTarget
	if smartRequested(r) && positiveID(r.PostFormValue("entry_id")) == 0 {
		smart = templates.SmartTargets(inputs)
	}
	s.render(w, r, http.StatusOK, templates.EntryCategoryParts(legend, inputs, hint, texts, smart))
}

// uploadHint returns the rules for files in a category as the entry form
// shows them. A category the subject cannot see, or none, gives the rules
// of the instance, like for an upload that names no category.
func (s *Server) uploadHint(ctx context.Context, tree *categories.Tree, who authz.Subject, categoryID int64) (templates.UploadHintData, error) {
	node := tree.ByID(categoryID)
	if node != nil && !authz.CanSee(who, node.Audience) {
		node = nil
	}
	rules, err := s.uploads.Rules(ctx, node)
	if err != nil {
		return templates.UploadHintData{}, err
	}
	return templates.UploadHintData{MaxBytes: rules.MaxBytes, Types: rules.Types.String()}, nil
}

// storageLine says how much of their quota a member uses; empty when the
// role has no quota.
func (s *Server) storageLine(ctx context.Context, who authz.Subject) (string, error) {
	st, err := s.uploads.Storage(ctx, who)
	if err != nil || !st.Limited {
		return "", err
	}
	return fmt.Sprintf("Your storage: %s of %s in use.", templates.FormatBytes(st.Used), templates.FormatBytes(st.Quota)), nil
}

// ---- Read --------------------------------------------------------------------

// loadEntry resolves /e/{id} for the visitor. An entry they may not see is
// answered exactly like one that does not exist.
func (s *Server) loadEntry(w http.ResponseWriter, r *http.Request) (entries.Entry, bool) {
	entry, err := s.entries.Get(r.Context(), subject(r), positiveID(chi.URLParam(r, "id")))
	switch {
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return entries.Entry{}, false
	case err != nil:
		s.serverError(w, r, "load entry", err)
		return entries.Entry{}, false
	}
	return entry, true
}

// badgesOf are the states a card shows of a listed entry. The verified
// mark is not among them: cards show it from their own field.
func badgesOf(item entries.Summary) templates.EntryBadges {
	return templates.EntryBadges{
		Draft: item.Status != store.EntryPublished, Visibility: string(item.Visibility), Hidden: item.Hidden,
	}
}

// rowBadges are the badges of a listed entry where no card shows the
// verified mark for them: the rows of a list.
func rowBadges(item entries.Summary) templates.EntryBadges {
	badges := badgesOf(item)
	badges.Verified = item.Verified
	return badges
}

// entrySwitches are the marks the reader may set on an entry. A switch
// is only offered where pressing it works: a draft is not verified, and
// only what the home page shows is pinned. A mark that is there can
// always be taken away.
func entrySwitches(who authz.Subject, entry entries.Entry) (verify, pin *templates.EntrySwitch) {
	if authz.Can(who, authz.VerifyEntry) && (entry.Published() || entry.Verified()) {
		verify = templates.VerifySwitch(entry.ID, entry.Verified())
	}
	shown := entry.Published() && entry.Visibility == store.EntryPublic && !entry.Hidden()
	if entry.Hidden() && !entry.Verified() {
		verify = nil
	}
	if authz.Can(who, authz.PinEntry) && (shown || entry.Pinned()) {
		pin = templates.PinSwitch(entry.ID, entry.Pinned())
	}
	return verify, pin
}

// sourceLabel shortens a web address to its host for display.
func sourceLabel(link string) string {
	if u, err := url.Parse(link); err == nil && u.Host != "" {
		return strings.TrimPrefix(u.Host, "www.")
	}
	return link
}

// entryDetails are the facts below the description. Who verified the
// entry is told with their role to members only: visitors do not learn
// who runs the archive (as on profiles).
func entryDetails(e entries.Entry, who authz.Subject) []templates.EntryDetail {
	var details []templates.EntryDetail
	for _, f := range e.Fields {
		if value, ok := e.Values[f.ID]; ok {
			details = append(details, templates.EntryDetail{Label: f.Label, Value: fields.Format(f, value)})
		}
	}
	if e.OriginalAuthor != "" {
		details = append(details, templates.EntryDetail{Label: "Original author", Value: e.OriginalAuthor})
	}
	if e.SourceUrl != "" {
		details = append(details, templates.EntryDetail{Label: "Source", Value: sourceLabel(e.SourceUrl), URL: e.SourceUrl})
	}
	if e.License != "" {
		details = append(details, templates.EntryDetail{Label: "License", Value: e.License})
	}
	if e.Verifier != nil {
		by := e.Verifier.Name
		if who.SignedIn() {
			by += " · " + e.Verifier.RoleName
		}
		details = append(details, templates.EntryDetail{Label: "Verified by", Value: by})
	}
	return details
}

// entryTags links each tag to what carries it in the entry's category.
func entryTags(e entries.Entry) []templates.EntryTag {
	tags := make([]templates.EntryTag, 0, len(e.Tags))
	for _, name := range e.Tags {
		query := url.Values{templates.CategoryTagParam: {name}}
		tags = append(tags, templates.EntryTag{Name: name, URL: e.Category.URL() + "?" + query.Encode()})
	}
	return tags
}

// chosenPicture reads which picture of n the gallery shows large. given
// is false for the plain address, which shows the first one; a number
// that names no picture does the same.
func chosenPicture(r *http.Request, n int) (number int, given bool) {
	raw := r.URL.Query().Get(templates.EntryPictureParam)
	if raw == "" {
		return 1, false
	}
	number, err := strconv.Atoi(raw)
	if err != nil || number < 1 || number > n {
		return 1, true
	}
	return number, true
}

// entryGallery prepares the pictures and linked videos of an entry, with
// picture number chosen shown large.
func (s *Server) entryGallery(e entries.Entry, chosen int) templates.EntryGallery {
	var gallery templates.EntryGallery
	for i, image := range e.Images {
		picture := templates.PictureOf(e.ID, image.ID, int(image.Width), int(image.Height))
		thumb := templates.GalleryThumb{
			Number: i + 1, Picture: picture, URL: templates.EntryPictureURL(e.ID, i+1), Current: i+1 == chosen,
		}
		if thumb.Current {
			gallery.Main, gallery.Number = &picture, thumb.Number
		}
		gallery.Thumbs = append(gallery.Thumbs, thumb)
	}
	for _, id := range e.Videos {
		video := templates.EntryVideo{URL: youtube.WatchURL(id)}
		if s.thumbs.Has(id) {
			video.Thumbnail = thumbnailURL(id)
		}
		gallery.Videos = append(gallery.Videos, video)
	}
	return gallery
}

// similarShown is how many entries the list beside the description holds.
const similarShown = 4

// similarEntries picks what stands beside an entry: published, public
// entries of its category or with tags in common, the closest first
// (entries.ListOptions.SimilarTo). Drafts and entries that are not
// public stay out even for those who may see them.
func (s *Server) similarEntries(ctx context.Context, who authz.Subject, e entries.Entry) ([]templates.SimilarEntry, error) {
	listing, err := s.entries.List(ctx, who, entries.ListOptions{SimilarTo: &e, State: entries.StatePublic, PerPage: similarShown})
	if err != nil {
		return nil, fmt.Errorf("similar entries: %w", err)
	}
	var similar []templates.SimilarEntry
	for _, item := range listing.Items {
		entry := templates.SimilarEntry{
			URL: templates.EntryURL(item.ID), Title: item.Title, OwnerName: item.OwnerName, Views: item.Views,
		}
		if item.Cover != nil {
			picture := templates.PictureOf(item.Cover.EntryID, item.Cover.ImageID, item.Cover.Width, item.Cover.Height)
			entry.Picture = &picture
		}
		similar = append(similar, entry)
	}
	return similar, nil
}

func (s *Server) handleEntryPage(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.loadEntry(w, r)
	if !ok {
		return
	}
	s.renderEntryPage(w, r, http.StatusOK, entry, templates.CommentForm{}, nil)
}

// renderEntryPage shows an entry. comment is the state of the form below
// the thread: empty, or what was typed together with why it was refused.
// adjust may change the collection menu the same way (nil: as it is).
func (s *Server) renderEntryPage(w http.ResponseWriter, r *http.Request, status int, entry entries.Entry, comment templates.CommentForm, adjust func(*templates.EntryKeep)) {
	who := subject(r)
	chosen, picked := chosenPicture(r, len(entry.Images))
	wholeThread := r.URL.Query().Get(templates.CommentsAllParam) == templates.CommentsAllValue
	samePage := picked || wholeThread
	if entry.Visibility != store.EntryPublic || !entry.Published() || samePage {
		// "Only with the link" also means: not through a search engine.
		// The page with another picture shown large, or with the older
		// comments unfolded, is the same page.
		noIndex(w)
	}
	similar, err := s.similarEntries(r.Context(), who, entry)
	if err != nil {
		s.serverError(w, r, "entry page", err)
		return
	}
	thread, err := s.comments.Of(r.Context(), who, entry.ID, wholeThread)
	if err != nil {
		s.serverError(w, r, "entry comments", err)
		return
	}
	favorites, err := s.favorites.Count(r.Context(), entry.ID)
	if err != nil {
		s.serverError(w, r, "entry favourites", err)
		return
	}
	keep, err := s.entryKeep(r.Context(), who, entry.ID)
	if err != nil {
		s.serverError(w, r, "entry collections", err)
		return
	}
	if keep != nil && adjust != nil {
		adjust(keep)
	}
	view := templates.EntryView{
		ID: entry.ID, Title: entry.Title, OwnerName: entry.OwnerName,
		UpdatedAt: entry.UpdatedAt, CreatedAt: entry.CreatedAt, Views: entry.Views, Downloads: entry.Downloads,
		Favorites: favorites, Keep: keep,
		Badges: templates.EntryBadges{
			Draft: !entry.Published(), Visibility: string(entry.Visibility),
			Verified: entry.Verified(), Pinned: entry.Pinned(), Hidden: entry.Hidden(),
		},
		Gallery:         s.entryGallery(entry, chosen),
		DescriptionHTML: markdown.Render(entry.Description),
		Details:         entryDetails(entry, who),
		Tags:            entryTags(entry),
		Texts:           textViews(entry),
		Versions:        versionViews(entry),
		Similar:         similar,
		Comments:        commentsView(r, entry.ID, entry.Published(), thread, comment),
		CanEdit:         authz.CanOn(who, authz.EditEntry, entry.OwnerID),
		CanDownload:     entry.CanDownload,
	}
	view.Verify, view.Pin = entrySwitches(who, entry)
	if view.Sync, err = s.entrySyncHint(r, entry); err != nil {
		s.serverError(w, r, "load sync of entry", err)
		return
	}
	if authz.CanOn(who, authz.ConfigureSync, entry.OwnerID) {
		view.SyncURL = templates.EntrySyncPath(entry.ID)
	}
	view.Hidden, view.OwnHidden = entry.Hidden(), who.SignedIn() && who.UserID == entry.OwnerID
	// A draft is out of sight anyway.
	if authz.Can(who, authz.ModerateContent) && (entry.Published() || entry.Hidden()) {
		view.Hide = templates.HideSwitch(entry.ID, entry.Hidden())
	}
	// A draft is seen by its owner and moderators only: nobody to report it.
	view.CanReport = authz.Can(who, authz.ReportContent) && who.UserID != entry.OwnerID && entry.Published()
	view.Crumbs = entryCrumbs(entry)
	if status == http.StatusOK && !samePage && s.countsAsView(r, entry) {
		// Looking at the next picture is not another visit. A counter
		// that cannot be written must not hide the page.
		if err := s.entries.CountView(r.Context(), entry.ID); err != nil {
			s.log.Error("count view", "error", err)
		}
	}
	s.render(w, r, status, templates.EntryPage(s.pageWithFlash(w, r, entry.Title), view))
}

// entryCrumbs is the path of categories that leads to an entry.
func entryCrumbs(entry entries.Entry) []templates.Crumb {
	var crumbs []templates.Crumb
	for _, node := range append(entry.Category.Ancestors(), entry.Category) {
		crumbs = append(crumbs, templates.Crumb{Name: node.Name, URL: node.URL()})
	}
	return crumbs
}

// ---- Update and delete -------------------------------------------------------

// editableEntry is loadEntry plus the check that the visitor may change it.
func (s *Server) editableEntry(w http.ResponseWriter, r *http.Request) (entries.Entry, bool) {
	entry, ok := s.loadEntry(w, r)
	if !ok || !s.allow(w, r, authz.CanOn(subject(r), authz.EditEntry, entry.OwnerID)) {
		return entries.Entry{}, false
	}
	return entry, true
}

func (s *Server) handleEntryEdit(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.editableEntry(w, r)
	if !ok {
		return
	}
	s.renderEntryForm(w, r, http.StatusOK, targetOf(entry), inputOf(entry), nil)
}

func (s *Server) handleEntryUpdate(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.editableEntry(w, r)
	if !ok {
		return
	}
	in := s.entryInput(r)
	if refreshes(r) {
		s.renderEntryForm(w, r, http.StatusOK, targetOf(entry), in, refreshProblems(in))
		return
	}
	err := s.entries.Update(r.Context(), subject(r), entry.ID, in)
	var problems validation.Errors
	switch {
	case errors.As(err, &problems):
		s.renderEntryForm(w, r, http.StatusUnprocessableEntity, targetOf(entry), in, problems)
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, entries.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "update entry", err)
	default:
		s.fetchThumbnailsOf(entry.ID)
		if len(in.Images) > 0 {
			s.warmImagesOf(entry.ID)
		}
		s.redirectWithFlash(w, r, templates.EntryURL(entry.ID), savedFlash(in.Publish, entry.Published()))
	}
}

func (s *Server) handleEntryDelete(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.loadEntry(w, r)
	if !ok || !s.allow(w, r, authz.CanOn(subject(r), authz.DeleteEntry, entry.OwnerID)) {
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		s.redirectWithFlash(w, r, templates.EntryEditURL(entry.ID), "entry-delete-unconfirmed")
		return
	}
	err := s.entries.Delete(r.Context(), subject(r), entry.ID)
	switch {
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, entries.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "delete entry", err)
	default:
		s.redirectWithFlash(w, r, entry.Category.URL(), "entry-deleted")
	}
}

// ---- Lists -------------------------------------------------------------------

// pageParam reads ?page=, defaulting to the first page.
func pageParam(r *http.Request) int {
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func entryRows(listing entries.Listing, who authz.Subject) []templates.EntryRow {
	rows := make([]templates.EntryRow, 0, len(listing.Items))
	for _, item := range listing.Items {
		rows = append(rows, templates.EntryRow{
			ID: item.ID, Title: item.Title, Excerpt: item.Excerpt, Snippet: snippetOf(item.Snippet),
			Category:  categoryPath(item.Category),
			OwnerName: item.OwnerName, UpdatedAt: item.UpdatedAt,
			Badges:  rowBadges(item),
			CanEdit: authz.CanOn(who, authz.EditEntry, item.OwnerID),
		})
	}
	return rows
}

func pagerOf(listing entries.Listing, baseURL string) templates.Pager {
	return templates.Pager{Page: listing.Page, Pages: listing.Pages(), Total: listing.Total, BaseURL: baseURL}
}

// ---- Video thumbnails --------------------------------------------------------

const thumbnailPrefix = "/media/youtube/"

func thumbnailURL(videoID string) string { return thumbnailPrefix + videoID + ".jpg" }

// handleThumbnail serves the stored preview picture of a linked video.
func (s *Server) handleThumbnail(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(chi.URLParam(r, "file"), ".jpg")
	if !ok || !s.thumbs.Has(id) {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// The picture of a video never changes; the visitor's browser may keep it.
	w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	http.ServeFile(w, r, s.thumbs.Path(id))
}

// thumbnailTimeout bounds one round of fetching pictures.
const thumbnailTimeout = 2 * time.Minute

// fetchThumbnailsOf fetches the pictures of an entry's videos in the
// background, so saving never waits for another server.
func (s *Server) fetchThumbnailsOf(entryID int64) {
	if !s.cfg.YouTubeThumbnails {
		return
	}
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		ctx, cancel := context.WithTimeout(context.Background(), thumbnailTimeout)
		defer cancel()
		ids, err := s.queries.ListEntryVideos(ctx, entryID)
		if err != nil {
			s.log.Error("list entry videos", "error", err)
			return
		}
		s.fetchThumbnails(ctx, ids)
	}()
}

// fetchThumbnails stores the pictures that are still missing. A video
// without a picture is shown without one; failures are only logged.
func (s *Server) fetchThumbnails(ctx context.Context, ids []string) {
	for _, id := range ids {
		if s.thumbs.Has(id) {
			continue
		}
		if err := s.thumbs.Fetch(ctx, id); err != nil {
			s.log.Warn("fetch video thumbnail", "video", id, "error", err)
		}
	}
}

// syncThumbnails is the hourly housekeeping step: it retries missing
// pictures and removes those no entry links to any more.
func (s *Server) syncThumbnails(ctx context.Context) {
	linked, err := s.entries.VideoIDs(ctx)
	if err != nil {
		s.log.Error("list linked videos", "error", err)
		return
	}
	keep := make(map[string]bool, len(linked))
	for _, id := range linked {
		keep[id] = true
	}
	stored, err := s.thumbs.Stored()
	if err != nil {
		s.log.Error("list stored thumbnails", "error", err)
		return
	}
	for _, id := range stored {
		if !keep[id] {
			if err := s.thumbs.Remove(id); err != nil {
				s.log.Error("remove unused thumbnail", "error", err)
			}
		}
	}
	if s.cfg.YouTubeThumbnails {
		s.fetchThumbnails(ctx, linked)
	}
}
