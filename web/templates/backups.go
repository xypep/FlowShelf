package templates

import (
	"strconv"
	"strings"
	"time"
)

// BackupsAdminPath is the settings page of the automatic backups; a POST
// to it makes a backup now.
const BackupsAdminPath = "/settings/backups"

// BackupsAdmin is the state of the backups page.
type BackupsAdmin struct {
	// Interval is the time between automatic backups; 0 when they are off.
	Interval time.Duration
	Keep     int
	// Next is when the next automatic backup is due (zero when off).
	Next time.Time
	// Folder is where the backups are on the server.
	Folder  string
	Backups []BackupRow
	Now     time.Time
}

// BackupRow is one backup in the list.
type BackupRow struct {
	Name      string
	CreatedAt time.Time
	Reason    string
	Entries   int
	Files     int
	FileBytes int64
	// DatabaseBytes is the size of the database copy, the only part a
	// backup holds itself.
	DatabaseBytes int64
}

// summary says in one sentence how backups run.
func (d BackupsAdmin) summary() string {
	if d.Interval <= 0 {
		return "Automatic backups are off. Set backup_interval in the config file to turn them on."
	}
	return "A backup is made " + EveryText(d.Interval) + ". The newest " + plural(d.Keep, "backup is", "backups are") +
		" kept, the ones made here by hand included."
}

// NextText is when the next automatic backup is due.
func (d BackupsAdmin) NextText() string {
	if d.Interval <= 0 || d.Next.IsZero() {
		return "–"
	}
	if !d.Next.After(d.Now) {
		return "Due now"
	}
	return FormatDateTime(d.Next.Unix())
}

// LastText is when the newest backup was made.
func (d BackupsAdmin) LastText() string {
	if len(d.Backups) == 0 {
		return "None yet"
	}
	return RelativeTime(d.Backups[0].CreatedAt.Unix(), d.Now)
}

// RestoreCommand is the command that restores a backup in the container.
func (d BackupsAdmin) RestoreCommand() string {
	name := "<name>"
	if len(d.Backups) > 0 {
		name = d.Backups[0].Name
	}
	return "docker compose run --rm flowshelf restore-backup " + name
}

// RestoreSteps are the commands of a restore with Docker Compose, one per line.
func (d BackupsAdmin) RestoreSteps() string {
	return "docker compose stop flowshelf\n" + d.RestoreCommand() + "\ndocker compose start flowshelf"
}

// EveryText says how often something happens: "every day", "every 6 hours".
func EveryText(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		days := int(d / (24 * time.Hour))
		if days == 1 {
			return "every day"
		}
		if days%7 == 0 {
			return "every " + plural(days/7, "week", "weeks")
		}
		return "every " + plural(days, "day", "days")
	case d%time.Hour == 0:
		return "every " + plural(int(d/time.Hour), "hour", "hours")
	case d%time.Minute == 0:
		return "every " + plural(int(d/time.Minute), "minute", "minutes")
	default:
		return "every " + strings.TrimSuffix(d.String(), "0s")
	}
}

// ReasonText names why a backup was made.
func (b BackupRow) ReasonText() string {
	switch b.Reason {
	case "scheduled":
		return "Automatic"
	case "manual":
		return "By hand"
	case "before restore":
		return "Before a restore"
	}
	return b.Reason
}

// ContentText sums up what the backup holds.
func (b BackupRow) ContentText() string {
	return plural(b.Entries, "entry", "entries") + ", " + plural(b.Files, "file", "files") +
		" (" + FormatBytes(b.FileBytes) + ")"
}

// IDLabel labels the row's name for screen readers.
func (b BackupRow) IDLabel() string {
	return "Backup " + b.Name + ", " + strconv.Itoa(b.Entries) + " entries"
}
