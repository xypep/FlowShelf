package templates

import (
	"testing"
	"time"
)

func TestRelativeTime(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cases := map[time.Duration]string{
		-10 * time.Second:          "just now",
		-5 * time.Minute:           "5 min ago",
		-1 * time.Hour:             "1 h ago",
		-26 * time.Hour:            "1 day ago",
		-3 * 24 * time.Hour:        "3 days ago",
		-70 * 24 * time.Hour:       "2 months ago",
		-800 * 24 * time.Hour:      "2 years ago",
		7*24*time.Hour + time.Hour: "in 7 days",
		90 * time.Minute:           "in 1 h",
	}
	for offset, want := range cases {
		if got := RelativeTime(now.Add(offset).Unix(), now); got != want {
			t.Errorf("RelativeTime(%v) = %q, want %q", offset, got, want)
		}
	}
}

func TestFormatCount(t *testing.T) {
	cases := map[int64]string{0: "0", 999: "999", 1000: "1k", 1250: "1.2k", 9999: "10k", 34_500: "34k", 1_500_000: "1.5M", 2_000_000: "2M"}
	for n, want := range cases {
		if got := FormatCount(n); got != want {
			t.Errorf("FormatCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 512: "512 B", 1024: "1 KB", 1536: "1.5 KB", 5 << 30: "5 GB", 150 << 20: "150 MB", 1 << 40: "1 TB"}
	for n, want := range cases {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestFormatDate(t *testing.T) {
	ts := time.Date(2026, 12, 16, 9, 5, 0, 0, time.UTC).Unix()
	if got := FormatDate(ts); got != "Dec 16, 2026" {
		t.Errorf("FormatDate = %q", got)
	}
	if got := FormatDateTime(ts); got != "Dec 16, 2026, 09:05 UTC" {
		t.Errorf("FormatDateTime = %q", got)
	}
	if FormatDate(0) != "–" {
		t.Error("zero timestamp should render as a dash")
	}
}
