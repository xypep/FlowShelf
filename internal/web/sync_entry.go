package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/reposync"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// intervalLabels names the intervals on offer.
var intervalLabels = map[time.Duration]string{
	time.Hour:          "Every hour",
	6 * time.Hour:      "Every 6 hours",
	24 * time.Hour:     "Once a day",
	7 * 24 * time.Hour: "Once a week",
}

func intervalValue(d time.Duration) string { return strconv.FormatInt(int64(d/time.Second), 10) }

// syncConfig reads the sync controls of a submitted form.
func syncConfig(r *http.Request) reposync.Config {
	seconds, _ := strconv.ParseInt(r.PostFormValue("interval"), 10, 64)
	return reposync.Config{
		SourceID:   positiveID(r.PostFormValue("source")),
		Repo:       r.PostFormValue("repo"),
		Mode:       reposync.Mode(r.PostFormValue("mode")),
		Path:       r.PostFormValue("path"),
		Ref:        r.PostFormValue("ref"),
		Interval:   time.Duration(seconds) * time.Second,
		Token:      r.PostFormValue("token"),
		ClearToken: r.PostFormValue("clear_token") == "1",
	}
}

// syncForm prepares the sync controls filled with a Config. The token is
// never put back into the page.
func (s *Server) syncForm(r *http.Request, c reposync.Config, errs validation.Errors) (templates.SyncForm, error) {
	ctx := r.Context()
	form := templates.SyncForm{
		SourceID: strconv.FormatInt(c.SourceID, 10), Repo: c.Repo, Mode: string(c.Mode), Path: c.Path, Ref: c.Ref,
		Interval: intervalValue(c.Interval), ClearToken: c.ClearToken, Errors: errs, NotSaved: len(errs) > 0,
	}
	sources, err := s.sync.Sources(ctx)
	if err != nil {
		return form, err
	}
	for _, source := range sources {
		form.Sources = append(form.Sources, templates.Option{Value: strconv.FormatInt(source.ID, 10), Label: source.Name})
	}
	for _, interval := range reposync.Intervals {
		form.Intervals = append(form.Intervals, templates.Option{Value: intervalValue(interval), Label: intervalLabels[interval]})
	}
	on, err := s.sync.Enabled(ctx)
	if err != nil {
		return form, err
	}
	form.Paused = !on
	return form, nil
}

// freshSync is what the sync form starts with.
func freshSync() reposync.Config {
	return reposync.Config{SourceID: 1, Mode: reposync.Releases, Interval: reposync.DefaultInterval}
}

// mayStartSync reports whether the member may make entries from
// repositories at all.
func mayStartSync(who authz.Subject) bool {
	return authz.Can(who, authz.CreateEntry) && authz.CanOn(who, authz.ConfigureSync, who.UserID)
}

func (s *Server) renderSyncNew(w http.ResponseWriter, r *http.Request, status int, categoryID int64, c reposync.Config, errs validation.Errors) {
	form, err := s.syncForm(r, c, errs)
	if err != nil {
		s.serverError(w, r, "load sync form", err)
		return
	}
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	who := subject(r)
	form.Categories = fileableCategories(tree, who)
	if node := tree.ByID(categoryID); node != nil && authz.CanSee(who, node.Audience) {
		form.CategoryID = node.ID
	}
	s.render(w, r, status, templates.SyncNewPage(s.pageWithFlash(w, r, "New entry from a repository"), form))
}

func (s *Server) handleSyncNew(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, mayStartSync(subject(r))) {
		return
	}
	s.renderSyncNew(w, r, http.StatusOK, positiveID(r.URL.Query().Get("category")), freshSync(), nil)
}

// clipTo cuts text to at most max characters.
func clipTo(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

// handleSyncCreate makes a private draft from what the host says about
// the repository and sets up its sync; the files follow in the background.
func (s *Server) handleSyncCreate(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	if !s.allow(w, r, mayStartSync(who)) {
		return
	}
	ctx := r.Context()
	c := syncConfig(r)
	categoryID := positiveID(r.PostFormValue("category"))
	problems := validation.Errors{}
	tree, err := s.categories.Tree(ctx)
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	if node := tree.ByID(categoryID); node == nil || !authz.CanSee(who, node.Audience) {
		problems.Add("category", "Choose a category.")
	}
	checked, err := s.sync.Check(ctx, who, c)
	var syncProblems validation.Errors
	switch {
	case errors.As(err, &syncProblems):
		for field, message := range syncProblems {
			problems.Add(field, message)
		}
	case errors.Is(err, reposync.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
		return
	case err != nil:
		s.serverError(w, r, "check repository", err)
		return
	}
	if len(problems) > 0 {
		s.renderSyncNew(w, r, http.StatusUnprocessableEntity, categoryID, c, problems)
		return
	}
	info := checked.Info
	title := info.Name
	if title == "" {
		title = checked.Config.Repo
	}
	// A repository that needs a token is private: the draft does not link
	// to it unless its owner writes the link in.
	source := sourceLink(info.URL)
	if strings.TrimSpace(c.Token) != "" {
		source = ""
	}
	id, err := s.entries.Create(ctx, who, entries.Input{
		CategoryID: categoryID, Title: clipTo(title, entries.TitleMaxLen),
		Description:    clipTo(info.Description, entries.DescriptionMaxLen),
		OriginalAuthor: clipTo(info.Owner, entries.AuthorMaxLen),
		SourceURL:      source,
		License:        clipTo(info.License, entries.LicenseMaxLen),
		// Nothing becomes visible by accident: a draft, and private.
		Visibility: store.EntryPrivate, Form: url.Values{},
	})
	switch {
	case errors.As(err, &syncProblems):
		// What the host said did not fit; the category is the only thing
		// the member chose here.
		problems.Add("category", "The draft could not be created in this category. Choose another one, or upload the files yourself.")
		s.renderSyncNew(w, r, http.StatusUnprocessableEntity, categoryID, c, problems)
		return
	case errors.Is(err, entries.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
		return
	case err != nil:
		s.serverError(w, r, "create entry from repository", err)
		return
	}
	if err := s.sync.Save(ctx, who, id, checked); err != nil {
		s.serverError(w, r, "save sync of new entry", err)
		return
	}
	s.log.Info("entry created from repository", "entry", id, "source", checked.Source.ID, "by", who.UserID)
	s.nudgeSync()
	s.redirectWithFlash(w, r, templates.EntryURL(id), "sync-draft-created")
}

// sourceLink keeps the address of the repository only if the entry form
// would take it.
func sourceLink(link string) string {
	if utf8.RuneCountInString(link) > entries.SourceMaxLen {
		return ""
	}
	if u, err := url.Parse(link); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return link
}

// syncableEntry loads the entry of the request for somebody who may set
// up its sync; otherwise it answers and returns false.
func (s *Server) syncableEntry(w http.ResponseWriter, r *http.Request) (entries.Entry, bool) {
	entry, ok := s.loadEntry(w, r)
	if !ok {
		return entries.Entry{}, false
	}
	if !s.allow(w, r, authz.CanOn(subject(r), authz.ConfigureSync, entry.OwnerID)) {
		return entries.Entry{}, false
	}
	return entry, true
}

// syncStateName is the state of a sync as the pages name it.
func syncStateName(status reposync.Status, paused bool) string {
	if paused {
		return templates.SyncPaused
	}
	return string(status)
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// renderEntrySync shows the sync page of an entry. typed is the rejected
// form, nil to show what is stored.
func (s *Server) renderEntrySync(w http.ResponseWriter, r *http.Request, status int, entry entries.Entry, typed *reposync.Config, errs validation.Errors) {
	state, synced, err := s.sync.Of(r.Context(), entry.ID)
	if err != nil {
		s.serverError(w, r, "load sync", err)
		return
	}
	c := freshSync()
	if synced {
		c = reposync.Config{SourceID: state.Source.ID, Repo: state.Repo, Mode: state.Mode, Path: state.Path, Ref: state.Ref, Interval: state.Interval}
	}
	if typed != nil {
		c = *typed
	}
	form, err := s.syncForm(r, c, errs)
	if err != nil {
		s.serverError(w, r, "load sync form", err)
		return
	}
	form.EntryID, form.EntryTitle = entry.ID, entry.Title
	if synced {
		form.HasToken = state.HasToken
		form.State = &templates.SyncState{
			State: syncStateName(state.Status, form.Paused), Failed: state.Status == reposync.Failed, Message: state.Message,
			CheckedAt: unixOrZero(state.CheckedAt), ChangedAt: unixOrZero(state.ChangedAt), NextAt: unixOrZero(state.NextAt),
		}
	}
	s.render(w, r, status, templates.EntrySyncPage(s.pageWithFlash(w, r, "Sync settings"), form))
}

func (s *Server) handleEntrySync(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.syncableEntry(w, r)
	if !ok {
		return
	}
	s.renderEntrySync(w, r, http.StatusOK, entry, nil, nil)
}

// syncRefused answers for the errors the sync service has in common.
func (s *Server) syncRefused(w http.ResponseWriter, r *http.Request, what string, err error) {
	switch {
	case errors.Is(err, reposync.ErrNotFound), errors.Is(err, reposync.ErrNotConfigured):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, reposync.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	default:
		s.serverError(w, r, what, err)
	}
}

func (s *Server) handleEntrySyncSave(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.syncableEntry(w, r)
	if !ok {
		return
	}
	c := syncConfig(r)
	_, err := s.sync.Configure(r.Context(), subject(r), entry.ID, c)
	var problems validation.Errors
	if errors.As(err, &problems) {
		s.renderEntrySync(w, r, http.StatusUnprocessableEntity, entry, &c, problems)
		return
	}
	if err != nil {
		s.syncRefused(w, r, "save sync", err)
		return
	}
	s.log.Info("sync of entry saved", "entry", entry.ID, "by", subject(r).UserID)
	s.nudgeSync()
	s.redirectWithFlash(w, r, templates.EntrySyncPath(entry.ID), "sync-saved")
}

func (s *Server) handleEntrySyncCheck(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.syncableEntry(w, r)
	if !ok {
		return
	}
	if err := s.sync.CheckNow(r.Context(), subject(r), entry.ID); err != nil {
		s.syncRefused(w, r, "request sync check", err)
		return
	}
	flash := "sync-check-requested"
	if on, err := s.sync.Enabled(r.Context()); err == nil && !on {
		flash = "sync-check-paused"
	}
	s.nudgeSync()
	s.redirectWithFlash(w, r, templates.EntrySyncPath(entry.ID), flash)
}

func (s *Server) handleEntrySyncStop(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.syncableEntry(w, r)
	if !ok {
		return
	}
	if err := s.sync.Remove(r.Context(), subject(r), entry.ID); err != nil {
		s.syncRefused(w, r, "stop sync", err)
		return
	}
	s.log.Info("sync of entry stopped", "entry", entry.ID, "by", subject(r).UserID)
	s.redirectWithFlash(w, r, templates.EntryURL(entry.ID), "sync-stopped")
}

// entrySyncHint is the line about the repository on the page of an entry;
// nil when the entry is not synced. Who may not set up the sync does not
// learn the name of a repository that needs a token: it is private.
func (s *Server) entrySyncHint(r *http.Request, entry entries.Entry) (*templates.EntrySync, error) {
	state, synced, err := s.sync.Of(r.Context(), entry.ID)
	if err != nil || !synced {
		return nil, err
	}
	on, err := s.sync.Enabled(r.Context())
	if err != nil {
		return nil, err
	}
	canConfigure := authz.CanOn(subject(r), authz.ConfigureSync, entry.OwnerID)
	hint := &templates.EntrySync{
		Provider: state.Source.Name, Repository: state.Repo, CheckedAt: unixOrZero(state.CheckedAt), Paused: !on,
	}
	if state.HasToken && !canConfigure {
		hint.Repository = "private repository"
	}
	if canConfigure {
		hint.SettingsURL = templates.EntrySyncPath(entry.ID)
		if state.Status == reposync.Failed {
			hint.Problem = state.Message
		}
	}
	return hint, nil
}
