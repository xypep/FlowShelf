// Package web contains the HTTP layer: routing, middleware and page handlers.
// Handlers stay thin; business rules live in the service packages.
package web

import (
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/a-h/templ"
	"github.com/andybalholm/brotli"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/xypep/flowshelf/internal/auth"
	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/backup"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/collections"
	"github.com/xypep/flowshelf/internal/comments"
	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/favorites"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/images"
	"github.com/xypep/flowshelf/internal/registration"
	"github.com/xypep/flowshelf/internal/reports"
	"github.com/xypep/flowshelf/internal/reposync"
	"github.com/xypep/flowshelf/internal/stats"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/suggestions"
	"github.com/xypep/flowshelf/internal/tags"
	"github.com/xypep/flowshelf/internal/transfer"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/urlimport"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/internal/version"
	"github.com/xypep/flowshelf/internal/visits"
	"github.com/xypep/flowshelf/internal/youtube"
	"github.com/xypep/flowshelf/migrations"
	"github.com/xypep/flowshelf/web/static"
	"github.com/xypep/flowshelf/web/templates"
)

// Server wires configuration, database and handlers together.
type Server struct {
	cfg          config.Config
	db           *sql.DB
	queries      *store.Queries
	users        *users.Service
	sessions     *auth.Sessions
	registration *registration.Service
	categories   *categories.Service
	fields       *fields.Service
	tags         *tags.Service
	entries      *entries.Service
	stats        *stats.Service
	comments     *comments.Service
	reports      *reports.Service
	suggestions  *suggestions.Service
	favorites    *favorites.Service
	collections  *collections.Service
	sync         *reposync.Service
	transfer     *transfer.Service
	instance     *transfer.Instance
	backups      *backup.Service
	pages        *urlimport.Fetcher
	files        *storage.Store
	uploads      *uploads.Service
	images       *images.Service
	thumbs       *youtube.Thumbnails
	limits       *limits
	views        *visits.Recent
	log          *slog.Logger

	// syncNudge wakes the sync scheduler before its next tick.
	syncNudge chan struct{}

	setupDone atomic.Bool // true once the first admin exists
	// background counts running background jobs, so tests can wait for them.
	background sync.WaitGroup
}

// New creates a Server. logger may be nil to discard logs (useful in tests).
func New(cfg config.Config, conn *sql.DB, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	userService := users.NewService(conn)
	categoryService := categories.NewService(conn)
	// A move must not make a field name appear twice along one branch.
	categoryService.OnMove(fields.CheckMove)
	files := storage.New(cfg.DataDir, conn)
	thumbnailSource := ""
	if cfg.YouTubeThumbnails {
		thumbnailSource = youtube.DefaultSource
	}
	entryService := entries.NewService(conn)
	uploadService := uploads.NewService(conn, files, cfg.UploadMaxBytes)
	// Files attached to an entry must fit the rules of its category.
	entryService.LimitFiles(uploadService.RulesIn)
	// Previews are a cache below the data directory: losing it costs time.
	imageService := images.New(filepath.Join(cfg.DataDir, "cache", "images"))
	uploadService.AcceptPictures(imageService)
	commentService := comments.NewService(conn, entryService)
	fieldService := fields.NewService(conn)
	instance := transfer.NewInstance(conn, files, migrations.FS)
	return &Server{
		cfg:          cfg,
		db:           conn,
		queries:      store.New(conn),
		users:        userService,
		sessions:     auth.NewSessions(conn, cfg.SessionTTL),
		registration: registration.NewService(conn, userService, cfg.Registration),
		categories:   categoryService,
		fields:       fieldService,
		tags:         tags.NewService(conn),
		entries:      entryService,
		stats:        stats.NewService(conn),
		comments:     commentService,
		reports:      reports.NewService(conn, entryService, commentService),
		suggestions:  suggestions.NewService(conn, categoryService),
		favorites:    favorites.NewService(conn, entryService),
		collections:  collections.NewService(conn, entryService),
		sync: reposync.NewService(conn, entryService, uploadService, files, reposync.Options{
			UserAgent: "FlowShelf/" + version.Version, Secret: []byte(cfg.SecretKey), Enabled: cfg.SyncEnabled,
		}),
		transfer:  transfer.NewService(conn, entryService, categoryService, fieldService, uploadService, files),
		instance:  instance,
		backups:   backup.New(cfg.DataDir, conn, files, instance, cfg.BackupKeep, cfg.BackupInterval),
		pages:     urlimport.New(urlimport.Options{UserAgent: "FlowShelf/" + version.Version + " (link import)"}),
		syncNudge: make(chan struct{}, 1),
		files:     files,
		uploads:   uploadService,
		images:    imageService,
		thumbs:    youtube.NewThumbnails(filepath.Join(cfg.DataDir, "cache", "youtube"), thumbnailSource),
		limits:    newLimits(),
		views:     visits.NewRecent(viewWindow, viewMemory),
		log:       logger,
	}
}

// compressibleTypes are the response types worth compressing. Downloads are
// deliberately absent: they are streamed as-is so Range requests keep working.
var compressibleTypes = []string{
	"text/html", "text/css", "text/plain", "text/javascript", "application/javascript",
	"application/json", "image/svg+xml",
}

func newCompressor() *middleware.Compressor {
	compressor := middleware.NewCompressor(5, compressibleTypes...)
	compressor.SetEncoder("br", func(w io.Writer, level int) io.Writer {
		return brotli.NewWriterLevel(w, level)
	})
	return compressor
}

// Handler returns the root HTTP handler with all routes and middleware.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.recoverer)
	r.Use(s.requestLogger)
	r.Use(s.securityHeaders)
	r.Use(limitBody(maxFormBytes, s.cfg.UploadMaxBytes+maxFormBytes))
	r.Use(s.csrfProtect)
	r.Use(s.loadSession)
	r.Use(s.setupGate)
	r.Use(s.accessGate)

	r.NotFound(s.handleNotFound)
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		s.renderError(w, r, http.StatusMethodNotAllowed)
	})

	r.Get("/healthz", s.handleHealthz)
	// Downloads stay outside the compressed group: files are sent as they
	// are, so that requests for parts of them (Range) work.
	r.Get(templates.EntryFileRoute, s.handleDownload)
	r.Head(templates.EntryFileRoute, s.handleDownload)
	// Archives are made while they are sent; like files they stay out of
	// the compressed group.
	r.Get("/e/{id}/export", s.handleEntryExport)
	r.Get("/e/{id}/versions/{version}/zip", s.handleVersionZip)
	r.With(s.requirePermission(authz.ManageCategories)).Get("/settings/categories/{id}/export", s.handleCategoryExport)
	r.With(s.requirePermission(authz.ManageSettings), s.rateLimit(s.limits.loginAccount, s.keyByVisitor)).
		Post(templates.InstanceExportPath, s.handleInstanceExport)

	r.Group(func(r chi.Router) {
		r.Use(newCompressor().Handler)
		r.Handle(static.Prefix+"*", static.Handler())
		// Text contents are small: compressed like pages.
		r.Get(templates.EntryTextRoute, s.handleText)

		r.Get("/setup", s.handleSetupForm)
		r.Post("/setup", s.handleSetupSubmit)
		r.Post(templates.SetupRestorePath, s.handleSetupRestore)
		r.Get("/login", s.handleLoginForm)
		r.Post("/login", s.handleLoginSubmit)
		r.Post(templates.LogoutPath, s.handleLogout)
		r.With(s.requireLogin).Post(templates.ThemePath, s.handleThemeChange)
		r.Get("/register", s.handleRegisterForm)
		r.With(s.rateLimit(s.limits.register, s.keyByIP)).Post("/register", s.handleRegisterSubmit)
		r.Get("/invite/{token}", s.handleInviteForm)
		r.Get(templates.HomePath, s.handleHome)
		r.Get(templates.RandomPath, s.handleRandom)
		r.Get("/c/*", s.handleCategoryPage)

		r.Get("/e/{id}", s.handleEntryPage)
		r.Get("/e/{id}/images/{image}/{file}", s.handleEntryImage)
		r.Get("/e/{id}/edit", s.handleEntryEdit)
		r.Post("/e/{id}", s.handleEntryUpdate)
		r.Post("/e/{id}/delete", s.handleEntryDelete)
		r.Get("/e/{id}/versions/new", s.handleVersionNew)
		r.Post("/e/{id}/versions", s.handleVersionCreate)
		r.Post("/e/{id}/versions/{version}/delete", s.handleVersionDelete)
		// Sync settings: the handlers check the right on the entry.
		r.Get("/e/{id}/sync", s.handleEntrySync)
		r.With(s.rateLimit(s.limits.sync, s.keyByVisitor)).Post("/e/{id}/sync", s.handleEntrySyncSave)
		r.With(s.rateLimit(s.limits.sync, s.keyByVisitor)).Post("/e/{id}/sync/check", s.handleEntrySyncCheck)
		r.Post("/e/{id}/sync/stop", s.handleEntrySyncStop)
		r.Get("/e/{id}/comments/{comment}", s.handleCommentShow)
		// Writing takes an account: a visitor is turned away before
		// anything is looked up. What a member may do with which comment
		// is decided by the comments service.
		r.Group(func(r chi.Router) {
			r.Use(s.requireLogin)
			writes := s.rateLimit(s.limits.comments, s.keyByVisitor)
			r.With(writes).Post("/e/{id}/comments", s.handleCommentCreate)
			r.Get("/e/{id}/comments/{comment}/edit", s.handleCommentEdit)
			r.With(writes).Post("/e/{id}/comments/{comment}", s.handleCommentUpdate)
			r.Post("/e/{id}/comments/{comment}/delete", s.handleCommentDelete)
		})
		r.Get(thumbnailPrefix+"{file}", s.handleThumbnail)
		r.With(s.requireLogin).Get(templates.LibraryPath, s.handleLibrary)
		// Favourites and collections belong to an account. The page of
		// one collection is open to whoever may see it.
		r.Group(func(r chi.Router) {
			r.Use(s.requireLogin)
			r.Post("/e/{id}/favorite", s.handleFavoriteSet)
			r.Get(templates.FavoritesPath, s.handleFavorites)
			r.Get(templates.CollectionsPath, s.handleCollections)
			r.Get(templates.NewCollectionPath, s.handleCollectionNew)
			r.Post(templates.CollectionsPath, s.handleCollectionCreate)
			r.Get("/collections/{id}/edit", s.handleCollectionEdit)
			r.Post("/collections/{id}", s.handleCollectionUpdate)
			r.Post("/collections/{id}/delete", s.handleCollectionDelete)
			r.Post("/collections/{id}/entries", s.handleCollectionEntry)
		})
		r.Get("/collections/{id}", s.handleCollectionPage)
		r.Get("/u/{username}", s.handleProfile)
		r.Get(templates.SearchPath, s.handleSearch)

		// Everything needed to fill in an entry form.
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.CreateEntry))
			r.Get(templates.NewEntryPath, s.handleEntryNew)
			r.Get(templates.SyncNewPath, s.handleSyncNew)
			// Ways of filling the form from something else.
			r.Group(func(r chi.Router) {
				r.Use(s.requirePermission(authz.ImportEntry))
				r.Get(templates.SmartImportPath, s.handleSmartImportForm)
				r.Post(templates.SmartImportPath, s.handleSmartSuggest)
				// Fetching a page costs a request to another site: limited like sync.
				r.With(s.rateLimit(s.limits.sync, s.keyByVisitor)).Post(templates.URLImportPath, s.handleURLImport)
				r.Get(templates.EntryImportPath, s.handleEntryImportForm)
				r.With(s.rateLimit(s.limits.uploads, s.keyByVisitor)).Post(templates.EntryImportPath, s.handleEntryImport)
			})
			r.With(s.rateLimit(s.limits.sync, s.keyByVisitor)).Post(templates.SyncNewPath, s.handleSyncCreate)
			r.Post(templates.EntriesPath, s.handleEntryCreate)
			r.Post(templates.EntryFieldsPath, s.handleEntryFields)
			r.Post(templates.EntryTagsPath, s.handleEntryTags)
			r.Get(templates.TagSuggestPath, s.handleTagSuggest)
		})

		// Resumable uploads (tus). Only the owner can use an upload; the
		// service checks that for every request.
		r.Group(func(r chi.Router) {
			r.Use(s.tus)
			r.Use(s.requirePermission(authz.CreateEntry))
			r.Options(templates.UploadsPath, s.handleUploadOptions)
			r.With(s.rateLimit(s.limits.uploads, s.keyByVisitor)).Post(templates.UploadsPath, s.handleUploadCreate)
			r.Head(templates.UploadsPath+"/{id}", s.handleUploadStatus)
			r.Patch(templates.UploadsPath+"/{id}", s.handleUploadAppend)
			r.Delete(templates.UploadsPath+"/{id}", s.handleUploadCancel)
		})

		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.ReportContent))
			r.Get("/e/{id}/report", s.handleReportForm)
			// Reports land in the moderators' queue: each member has a budget.
			requests := s.rateLimit(s.limits.requests, s.keyByVisitor)
			r.With(requests).Post("/e/{id}/report", s.handleReportCreate)
			r.Get("/e/{id}/comments/{comment}/report", s.handleReportForm)
			r.With(requests).Post("/e/{id}/comments/{comment}/report", s.handleReportCreate)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.SuggestCategory))
			r.Get(templates.SuggestionsPath, s.handleSuggestions)
			// Suggestions share the budget of reports, not the one of comments.
			r.With(s.rateLimit(s.limits.requests, s.keyByVisitor)).Post(templates.SuggestionsPath, s.handleSuggestionCreate)
			r.Get(templates.SuggestionNewPath, s.handleSuggestionNew)
			r.Get("/suggestions/{id}", s.handleSuggestion)
			// A reply is a comment: both draw on the same budget.
			r.With(s.rateLimit(s.limits.comments, s.keyByVisitor)).Post("/suggestions/{id}/replies", s.handleSuggestionReply)
			r.With(s.requirePermission(authz.ModerateContent)).Post("/suggestions/{id}/replies/{reply}/delete", s.handleSuggestionReplyDelete)
			r.Group(func(r chi.Router) {
				r.Use(s.requirePermission(authz.ManageCategories))
				r.Post("/suggestions/{id}/accept", s.handleSuggestionAccept)
				r.Post("/suggestions/{id}/decline", s.handleSuggestionDecline)
				r.Post("/suggestions/{id}/delete", s.handleSuggestionDelete)
			})
		})
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.ModerateContent))
			r.Get(templates.ModerationPath, s.handleModeration)
			r.Post(templates.ModerationResolvePath, s.handleModerationResolve)
			r.Post("/e/{id}/hide", s.handleEntryHide)
		})
		r.With(s.requirePermission(authz.VerifyEntry)).Post("/e/{id}/verify", s.handleEntryVerify)
		r.With(s.requirePermission(authz.PinEntry)).Post("/e/{id}/pin", s.handleEntryPin)
		r.With(s.requirePermission(authz.ViewInstanceStat)).Get(templates.StatsPath, s.handleStats)
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.ManageUsers))
			r.Get("/settings/users", s.handleUsersAdmin)
			r.Post("/settings/users", s.handleUserCreate)
			r.Post("/settings/users/{id}/approve", s.userChange("user-approved", s.changeApprove))
			r.Post("/settings/users/{id}/reject", s.userChange("user-rejected", s.changeReject))
			r.Post("/settings/users/{id}/disable", s.userChange("user-disabled", s.changeDisable))
			r.Post("/settings/users/{id}/enable", s.userChange("user-enabled", s.changeEnable))
			r.Post("/settings/users/{id}/role", s.userChange("role-changed", s.changeRole))
		})
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.ManageSettings))
			r.Get(templates.SettingsPath, s.handleGeneralSettings)
			r.Get(templates.StorageAdminPath, s.handleStorageAdmin)
			r.Post(templates.StorageTypesPath, s.handleStorageTypes)
			r.With(s.requirePermission(authz.ManageRoles)).Post(templates.StorageQuotasPath, s.handleStorageQuotas)
			r.Get(templates.SyncAdminPath, s.handleSyncAdmin)
			r.Get(templates.InstanceExportPath, s.handleInstanceExportPage)
			r.Post(templates.SyncSwitchPath, s.handleSyncSwitch)
			r.Post(templates.SyncSourcesPath, s.handleSyncSourceAdd)
			r.Post(templates.SyncSourcesPath+"/{id}/delete", s.handleSyncSourceRemove)
		})
		r.With(s.requirePermission(authz.ManageRoles)).Post("/settings/roles/{key}", s.handleRoleUpdate)
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.ManageBackups))
			r.Get(templates.BackupsAdminPath, s.handleBackupsAdmin)
			r.With(s.rateLimit(s.limits.backups, s.keyByVisitor)).Post(templates.BackupsAdminPath, s.handleBackupNow)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.ManageCategories))
			r.Get("/settings/categories", s.handleCategoriesAdmin)
			r.Post("/settings/categories", s.handleCategoryCreate)
			r.Post(templates.CategoryImportPath, s.handleCategoryImport)
			r.Get("/settings/categories/{id}", s.handleCategoryEdit)
			r.Post("/settings/categories/{id}", s.handleCategoryUpdate)
			r.Post("/settings/categories/{id}/up", s.handleCategoryShift(-1))
			r.Post("/settings/categories/{id}/down", s.handleCategoryShift(+1))
			r.Post("/settings/categories/{id}/delete", s.handleCategoryDelete)
			r.Post("/settings/categories/{id}/fields", s.handleFieldCreate)
			r.Get("/settings/fields/{fieldID}", s.handleFieldEdit)
			r.Post("/settings/fields/{fieldID}", s.handleFieldUpdate)
			r.Post("/settings/fields/{fieldID}/up", s.handleFieldShift(-1))
			r.Post("/settings/fields/{fieldID}/down", s.handleFieldShift(+1))
			r.Post("/settings/fields/{fieldID}/delete", s.handleFieldDelete)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.requirePermission(authz.ManageInvites))
			r.Post("/settings/invites", s.handleInviteCreate)
			r.Post("/settings/invites/{id}/revoke", s.handleInviteRevoke)
		})
	})
	return r
}

// page builds the layout data shared by every page for this request.
func (s *Server) page(r *http.Request, title string) templates.Page {
	p := templates.Page{Title: title, Theme: themeFromRequest(r), CSRF: csrfToken(r)}
	// Without an account there is only something to search on a public instance.
	p.CanSearch = identity(r) != nil || s.cfg.AccessMode == config.AccessPublic
	if id := identity(r); id != nil {
		p.User = &templates.Viewer{
			ID: id.User.ID, Username: id.User.Username, RoleName: id.Role.Name,
			CanManageUsers:    authz.Can(subject(r), authz.ManageUsers),
			CanManageSettings: authz.Can(subject(r), authz.ManageSettings),
			CanViewStats:      authz.Can(subject(r), authz.ViewInstanceStat),
			CanCreateEntry:    authz.Can(subject(r), authz.CreateEntry),
			CanSync:           authz.Can(subject(r), authz.CreateEntry) && authz.CanOn(subject(r), authz.ConfigureSync, subject(r).UserID),
			CanModerate:       authz.Can(subject(r), authz.ModerateContent),
			CanSuggest:        authz.Can(subject(r), authz.SuggestCategory),
		}
		if p.User.CanModerate {
			p.User.OpenReports = s.openReports(r, subject(r))
		}
		if authz.Can(subject(r), authz.ManageCategories) {
			p.User.OpenSuggestions = s.openSuggestions(r, subject(r))
		}
	}
	return p
}

// pageWithFlash is page plus the one-time message left by a previous request.
func (s *Server) pageWithFlash(w http.ResponseWriter, r *http.Request, title string) templates.Page {
	p := s.page(r, title)
	p.Flash = s.takeFlash(w, r)
	return p
}

// redirectWithFlash redirects after a successful POST and queues a message.
func (s *Server) redirectWithFlash(w http.ResponseWriter, r *http.Request, target, flashKey string) {
	s.setFlash(w, flashKey)
	if r.Header.Get("HX-Request") == "true" {
		// A form sent by HTMX: let the browser load the target as a whole
		// page instead of swapping it into the old one.
		w.Header().Set("HX-Redirect", target)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// render writes a templ component as an HTML response.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, component templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := component.Render(r.Context(), w); err != nil {
		s.log.Error("render page", "route", routeOf(r), "error", err)
	}
}

// errorTexts holds heading and explanation for the error pages.
var errorTexts = map[int][2]string{
	http.StatusBadRequest:            {"Bad request", "The request could not be understood. Go back and try again."},
	http.StatusUnauthorized:          {"Sign in required", "Sign in to continue."},
	http.StatusForbidden:             {"Access denied", "You do not have permission to view this page."},
	http.StatusNotFound:              {"Page not found", "The page you are looking for does not exist or has been moved."},
	http.StatusMethodNotAllowed:      {"Method not allowed", "This address does not support that kind of request."},
	http.StatusRequestEntityTooLarge: {"Upload too large", "The data you sent is larger than this server accepts."},
	http.StatusTooManyRequests:       {"Too many requests", "You are doing that too often. Wait a moment and try again."},
	http.StatusInternalServerError:   {"Something went wrong", "The server ran into a problem. Try again in a moment."},
}

// errorView says what an error page shows and where its one button leads:
// to the sign-in page when that is what is missing, back to the same
// address when trying again can help, otherwise home.
func errorView(r *http.Request, status int) templates.ErrorView {
	texts, ok := errorTexts[status]
	if !ok {
		texts = [2]string{http.StatusText(status), "The request could not be completed."}
	}
	view := templates.ErrorView{
		Status: status, Heading: texts[0], Message: texts[1], ActionLabel: "Back to home", ActionURL: "/",
	}
	switch status {
	case http.StatusUnauthorized:
		view.ActionLabel, view.ActionURL = "Sign in", "/login"
	case http.StatusInternalServerError, http.StatusTooManyRequests:
		view.ActionLabel, view.ActionURL = retryTarget(r)
	}
	return view
}

// retryTarget is where "try again" leads after a failure that may pass:
// the address itself if it was only read, otherwise the page the form was
// sent from (sending a form again is the member's decision, not a link's).
func retryTarget(r *http.Request) (label, target string) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		// A path that starts with two slashes would lead to another site.
		if strings.HasPrefix(r.URL.Path, "/") && !strings.HasPrefix(r.URL.Path, "//") {
			return "Try again", (&url.URL{Path: r.URL.Path, RawQuery: r.URL.RawQuery}).String()
		}
		return "Back to home", "/"
	}
	if back := cameFrom(r); back != "/" {
		return "Go back", back
	}
	return "Back to home", "/"
}

// renderError answers with the error page for the given status code. A
// request sent by HTMX gets the message alone: the page it came from stays
// and shows it as a toast (see templates.HTMXConfig), and the address bar
// keeps the address of what is on screen.
func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int) {
	view := errorView(r, status)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Push-Url", "false")
		s.render(w, r, status, templates.ErrorToast(view))
		return
	}
	s.render(w, r, status, templates.ErrorPage(s.page(r, view.Heading), view))
}

// serverError logs an unexpected failure and shows the 500 page. The error
// text itself is never sent to the browser.
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.Error(what, "error", err)
	s.renderError(w, r, http.StatusInternalServerError)
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusNotFound)
}

// handleHealthz reports whether the process can reach its database.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.db.PingContext(r.Context()); err != nil {
		s.log.Error("health check failed", "error", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	_, _ = io.WriteString(w, "ok\n")
}

const themeCookie = "fs_theme"

// themeFromRequest reads the visitor's theme preference cookie.
func themeFromRequest(r *http.Request) string {
	if c, err := r.Cookie(themeCookie); err == nil {
		switch c.Value {
		case templates.ThemeLight, templates.ThemeDark:
			return c.Value
		}
	}
	return templates.ThemeSystem
}
