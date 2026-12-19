package templates

import (
	"fmt"
	"strconv"
)

// Addresses of exports and imports.
const (
	// EntryImportPath is the "From ZIP" tab of the new-entry page.
	EntryImportPath    = NewEntryPath + "/zip"
	CategoryImportPath = "/settings/categories/import"
	InstanceExportPath = "/settings/export"
	SetupRestorePath   = "/setup/restore"
)

// EntryExportURL is the address of an entry's export in the native format.
func EntryExportURL(id int64) string { return EntryURL(id) + "/export" }

// CategoryExportURL is the address of a category's export.
func CategoryExportURL(id int64) string {
	return "/settings/categories/" + strconv.FormatInt(id, 10) + "/export"
}

// VersionZipURL is the address of all files of a version as one ZIP.
func VersionZipURL(entryID, versionID int64) string {
	return fmt.Sprintf("%s/versions/%d/zip", EntryURL(entryID), versionID)
}

// EntryImportForm is the state of the "From ZIP" tab.
type EntryImportForm struct {
	Categories []CategoryOption
	CategoryID int64
	// MaxBytes is the largest file the form takes.
	MaxBytes int64
	Errors   map[string]string
}

// ImportResult reports an import that has notes, or one that failed.
type ImportResult struct {
	Heading string
	Lead    string
	// Problem is set when nothing was imported.
	Problem string
	Notes   []string
	// Primary and Back are the ways on.
	Primary, PrimaryURL string
	Back, BackURL       string
}

// ImportHint says how large an import may be.
func ImportHint(maxBytes int64) string {
	return "A ZIP file exported from FlowShelf, up to " + FormatBytes(maxBytes) + "."
}
