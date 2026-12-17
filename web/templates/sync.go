package templates

import "strconv"

// SyncAdminPath is the settings page for repository sync.
const SyncAdminPath = "/settings/sync"

// SyncSwitchPath receives the instance-wide switch.
const SyncSwitchPath = SyncAdminPath + "/switch"

// SyncSourcesPath receives a new source.
const SyncSourcesPath = SyncAdminPath + "/sources"

// SyncSourceRemovePath receives the removal of a source.
func SyncSourceRemovePath(id int64) string {
	return SyncSourcesPath + "/" + strconv.FormatInt(id, 10) + "/delete"
}

// SyncAdmin is the data of the sync settings page.
type SyncAdmin struct {
	// Enabled says repositories are checked at all.
	Enabled bool
	// Entries counts the synced entries, Failed those whose last check
	// did not work.
	Entries, Failed int
	Sources         []SyncSourceRow
	// Kinds are the kinds of services a source can be.
	Kinds []Option
	// NewKind, NewName and NewAddress are what was typed into a rejected
	// "add source" form; Errors its problems by control.
	NewKind, NewName, NewAddress string
	Errors                       map[string]string
}

// SyncSourceRow is one service members can sync from.
type SyncSourceRow struct {
	ID      int64
	Name    string
	Kind    string
	Address string
	// Entries counts the entries that sync from it.
	Entries int
}

// Option is one choice of a dropdown.
type Option struct {
	Value, Label string
}

// EntriesText says how many entries are synced.
func (d SyncAdmin) EntriesText() string {
	switch d.Entries {
	case 0:
		return "None yet"
	case 1:
		return "1 entry"
	}
	return FormatCount(int64(d.Entries)) + " entries"
}

// FailedText says how many of them need a look.
func (d SyncAdmin) FailedText() string {
	switch d.Failed {
	case 0:
		return "None"
	case 1:
		return "1 entry"
	}
	return FormatCount(int64(d.Failed)) + " entries"
}

func (d SyncAdmin) summary() string {
	if d.Enabled {
		return "Entries that follow a repository are checked for new releases and files in the background."
	}
	return "Paused: no repository is contacted. Everything stays set up and is checked again once sync is resumed."
}

func (r SyncSourceRow) entriesText() string {
	if r.Entries == 0 {
		return "–"
	}
	return FormatCount(int64(r.Entries))
}
