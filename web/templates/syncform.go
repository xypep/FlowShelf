package templates

import (
	"strconv"
	"time"

	"github.com/a-h/templ"
)

// SyncNewPath is the "From repository" tab of the new-entry page.
const SyncNewPath = NewEntryPath + "/repository"

// EntrySyncPath is the page with the sync settings of an entry.
func EntrySyncPath(id int64) string { return EntryURL(id) + "/sync" }

// EntrySyncCheckPath and EntrySyncStopPath receive "check now" and "stop
// syncing".
func EntrySyncCheckPath(id int64) string { return EntrySyncPath(id) + "/check" }
func EntrySyncStopPath(id int64) string  { return EntrySyncPath(id) + "/stop" }

// Sync states as the pages name them.
const (
	SyncOff     = "off"
	SyncPending = "pending"
	SyncOK      = "ok"
	SyncFound   = "found"
	SyncFailed  = "failed"
	SyncPaused  = "paused"
)

// SyncLabel names a sync state in a few words.
func SyncLabel(state string) string {
	switch state {
	case SyncPending:
		return "Waiting"
	case SyncOK:
		return "Up to date"
	case SyncFound:
		return "Update found"
	case SyncFailed:
		return "Failed"
	case SyncPaused:
		return "Paused"
	}
	return "Off"
}

// SyncForm is the data of the sync settings: for a new entry made from a
// repository (EntryID 0) or for an entry that exists.
type SyncForm struct {
	EntryID    int64
	EntryTitle string
	// Categories and CategoryID are only asked for a new entry.
	Categories []CategoryOption
	CategoryID int64

	Sources   []Option
	SourceID  string
	Repo      string
	Mode      string // "releases" or "files"
	Path, Ref string
	Intervals []Option
	Interval  string
	// HasToken says a token is stored; ClearToken that the box to remove
	// it was ticked.
	HasToken   bool
	ClearToken bool

	Errors   map[string]string
	NotSaved bool
	// State is how the sync is doing; nil while the entry is not synced.
	State *SyncState
	// Paused says sync is switched off for the whole instance.
	Paused bool
}

// SyncState is the outcome of the checks of one entry.
type SyncState struct {
	// Failed says the last check did not work; State may still read
	// "paused" then, because the switch outranks it.
	Failed bool
	// State is one of the Sync constants.
	State   string
	Message string
	// CheckedAt, ChangedAt and NextAt are 0 when there is no such time.
	CheckedAt, ChangedAt, NextAt int64
}

// SyncModes are the two things an entry can follow.
var syncModes = []struct{ Value, Label, Hint string }{
	{"releases", "Releases", "The files attached to the latest release. Each new release becomes a version."},
	{"files", "Files", "One file, or the files directly in a folder, on a branch. Each change becomes a version."},
}

func (f SyncForm) action() templ.SafeURL {
	if f.EntryID == 0 {
		return templ.SafeURL(SyncNewPath)
	}
	return templ.SafeURL(EntrySyncPath(f.EntryID))
}

func (f SyncForm) submitLabel() string {
	switch {
	case f.EntryID == 0:
		return "Create draft from repository"
	case f.State == nil:
		return "Start syncing"
	}
	return "Save sync settings"
}

func (f SyncForm) tokenLabel() string {
	if f.HasToken {
		return "Replace access token"
	}
	return "Access token"
}

func (f SyncForm) tokenHint() string {
	if f.HasToken {
		return "A token is stored. Leave this empty to keep it. It is kept encrypted and never shown again."
	}
	return "Only for private repositories. A read-only token is enough. It is kept encrypted and never shown again."
}

// when says a time of the sync state in words.
func (s SyncState) when(unix int64, never string) string {
	if unix == 0 {
		return never
	}
	return RelativeTime(unix, time.Now())
}

func (s SyncState) nextText(paused bool) string {
	switch {
	case paused:
		return "When sync is resumed"
	case s.NextAt == 0:
		return "–"
	case s.NextAt <= time.Now().Unix():
		return "Any moment now"
	}
	return FormatDateTime(s.NextAt)
}

func optionSelected(value, current string) bool { return value == current }

func categoryValue(id int64) string { return strconv.FormatInt(id, 10) }
