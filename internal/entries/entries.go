// Package entries holds the rules for the things the archive stores: who may
// create, see, change and delete an entry, and what a valid entry looks like.
//
// Every operation takes the acting subject. The decisions themselves live in
// package authz; this package applies them, so no caller can forget to.
package entries

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/tags"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/internal/youtube"
)

// Limits for what people may enter.
const (
	TitleMaxLen       = 120
	DescriptionMaxLen = 20_000
	AuthorMaxLen      = 100
	SourceMaxLen      = 500
	LicenseMaxLen     = 80
	MaxVideos         = 5
)

// Errors returned by the service. An entry the subject may not see is
// reported as ErrNotFound, so its existence is not revealed.
var (
	ErrNotFound  = errors.New("entry not found")
	ErrForbidden = errors.New("not allowed to do this with the entry")
	// ErrSignInRequired means a visitor without an account asked for the
	// files of an entry they can see, but whose owner did not allow
	// downloads without an account.
	ErrSignInRequired = errors.New("downloading from this entry needs an account")
)

// Entry is one entry with everything its page shows.
type Entry struct {
	store.Entry
	OwnerName string
	Category  *categories.Node
	// Fields are the fields of the entry's category (own and inherited),
	// Values what the entry stores for them.
	Fields []fields.Field
	Values fields.Values
	Tags   []string
	// Videos are YouTube video IDs in the order entered.
	Videos []string
	// Versions are the versions of the entry with their files, newest
	// first. Files are the files of the current version in the order they
	// were added.
	Versions []Version
	Files    []store.EntryFile
	// Texts are the text contents of the current version, each with the
	// start of its body (Preview).
	Texts []Text
	// Images are the pictures of the entry; the first one is its cover.
	Images []store.EntryImage
	// CanDownload says whether the subject the entry was loaded for may
	// download its files.
	CanDownload bool
	// Verifier is who set the verified mark; nil for an entry without the
	// mark, or when that account no longer exists.
	Verifier *Verifier
}

// Hidden reports whether a moderator has taken the entry out of sight.
func (e Entry) Hidden() bool { return e.HiddenAt != nil }

// Pinned reports whether an admin put the entry on top of the home page.
func (e Entry) Pinned() bool { return e.PinnedAt != nil }

// Verified reports whether a moderator has confirmed the entry.
func (e Entry) Verified() bool { return e.VerifiedAt != nil }

// Published reports whether the entry has left the draft state.
func (e Entry) Published() bool { return e.Status == store.EntryPublished }

// facts is what the viewing rule needs to know.
func facts(e store.Entry) authz.EntryFacts {
	return authz.EntryFacts{
		OwnerID: e.OwnerID, Visibility: e.Visibility, Published: e.Status == store.EntryPublished,
		Hidden: e.HiddenAt != nil, AnonymousDownload: e.AnonymousDownload,
	}
}

// Input is a filled-in entry form.
type Input struct {
	CategoryID     int64
	Title          string
	Description    string
	Visibility     store.EntryVisibility
	OriginalAuthor string
	SourceURL      string
	License        string
	// AnonymousDownload lets visitors without an account download the
	// files. nil keeps the stored setting (off for a new entry).
	AnonymousDownload *bool
	// Videos are YouTube links, one per line.
	Videos string
	// Tags is the raw tag input ("redstone, iron farm").
	Tags string
	// Uploads are IDs of finished uploads to attach as files; they must
	// belong to the acting member. RemoveFiles are IDs of files to drop.
	// Both change the current version of the entry (see AddVersion for a
	// new one).
	Uploads     []string
	RemoveFiles []int64
	// VersionLabel names the current version ("v2.3"). Empty keeps the
	// name, or numbers a version that does not exist yet. Changelog says
	// what changed in it.
	VersionLabel string
	Changelog    string
	// KeepVersions says whether the entry keeps its older versions. Off
	// removes them with this save. nil keeps the stored setting (on for a
	// new entry).
	KeepVersions *bool
	// Images are IDs of finished picture uploads to show on the entry,
	// RemoveImages IDs of pictures to drop. Cover names a picture of the
	// entry that becomes its first one (0 keeps the order).
	Images       []string
	RemoveImages []int64
	Cover        int64
	// Texts are text contents to add to the current version (empty bodies
	// are skipped), RemoveTexts IDs of texts of the current version to drop.
	Texts       []TextInput
	RemoveTexts []int64
	// Form carries the inputs of the category's fields (see fields.Parse).
	Form url.Values
	// Publish saves the entry as published; otherwise it is a draft, which
	// may be incomplete.
	Publish bool
}

// Service creates, changes and reads entries.
type Service struct {
	db  *sql.DB
	q   *store.Queries
	now func() time.Time
	// fileRules resolves the upload rules of a category (see LimitFiles).
	fileRules FileRules
}

// FileRules tells which rules apply to files in a category.
type FileRules func(ctx context.Context, q *store.Queries, node *categories.Node) (limits.Rules, error)

// LimitFiles makes the service check attached files against the rules of
// the entry's category (uploads.Service.RulesIn). Without it files are only
// limited in number.
func (s *Service) LimitFiles(rules FileRules) { s.fileRules = rules }

// NewService returns a Service working on conn.
func NewService(conn *sql.DB) *Service {
	return &Service{db: conn, q: store.New(conn), now: time.Now}
}

// Create files a new entry owned by the subject and returns its ID.
func (s *Service) Create(ctx context.Context, subject authz.Subject, in Input) (int64, error) {
	if !authz.Can(subject, authz.CreateEntry) {
		return 0, ErrForbidden
	}
	var id int64
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		node := tree.ByID(in.CategoryID)
		if node != nil && !authz.CanFileIn(subject, node.Audience) {
			node = nil // a hidden category is treated like a missing one
		}
		checked, err := s.validate(ctx, q, subject, nil, node, in)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		params := store.CreateEntryParams{
			CategoryID: node.ID, OwnerID: subject.UserID,
			Title: checked.title, Description: checked.description,
			Visibility: checked.visibility, Status: status(in.Publish),
			OriginalAuthor: checked.author, SourceUrl: checked.source, License: checked.license,
			AnonymousDownload: in.AnonymousDownload != nil && *in.AnonymousDownload,
			KeepVersions:      checked.version.keepOlder,
			Now:               now,
		}
		if in.Publish {
			params.PublishedAt = &now
		}
		entry, err := q.CreateEntry(ctx, params)
		if err != nil {
			return fmt.Errorf("create entry: %w", err)
		}
		id = entry.ID
		if err := saveParts(ctx, q, id, checked, now); err != nil {
			return err
		}
		return indexEntry(ctx, tx, q, id)
	})
	return id, err
}

// Update replaces the content of an entry.
func (s *Service) Update(ctx context.Context, subject authz.Subject, id int64, in Input) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		current, err := visible(ctx, q, tree, subject, id)
		if err != nil {
			return err
		}
		if !authz.CanOn(subject, authz.EditEntry, current.OwnerID) {
			return ErrForbidden
		}
		node := tree.ByID(in.CategoryID)
		if node != nil && !authz.CanSee(subject, node.Audience) {
			node = nil
		}
		checked, err := s.validate(ctx, q, subject, &current, node, in)
		if err != nil {
			return err
		}
		before, err := contentsOf(ctx, q, id)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		params := store.UpdateEntryParams{
			ID: id, CategoryID: node.ID,
			Title: checked.title, Description: checked.description,
			Visibility: checked.visibility, Status: status(in.Publish),
			OriginalAuthor: checked.author, SourceUrl: checked.source, License: checked.license,
			AnonymousDownload: current.AnonymousDownload,
			KeepVersions:      checked.version.keepOlder,
			Now:               now,
			// The first publication date stays, even through a spell as draft.
			PublishedAt: current.PublishedAt,
		}
		if in.AnonymousDownload != nil {
			params.AnonymousDownload = *in.AnonymousDownload
		}
		if in.Publish && params.PublishedAt == nil {
			params.PublishedAt = &now
		}
		if err := q.UpdateEntry(ctx, params); err != nil {
			return fmt.Errorf("update entry: %w", err)
		}
		if err := saveParts(ctx, q, id, checked, now); err != nil {
			return err
		}
		if err := dropStaleMark(ctx, q, subject, current, before, !in.Publish); err != nil {
			return err
		}
		if err := dropLostPin(ctx, q, current, featurable(status(in.Publish), checked.visibility)); err != nil {
			return err
		}
		return indexEntry(ctx, tx, q, id)
	})
}

// Delete removes an entry with its field values, tags, video links, files
// and pictures.
func (s *Service) Delete(ctx context.Context, subject authz.Subject, id int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		current, err := visible(ctx, q, tree, subject, id)
		if err != nil {
			return err
		}
		if !authz.CanOn(subject, authz.DeleteEntry, current.OwnerID) {
			return ErrForbidden
		}
		if _, err := q.DeleteEntry(ctx, id); err != nil {
			return fmt.Errorf("delete entry: %w", err)
		}
		if _, err := q.DeleteUnusedTags(ctx); err != nil {
			return fmt.Errorf("remove unused tags: %w", err)
		}
		return nil
	})
}

// Get returns an entry the subject may see, with all its parts.
func (s *Service) Get(ctx context.Context, subject authz.Subject, id int64) (Entry, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return Entry{}, err
	}
	row, err := visible(ctx, s.q, tree, subject, id)
	if err != nil {
		return Entry{}, err
	}
	entry := Entry{Entry: row, Category: tree.ByID(row.CategoryID)}
	entry.CanDownload = authz.CanDownloadFrom(subject, facts(row), entry.Category.Audience)
	owner, err := s.q.GetUser(ctx, row.OwnerID)
	if err != nil {
		return Entry{}, fmt.Errorf("load entry owner: %w", err)
	}
	entry.OwnerName = owner.Username
	if entry.Verifier, err = verifierOf(ctx, s.q, row); err != nil {
		return Entry{}, err
	}
	if entry.Fields, err = fields.EffectiveIn(ctx, s.q, entry.Category); err != nil {
		return Entry{}, err
	}
	if entry.Values, err = fields.Load(ctx, s.q, id, entry.Fields); err != nil {
		return Entry{}, err
	}
	if entry.Tags, err = tags.OfEntry(ctx, s.q, id); err != nil {
		return Entry{}, err
	}
	if entry.Videos, err = s.q.ListEntryVideos(ctx, id); err != nil {
		return Entry{}, fmt.Errorf("list entry videos: %w", err)
	}
	if entry.Versions, err = loadVersions(ctx, s.q, id); err != nil {
		return Entry{}, err
	}
	if len(entry.Versions) > 0 {
		entry.Files = entry.Versions[0].Files
		entry.Texts = entry.Versions[0].Texts
		if err := addPreviews(ctx, s.q, entry.Versions[0].ID, entry.Texts); err != nil {
			return Entry{}, err
		}
	}
	if entry.Images, err = s.q.ListEntryImages(ctx, id); err != nil {
		return Entry{}, fmt.Errorf("list entry pictures: %w", err)
	}
	return entry, nil
}

// Visible returns the entry itself, without its parts, when the subject
// may see it. Features around an entry (comments, favourites) use it to
// apply the viewing rule without loading what only the page needs.
func (s *Service) Visible(ctx context.Context, subject authz.Subject, id int64) (store.Entry, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return store.Entry{}, err
	}
	return visible(ctx, s.q, tree, subject, id)
}

// VideoIDs lists every video any entry links to.
func (s *Service) VideoIDs(ctx context.Context) ([]string, error) {
	ids, err := s.q.ListVideoIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list videos: %w", err)
	}
	return ids, nil
}

// visible loads an entry and applies the viewing rule.
func visible(ctx context.Context, q *store.Queries, tree *categories.Tree, subject authz.Subject, id int64) (store.Entry, error) {
	row, err := q.GetEntry(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Entry{}, ErrNotFound
	}
	if err != nil {
		return store.Entry{}, fmt.Errorf("load entry: %w", err)
	}
	node := tree.ByID(row.CategoryID)
	if node == nil || !authz.CanViewEntry(subject, facts(row), node.Audience) {
		return store.Entry{}, ErrNotFound
	}
	return row, nil
}

func status(publish bool) store.EntryStatus {
	if publish {
		return store.EntryPublished
	}
	return store.EntryDraft
}

// checked is an Input that passed validation.
type checked struct {
	title, description      string
	visibility              store.EntryVisibility
	author, source, license string
	fields                  []fields.Field
	values                  fields.Values
	tags                    []string
	videos                  []string
	version                 versionChange
	files                   fileChanges
	images                  imageChanges
	texts                   textChanges
}

// validate cleans the input and reports every problem at once, keyed by
// form control name. node is the target category, nil when it does not
// exist or is not available to the subject.
func (s *Service) validate(ctx context.Context, q *store.Queries, subject authz.Subject, current *store.Entry, node *categories.Node, in Input) (checked, error) {
	errs := validation.Errors{}
	out := checked{
		title:       collapse(in.Title),
		description: cleanText(in.Description),
		visibility:  in.Visibility,
		author:      collapse(in.OriginalAuthor),
		source:      strings.TrimSpace(in.SourceURL),
		license:     collapse(in.License),
	}
	switch {
	case out.title == "":
		errs.Add("title", "Enter a title.")
	case utf8.RuneCountInString(out.title) > TitleMaxLen:
		errs.Add("title", fmt.Sprintf("Use at most %d characters.", TitleMaxLen))
	}
	if utf8.RuneCountInString(out.description) > DescriptionMaxLen {
		errs.Add("description", fmt.Sprintf("Use at most %d characters.", DescriptionMaxLen))
	}
	switch out.visibility {
	case store.EntryPublic, store.EntryUnlisted, store.EntryPrivate:
	default:
		errs.Add("visibility", "Choose who can see the entry.")
	}
	if utf8.RuneCountInString(out.author) > AuthorMaxLen {
		errs.Add("original_author", fmt.Sprintf("Use at most %d characters.", AuthorMaxLen))
	}
	if utf8.RuneCountInString(out.license) > LicenseMaxLen {
		errs.Add("license", fmt.Sprintf("Use at most %d characters.", LicenseMaxLen))
	}
	if out.source != "" && !validWebLink(out.source) {
		errs.Add("source_url", "Enter a web address that starts with https:// or http://.")
	}

	var err error
	if out.tags, err = tags.Parse(in.Tags); err != nil {
		mergeErrors(errs, err)
	}
	out.videos = parseVideos(in.Videos, errs)
	var versions []store.EntryVersion
	if current != nil {
		if versions, err = q.ListEntryVersions(ctx, current.ID); err != nil {
			return out, fmt.Errorf("list entry versions: %w", err)
		}
	}
	out.version = checkVersion(current, versions, in, errs)
	place, err := s.filePlace(ctx, q, subject, current, node)
	if err != nil {
		return out, err
	}
	place.versionID, place.keepsOlder = out.version.id, out.version.keepOlder
	if out.files, err = checkFiles(ctx, q, subject, place, in, errs); err != nil {
		return out, err
	}
	if out.images, err = checkImages(ctx, q, subject, place, in, errs); err != nil {
		return out, err
	}
	if err := checkOwnerQuota(ctx, q, subject, place, out.files, out.images, errs); err != nil {
		return out, err
	}
	// Without a category that is the problem to report, not the texts.
	if out.texts, err = checkTexts(ctx, q, node, out.version.id, in, node == nil, errs); err != nil {
		return out, err
	}

	if node == nil {
		errs.Add("category", "Choose a category.")
		return out, errs
	}
	if out.fields, err = fields.EffectiveIn(ctx, q, node); err != nil {
		return out, err
	}
	var fieldErrs validation.Errors
	out.values, fieldErrs = fields.Parse(out.fields, in.Form, in.Publish)
	for name, message := range fieldErrs {
		errs.Add(name, message)
	}
	return out, errs.OrNil()
}

// mergeErrors copies field messages out of a validation error.
func mergeErrors(into validation.Errors, err error) {
	var problems validation.Errors
	if errors.As(err, &problems) {
		for name, message := range problems {
			into.Add(name, message)
		}
	}
}

// parseVideos reads YouTube links separated by line breaks or spaces.
func parseVideos(input string, errs validation.Errors) []string {
	var ids []string
	seen := map[string]bool{}
	for _, link := range strings.Fields(input) {
		id, ok := youtube.ParseID(link)
		if !ok {
			errs.Add("videos", "Use links to YouTube videos, one per line.")
			return nil
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > MaxVideos {
		errs.Add("videos", fmt.Sprintf("Add at most %d videos.", MaxVideos))
		return nil
	}
	return ids
}

func validWebLink(link string) bool {
	if utf8.RuneCountInString(link) > SourceMaxLen || strings.ContainsFunc(link, unicode.IsSpace) {
		return false
	}
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

// saveParts stores what hangs off the entry row.
func saveParts(ctx context.Context, q *store.Queries, id int64, c checked, now int64) error {
	if err := fields.Save(ctx, q, id, c.fields, c.values); err != nil {
		return err
	}
	if err := saveVersion(ctx, q, id, c.version, c.files, c.texts, now); err != nil {
		return err
	}
	if err := saveImages(ctx, q, id, c.images, now); err != nil {
		return err
	}
	if err := tags.Set(ctx, q, id, c.tags); err != nil {
		return err
	}
	if err := q.DeleteEntryVideos(ctx, id); err != nil {
		return fmt.Errorf("clear entry videos: %w", err)
	}
	for position, video := range c.videos {
		err := q.AddEntryVideo(ctx, store.AddEntryVideoParams{EntryID: id, Position: int64(position), VideoID: video})
		if err != nil {
			return fmt.Errorf("store entry video: %w", err)
		}
	}
	return nil
}

// collapse trims a single-line text and removes control characters.
func collapse(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// cleanText normalises line endings of a multi-line text and drops control
// characters other than line breaks and tabs.
func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
