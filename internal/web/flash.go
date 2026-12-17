package web

import (
	"net/http"

	"github.com/xypep/flowshelf/web/templates"
)

const flashCookie = "fs_flash"

// flashMessages are the one-time messages shown after a redirect. The cookie
// only carries the key, so its content can never inject text into a page.
var flashMessages = map[string]templates.Flash{
	"user-created":                  {Kind: "success", Text: "Account created."},
	"user-approved":                 {Kind: "success", Text: "Account approved."},
	"user-rejected":                 {Kind: "success", Text: "Registration rejected and removed."},
	"user-disabled":                 {Kind: "success", Text: "Account disabled."},
	"user-enabled":                  {Kind: "success", Text: "Account enabled."},
	"role-changed":                  {Kind: "success", Text: "Role changed."},
	"role-saved":                    {Kind: "success", Text: "Role saved."},
	"invite-revoked":                {Kind: "success", Text: "Invite link revoked."},
	"last-admin":                    {Kind: "danger", Text: "This is the last active admin. Promote another admin first."},
	"not-allowed":                   {Kind: "danger", Text: "That change is not possible for this account."},
	"not-found":                     {Kind: "danger", Text: "That item no longer exists."},
	"nothing-to-roll":               {Kind: "warning", Text: "There are no entries to pick from here yet."},
	"file-types-saved":              {Kind: "success", Text: "File types saved."},
	"quotas-saved":                  {Kind: "success", Text: "Quotas saved."},
	"backup-made":                   {Kind: "success", Text: "Backup made."},
	"sync-paused":                   {Kind: "success", Text: "Sync paused. No repository is contacted."},
	"sync-resumed":                  {Kind: "success", Text: "Sync resumed. Due checks start now."},
	"sync-draft-created":            {Kind: "success", Text: "Draft created. Its files are being fetched from the repository."},
	"sync-saved":                    {Kind: "success", Text: "Sync settings saved. The repository is checked now."},
	"sync-check-requested":          {Kind: "success", Text: "Check requested. Reload in a moment to see the result."},
	"sync-check-paused":             {Kind: "warning", Text: "Sync is paused on this server. The check runs once it is resumed."},
	"sync-stopped":                  {Kind: "success", Text: "Sync stopped. The versions of the entry stay."},
	"sync-source-added":             {Kind: "success", Text: "Source added."},
	"sync-source-removed":           {Kind: "success", Text: "Source removed."},
	"sync-source-in-use":            {Kind: "danger", Text: "Entries still sync from this source. Stop their sync first."},
	"category-created":              {Kind: "success", Text: "Category created."},
	"category-imported":             {Kind: "success", Text: "Category imported with its entries."},
	"entry-imported":                {Kind: "success", Text: "Entry imported. It is in your library now."},
	"instance-restored":             {Kind: "success", Text: "Instance restored. Sign in with an account of the old instance."},
	"category-saved":                {Kind: "success", Text: "Category saved."},
	"category-deleted":              {Kind: "success", Text: "Category deleted."},
	"category-has-children":         {Kind: "danger", Text: "This category has subcategories. Move or delete them first."},
	"category-not-empty":            {Kind: "danger", Text: "This category still has entries. Move or delete them first."},
	"field-created":                 {Kind: "success", Text: "Field added."},
	"field-saved":                   {Kind: "success", Text: "Field saved."},
	"field-deleted":                 {Kind: "success", Text: "Field deleted."},
	"entry-draft-saved":             {Kind: "success", Text: "Draft saved. Only you and the moderators can see it."},
	"entry-published":               {Kind: "success", Text: "Entry published."},
	"entry-saved":                   {Kind: "success", Text: "Entry saved."},
	"entry-unpublished":             {Kind: "success", Text: "Entry moved to your drafts. It is no longer visible to others."},
	"entry-verified":                {Kind: "success", Text: "Entry marked as verified."},
	"entry-unverified":              {Kind: "success", Text: "Verified mark removed."},
	"entry-hidden":                  {Kind: "success", Text: "Entry hidden. Only its owner and the moderators can see it."},
	"entry-restored":                {Kind: "success", Text: "Entry restored."},
	"report-sent":                   {Kind: "success", Text: "Report sent. The moderators will take a look."},
	"report-duplicate":              {Kind: "success", Text: "You have already reported this. The moderators will take a look."},
	"report-too-many":               {Kind: "danger", Text: "You have many reports waiting for a moderator. Try again once some are decided."},
	"moderation-hidden":             {Kind: "success", Text: "Entry hidden. Its reports are closed."},
	"moderation-deleted":            {Kind: "success", Text: "Deleted. The reports are closed."},
	"moderation-dismissed":          {Kind: "success", Text: "Reports dismissed. Nothing was changed."},
	"moderation-stale":              {Kind: "warning", Text: "This was already decided, or the content is gone."},
	"suggestion-sent":               {Kind: "success", Text: "Suggestion sent. An admin will decide."},
	"suggestion-too-many":           {Kind: "danger", Text: "You have several suggestions waiting for a decision. Try again once some are decided."},
	"suggestion-accepted":           {Kind: "success", Text: "Suggestion accepted. The category was created."},
	"suggestion-declined":           {Kind: "success", Text: "Suggestion declined."},
	"suggestion-deleted":            {Kind: "success", Text: "Suggestion deleted."},
	"suggestion-reply-deleted":      {Kind: "success", Text: "Reply deleted."},
	"suggestion-closed":             {Kind: "warning", Text: "This suggestion was already decided."},
	"entry-pinned":                  {Kind: "success", Text: "Entry pinned to the home page."},
	"entry-unpinned":                {Kind: "success", Text: "Entry unpinned from the home page."},
	"entry-pin-not-public":          {Kind: "danger", Text: "Only published, public entries can be pinned."},
	"entry-verify-draft":            {Kind: "danger", Text: "Only published entries can be verified."},
	"entry-deleted":                 {Kind: "success", Text: "Entry deleted."},
	"version-added":                 {Kind: "success", Text: "Version added."},
	"version-deleted":               {Kind: "success", Text: "Version deleted."},
	"comment-deleted":               {Kind: "success", Text: commentDeletedText},
	"entry-delete-unconfirmed":      {Kind: "danger", Text: "Tick the box to confirm that the entry should be deleted."},
	"collection-created":            {Kind: "success", Text: "Collection created."},
	"collection-created-with-entry": {Kind: "success", Text: "Collection created with this entry in it."},
	"collection-saved":              {Kind: "success", Text: "Collection saved."},
	"collection-deleted":            {Kind: "success", Text: "Collection deleted."},
	"collection-added":              {Kind: "success", Text: "Added to the collection."},
	"collection-removed":            {Kind: "success", Text: "Removed from the collection."},
	"collection-full":               {Kind: "danger", Text: collectionFullText},
	"collection-delete-unconfirmed": {Kind: "danger", Text: "Tick the box to confirm that the collection should be deleted."},
}

// setFlash stores a message key to be shown on the next page.
func (s *Server) setFlash(w http.ResponseWriter, key string) {
	http.SetCookie(w, s.cookie(flashCookie, key, 60))
}

// takeFlash returns the pending message, if any, and clears it.
func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) *templates.Flash {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return nil
	}
	http.SetCookie(w, s.cookie(flashCookie, "", -1))
	if flash, ok := flashMessages[c.Value]; ok {
		return &flash
	}
	return nil
}
