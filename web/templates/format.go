package templates

import (
	"fmt"
	"strconv"
	"time"

	"github.com/xypep/flowshelf/internal/limits"
)

// FormatDate renders a Unix timestamp as a short calendar date.
func FormatDate(unix int64) string {
	if unix == 0 {
		return "–"
	}
	return time.Unix(unix, 0).UTC().Format("Jan 2, 2006")
}

// FormatDay renders a date as short as it stays clear: "Nov 2" within the
// year of now, "Nov 2024" before it.
func FormatDay(unix int64, now time.Time) string {
	if unix == 0 {
		return "–"
	}
	day := time.Unix(unix, 0).UTC()
	if day.Year() == now.UTC().Year() {
		return day.Format("Jan 2")
	}
	return day.Format("Jan 2006")
}

// FormatDateTime renders a Unix timestamp with time of day (UTC).
func FormatDateTime(unix int64) string {
	if unix == 0 {
		return "–"
	}
	return time.Unix(unix, 0).UTC().Format("Jan 2, 2006, 15:04 UTC")
}

// ISOTime is the machine-readable value for <time datetime="…">.
func ISOTime(unix int64) string {
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

// RelativeTime describes how long ago (or how far ahead) a moment is,
// relative to now: "just now", "2 h ago", "in 3 days".
func RelativeTime(unix int64, now time.Time) string {
	d := now.Sub(time.Unix(unix, 0))
	future := d < 0
	if future {
		d = -d
	}
	var amount string
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		amount = plural(int(d/time.Minute), "min", "min")
	case d < 24*time.Hour:
		amount = plural(int(d/time.Hour), "h", "h")
	case d < 30*24*time.Hour:
		amount = plural(int(d/(24*time.Hour)), "day", "days")
	case d < 365*24*time.Hour:
		amount = plural(int(d/(30*24*time.Hour)), "month", "months")
	default:
		amount = plural(int(d/(365*24*time.Hour)), "year", "years")
	}
	if future {
		return "in " + amount
	}
	return amount + " ago"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// FormatCount shortens large numbers: 950, 1.2k, 34k, 1.5M.
func FormatCount(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 10_000:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/1000)) + "k"
	case n < 1_000_000:
		return strconv.FormatInt(n/1000, 10) + "k"
	default:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/1_000_000)) + "M"
	}
}

// FormatBytes renders a byte size with a binary unit: 512 B, 1.4 MB, 5 GB.
func FormatBytes(n int64) string { return limits.FormatBytes(n) }

func trimZero(s string) string {
	if len(s) > 2 && s[len(s)-2:] == ".0" {
		return s[:len(s)-2]
	}
	return s
}

func emailOrDash(email string) string {
	if email == "" {
		return "–"
	}
	return email
}

func noteOrDash(note string) string {
	if note == "" {
		return "–"
	}
	return note
}

// pluralWord picks the word that goes with a number shown separately.
func pluralWord(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
