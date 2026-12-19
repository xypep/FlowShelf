package templates

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFormatNumber(t *testing.T) {
	for in, want := range map[int64]string{
		0: "0", 7: "7", 999: "999", 1000: "1,000", 5312: "5,312", 24900: "24,900", 100000: "100,000",
		1234567: "1,234,567", -1234: "-1,234", -12: "-12",
	} {
		if got := FormatNumber(in); got != want {
			t.Errorf("FormatNumber(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestStatsURL(t *testing.T) {
	if got := StatsURL(14, 14); got != "/stats" {
		t.Errorf("default period = %q, want /stats", got)
	}
	if got := StatsURL(90, 14); got != "/stats?days=90" {
		t.Errorf("90 days = %q", got)
	}
	if got := (StatsRange{Days: 7}).Label(); got != "7 days" {
		t.Errorf("label = %q", got)
	}
}

func TestStatsTiles(t *testing.T) {
	view := StatsView{
		Days: 14, Entries: 2030, NewEntries: 46, Views: 24900, Downloads: 5312,
		Favorites: 1204, NewFavorites: 31, StoredFiles: 1, StoredBytes: 3 << 30,
	}
	want := []StatsTile{
		{"Entries", "2,030", "+46 in 14 days"},
		{"Views", "24,900", "last 14 days"},
		{"Downloads", "5,312", "last 14 days"},
		{"Favorites", "1,204", "+31 in 14 days"},
		{"Storage", "3 GB", "in 1 file"},
	}
	if got := view.Tiles(); !reflect.DeepEqual(got, want) {
		t.Errorf("tiles = %+v, want %+v", got, want)
	}
	quiet := StatsView{Days: 7}.Tiles()
	if len(quiet) != 5 || quiet[0].Note != "none new in 7 days" || quiet[3].Value != "0" || quiet[3].Note != "none new in 7 days" ||
		quiet[4].Note != "nothing stored yet" || quiet[4].Value != "0 B" {
		t.Errorf("tiles of an empty instance = %+v", quiet)
	}
}

func TestStorageShareWidth(t *testing.T) {
	for percent, want := range map[float64]string{100: "100.0%", 87.5: "87.5%", 33.333: "33.3%", 0.2: "1.0%", 0: "1.0%"} {
		if got := (StorageShare{Percent: percent}).Width(); got != want {
			t.Errorf("width of %v%% = %q, want %q", percent, got, want)
		}
	}
}

// chartOf builds a chart of consecutive days starting on Dec 2.
func chartOf(views ...int64) Chart {
	var c Chart
	for i, v := range views {
		c.Days = append(c.Days, ChartDay{Date: time.Date(2026, 12, 2+i, 0, 0, 0, 0, time.UTC), Views: v})
	}
	return c
}

func TestChartScale(t *testing.T) {
	for peak, want := range map[int64][]int64{
		0:     {2, 1, 0},
		1:     {2, 1, 0},
		2:     {2, 1, 0},
		3:     {3, 2, 1, 0},
		4:     {4, 3, 2, 1, 0},
		5:     {6, 4, 2, 0},
		7:     {8, 6, 4, 2, 0},
		9:     {10, 5, 0},
		10:    {10, 5, 0},
		34:    {40, 30, 20, 10, 0},
		1234:  {1500, 1000, 500, 0},
		2580:  {3000, 2000, 1000, 0},
		3100:  {4000, 3000, 2000, 1000, 0},
		4001:  {6000, 4000, 2000, 0},
		99999: {100000, 50000, 0},
	} {
		var got []int64
		lines := chartOf(1, peak, 0).Lines()
		for _, line := range lines {
			got = append(got, line.Value)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("peak %d: lines at %v, want %v", peak, got, want)
			continue
		}
		// The top line runs along the upper edge, zero along the lower one.
		if lines[0].Y != "0" || lines[len(lines)-1].Y != coord(ChartHeight) {
			t.Errorf("peak %d: lines run from %s to %s", peak, lines[0].Y, lines[len(lines)-1].Y)
		}
	}
	if got := (ChartLine{Value: 3000}).Label(); got != "3k" {
		t.Errorf("label of 3000 = %q, want 3k", got)
	}
}

func TestChartBars(t *testing.T) {
	c := chartOf(0, 1000, 2000, 1)
	bars := c.Bars()
	if len(bars) != 4 {
		t.Fatalf("%d bars, want 4", len(bars))
	}
	// Each day takes a quarter of the width over the full height.
	for i, bar := range bars {
		if bar.X != coord(float64(i)*ChartWidth/4) || bar.Width != coord(ChartWidth/4) {
			t.Errorf("day %d spans x=%s width=%s", i, bar.X, bar.Width)
		}
	}
	if bars[0].Path != "" {
		t.Errorf("a day without views draws %q", bars[0].Path)
	}
	// 2000 of 2000 fills the height: the bar starts on the base line and
	// its rounded top reaches the upper edge.
	full := bars[2].Path
	if !strings.HasPrefix(full, "M364 270 V4 Q364 0 368 0 H532 Q536 0 536 4 V270 Z") {
		t.Errorf("full bar = %q", full)
	}
	// Half the value, half the height.
	if !strings.HasPrefix(bars[1].Path, "M184 270 V139 Q184 135 188 135 ") {
		t.Errorf("half bar = %q", bars[1].Path)
	}
	// A single view stays visible; its corners cannot be rounder than it is high.
	if !strings.HasPrefix(bars[3].Path, "M544 270 V270 Q544 268 546 268 ") {
		t.Errorf("smallest bar = %q", bars[3].Path)
	}
	wantTips := []string{"Dec 2: 0 views", "Dec 3: 1,000 views", "Dec 4: 2,000 views", "Dec 5: 1 view"}
	for i, bar := range bars {
		if bar.Tip != wantTips[i] {
			t.Errorf("tip %d = %q, want %q", i, bar.Tip, wantTips[i])
		}
	}
	// Ninety days still leave a gap between the bars.
	long := make([]int64, 90)
	for i := range long {
		long[i] = 5
	}
	if path := chartOf(long...).Bars()[0].Path; !strings.HasPrefix(path, "M1 270 ") || !strings.Contains(path, " H4 ") {
		t.Errorf("first of ninety bars = %q", path)
	}
	if got := (Chart{}).Bars(); got != nil {
		t.Errorf("chart without days has bars: %v", got)
	}
}

func TestChartWords(t *testing.T) {
	c := chartOf(1240, 1410, 2580, 1730, 12)
	if got := c.Period(); got != "Dec 2 – Dec 6" {
		t.Errorf("period = %q", got)
	}
	if got := c.DayLabels(); !reflect.DeepEqual(got, []string{"Dec 2", "Dec 4", "Dec 6"}) {
		t.Errorf("day labels = %v", got)
	}
	if got, want := c.Summary(), "Views per day from Dec 2 to Dec 6, between 12 and 2,580, most on Dec 4"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if c.Empty() {
		t.Error("chart with views counts as empty")
	}
	none := chartOf(0, 0, 0)
	if !none.Empty() || none.Summary() != "Views per day from Dec 2 to Dec 4: none" {
		t.Errorf("empty chart: empty=%v, summary=%q", none.Empty(), none.Summary())
	}
	if got := c.Days[0].ISO(); got != "2026-12-02" {
		t.Errorf("ISO = %q", got)
	}
	if got := c.ViewBox(); got != "0 0 720 270" {
		t.Errorf("view box = %q", got)
	}
}

func TestGeneralSettingsWords(t *testing.T) {
	private := GeneralSettings{Registration: "invite+approval"}
	if private.AccessName() != "Private" || !strings.HasPrefix(private.AccessSummary(), "Only signed-in members") {
		t.Errorf("private: %q, %q", private.AccessName(), private.AccessSummary())
	}
	public := GeneralSettings{Public: true}
	if public.AccessName() != "Public" || !strings.HasPrefix(public.AccessSummary(), "Anyone can browse") {
		t.Errorf("public: %q, %q", public.AccessName(), public.AccessSummary())
	}
	for mode, want := range map[string]string{
		"invite": "Invite link", "approval": "Admin approval", "invite+approval": "Invite link and admin approval", "closed": "Closed",
	} {
		if got := (GeneralSettings{Registration: mode}).RegistrationName(); got != want {
			t.Errorf("registration %q = %q, want %q", mode, got, want)
		}
	}
	for pending, want := range map[int]string{0: "Nobody is waiting", 1: "1 account is waiting", 12: "12 accounts are waiting"} {
		if got := (GeneralSettings{Pending: pending}).PendingText(); got != want {
			t.Errorf("%d pending = %q, want %q", pending, got, want)
		}
	}
	if got := (GeneralSettings{}).TypesText(); got != "Every type" {
		t.Errorf("no types = %q", got)
	}
	if got := (GeneralSettings{UploadTypes: "zip, png"}).TypesText(); got != "zip, png" {
		t.Errorf("types = %q", got)
	}
}
