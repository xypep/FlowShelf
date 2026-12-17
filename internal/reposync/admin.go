package reposync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/repohost"
	"github.com/xypep/flowshelf/internal/validation"
)

// enabledKey is the setting that holds the switch once an admin flipped it.
const enabledKey = "sync.enabled"

// Limits of the list of sources.
const (
	SourceNameMaxLen = 40
	MaxSources       = 20
)

// Form controls of the "add source" form.
const (
	KindField    = "kind"
	NameField    = "name"
	AddressField = "address"
)

// ErrSourceInUse means entries still sync from the source.
var ErrSourceInUse = errors.New("reposync: entries still sync from this source")

// Enabled reports whether repositories are checked at all: what an admin
// chose in the settings, or else what the config file says.
func (s *Service) Enabled(ctx context.Context) (bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, enabledKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return s.enabled, nil
	}
	if err != nil {
		return false, fmt.Errorf("load sync switch: %w", err)
	}
	return value == "1", nil
}

// SetEnabled flips the switch for the whole instance. While it is off no
// repository is asked; what is configured stays and is checked again once
// it is back on.
func (s *Service) SetEnabled(ctx context.Context, subject authz.Subject, on bool) error {
	if !authz.Can(subject, authz.ManageSettings) {
		return ErrForbidden
	}
	value := "0"
	if on {
		value = "1"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		enabledKey, value, s.now().Unix())
	if err != nil {
		return fmt.Errorf("save sync switch: %w", err)
	}
	return nil
}

// SourceUse is a source with how many entries sync from it.
type SourceUse struct {
	Source
	Entries int
}

// Overview is the sync of the instance at a glance.
type Overview struct {
	Enabled bool
	Sources []SourceUse
	// Entries counts the synced entries, Failed those whose last check
	// did not work.
	Entries, Failed int
}

// Overview returns what the settings page shows.
func (s *Service) Overview(ctx context.Context, subject authz.Subject) (Overview, error) {
	if !authz.Can(subject, authz.ManageSettings) {
		return Overview{}, ErrForbidden
	}
	var o Overview
	var err error
	if o.Enabled, err = s.Enabled(ctx); err != nil {
		return Overview{}, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT h.id, h.kind, h.name, h.base_url, COUNT(s.entry_id), COALESCE(SUM(s.status = 'failed'), 0)
		FROM sync_hosts h LEFT JOIN entry_sync s ON s.host_id = h.id
		GROUP BY h.id ORDER BY h.id <> 1, h.name COLLATE NOCASE`)
	if err != nil {
		return Overview{}, fmt.Errorf("list sync sources: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var use SourceUse
		var failed int
		if err := rows.Scan(&use.ID, &use.Kind, &use.Name, &use.BaseURL, &use.Entries, &failed); err != nil {
			return Overview{}, fmt.Errorf("read sync source: %w", err)
		}
		o.Sources = append(o.Sources, use)
		o.Entries += use.Entries
		o.Failed += failed
	}
	return o, rows.Err()
}

// AddSource adds a service members can sync from. Problems come back as
// validation.Errors.
func (s *Service) AddSource(ctx context.Context, subject authz.Subject, kind repohost.Kind, name, address string) (Source, error) {
	if !authz.Can(subject, authz.ManageSettings) {
		return Source{}, ErrForbidden
	}
	errs := validation.Errors{}
	source := Source{Kind: kind, Name: strings.Join(strings.Fields(name), " ")}
	if !kind.Valid() {
		errs.Add(KindField, "Choose what kind of service this is.")
	}
	switch n := utf8.RuneCountInString(source.Name); {
	case n == 0:
		errs.Add(NameField, "Give the source a name, for example Codeberg.")
	case n > SourceNameMaxLen:
		errs.Add(NameField, fmt.Sprintf("Use at most %d characters.", SourceNameMaxLen))
	}
	var err error
	if source.BaseURL, err = repohost.CleanBaseURL(address); err != nil {
		errs.Add(AddressField, "Enter the address of the service, for example https://codeberg.org.")
	}
	if len(errs) > 0 {
		return Source{}, errs
	}
	var count, sameName, sameAddress int
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(name = ?1 COLLATE NOCASE), 0), COALESCE(SUM(base_url = ?2 COLLATE NOCASE), 0) FROM sync_hosts`,
		source.Name, source.BaseURL).Scan(&count, &sameName, &sameAddress)
	if err != nil {
		return Source{}, fmt.Errorf("check sync sources: %w", err)
	}
	switch {
	case sameAddress > 0:
		errs.Add(AddressField, "This service is already in the list.")
	case sameName > 0:
		errs.Add(NameField, "Another source already has this name.")
	case count >= MaxSources:
		errs.Add(NameField, fmt.Sprintf("The list holds at most %d sources. Remove one first.", MaxSources))
	}
	if len(errs) > 0 {
		return Source{}, errs
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO sync_hosts (kind, name, base_url, created_at) VALUES (?, ?, ?, ?)`,
		source.Kind, source.Name, source.BaseURL, s.now().Unix())
	if err != nil {
		return Source{}, fmt.Errorf("add sync source: %w", err)
	}
	source.ID, _ = res.LastInsertId()
	return source, nil
}

// RemoveSource takes a service off the list. A source entries still sync
// from stays (ErrSourceInUse): their sync would lose its host.
func (s *Service) RemoveSource(ctx context.Context, subject authz.Subject, id int64) error {
	if !authz.Can(subject, authz.ManageSettings) {
		return ErrForbidden
	}
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM sync_hosts WHERE id = ?1 AND NOT EXISTS (SELECT 1 FROM entry_sync WHERE host_id = ?1)`, id)
	if err != nil {
		return fmt.Errorf("remove sync source: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	if _, ok, err := s.source(ctx, id); err != nil || !ok {
		return err // gone already: nothing to do
	}
	return ErrSourceInUse
}
