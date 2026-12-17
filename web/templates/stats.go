package templates

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// StatsPath is the statistics page of the instance.
const StatsPath = "/stats"

// StatsRangeParam selects the period of the statistics page in days.
const StatsRangeParam = "days"

// StatsURL addresses the statistics for a period; the default period has
// the plain address.
func StatsURL(days, defaultDays int) string {
	if days == defaultDays {
		return StatsPath
	}
	return StatsPath + "?" + StatsRangeParam + "=" + strconv.Itoa(days)
}

// FormatNumber writes a number in full, thousands set apart: 5,312.
func FormatNumber(n int64) string {
	digits := strconv.FormatInt(n, 10)
	sign := ""
	if n < 0 {
		sign, digits = "-", digits[1:]
	}
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return sign + b.String()
}

// StatsRange is one period on offer.
type StatsRange struct {
	Days    int
	URL     string
	Current bool
}

// Label names the period.
func (r StatsRange) Label() string { return strconv.Itoa(r.Days) + " days" }

// StorageShare is the room one top-level category takes.
type StorageShare struct {
	Name  string
	Bytes int64
	// Percent is its part of what all categories hold, 0–100.
	Percent float64
}

// Width is the length of the bar; a category that holds anything at all
// stays visible.
func (s StorageShare) Width() string {
	percent := s.Percent
	if percent < 1 {
		percent = 1
	}
	return strconv.FormatFloat(percent, 'f', 1, 64) + "%"
}

// StatsEntry is a row of the most viewed entries.
type StatsEntry struct {
	Title     string
	URL       string
	Category  string
	Views     int64
	Downloads int64
	Favorites int64
}

// StatsView is the data of the statistics page.
type StatsView struct {
	Days       int
	Ranges     []StatsRange
	Entries    int
	NewEntries int
	Views      int64
	Downloads  int64
	// Favorites are those kept right now, NewFavorites those added in
	// the period.
	Favorites    int64
	NewFavorites int64
	// StoredFiles and StoredBytes say what the disk holds.
	StoredFiles int64
	StoredBytes int64
	Chart       Chart
	Storage     []StorageShare
	Top         []StatsEntry
}

// StatsTile is one of the headline numbers.
type StatsTile struct {
	Label string
	Value string
	Note  string
}

// Tiles are the headline numbers, in the order they are shown.
func (v StatsView) Tiles() []StatsTile {
	period := "last " + strconv.Itoa(v.Days) + " days"
	added := func(n int64) string {
		if n == 0 {
			return "none new in " + strconv.Itoa(v.Days) + " days"
		}
		return "+" + FormatNumber(n) + " in " + strconv.Itoa(v.Days) + " days"
	}
	stored := "nothing stored yet"
	if v.StoredFiles > 0 {
		stored = "in " + FormatNumber(v.StoredFiles) + " " + pluralWord(v.StoredFiles, "file", "files")
	}
	return []StatsTile{
		{Label: "Entries", Value: FormatNumber(int64(v.Entries)), Note: added(int64(v.NewEntries))},
		{Label: "Views", Value: FormatNumber(v.Views), Note: period},
		{Label: "Downloads", Value: FormatNumber(v.Downloads), Note: period},
		{Label: "Favorites", Value: FormatNumber(v.Favorites), Note: added(v.NewFavorites)},
		{Label: "Storage", Value: FormatBytes(v.StoredBytes), Note: stored},
	}
}

// Size of the drawing the chart is laid out in; the browser scales it to
// the room there is (the style sheet keeps these proportions except on
// phones, where the drawing is made higher).
const (
	ChartWidth  = 720.0
	ChartHeight = 270.0
	// chartRadius rounds the top of a bar.
	chartRadius = 4.0
	// chartMinBar keeps a day with a single view visible.
	chartMinBar = 2.0
)

// ChartDay is the value of one day.
type ChartDay struct {
	Date      time.Time
	Views     int64
	Downloads int64
	Favorites int64
}

// Label names the day: "Dec 2".
func (d ChartDay) Label() string { return d.Date.Format("Jan 2") }

// ISO is the day for <time datetime>.
func (d ChartDay) ISO() string { return d.Date.Format("2006-01-02") }

// Chart is the bar chart of the views per day.
type Chart struct {
	Days []ChartDay
}

func (c Chart) peak() (value int64, at int) {
	for i, day := range c.Days {
		if day.Views > value {
			value, at = day.Views, i
		}
	}
	return value, at
}

// Empty reports whether there is nothing to draw.
func (c Chart) Empty() bool {
	peak, _ := c.peak()
	return peak == 0
}

// scale picks the top of the value axis and the distance of its lines:
// round numbers, two to four steps, as close above the peak as they get.
func (c Chart) scale() (top, step int64) {
	peak, _ := c.peak()
	if peak < 2 {
		return 2, 1
	}
	for magnitude := int64(1); ; magnitude *= 10 {
		for _, factor := range []int64{1, 2, 5} {
			unit := magnitude * factor
			steps := (peak + unit - 1) / unit
			if steps <= 4 {
				if steps < 2 {
					steps = 2
				}
				return unit * steps, unit
			}
		}
	}
}

// ChartLine is a line of the value axis.
type ChartLine struct {
	Value int64
	// Y is where the line runs in the drawing.
	Y string
}

// Label is the value as written beside the line.
func (l ChartLine) Label() string { return FormatCount(l.Value) }

// Lines are the lines of the value axis from the top down to zero.
func (c Chart) Lines() []ChartLine {
	top, step := c.scale()
	var lines []ChartLine
	for value := top; value >= 0; value -= step {
		lines = append(lines, ChartLine{Value: value, Y: coord(ChartHeight * float64(top-value) / float64(top))})
	}
	return lines
}

// ChartBar is one day in the drawing: the strip that answers to the
// pointer and, if the day has views, the bar in it.
type ChartBar struct {
	// X and Width describe the strip of the day over the full height.
	X, Width string
	// Path draws the bar; empty on a day without views.
	Path string
	// Tip is what the day says when pointed at.
	Tip string
}

// Bars lays the days out side by side.
func (c Chart) Bars() []ChartBar {
	if len(c.Days) == 0 {
		return nil
	}
	top, _ := c.scale()
	slot := ChartWidth / float64(len(c.Days))
	gap := min(max(slot*0.15, 2), 8)
	width := slot - gap
	bars := make([]ChartBar, len(c.Days))
	for i, day := range c.Days {
		bars[i] = ChartBar{
			X: coord(float64(i) * slot), Width: coord(slot),
			Tip: day.Label() + ": " + FormatNumber(day.Views) + " " + pluralWord(day.Views, "view", "views"),
		}
		if day.Views > 0 {
			height := max(ChartHeight*float64(day.Views)/float64(top), chartMinBar)
			bars[i].Path = barPath(float64(i)*slot+gap/2, width, height)
		}
	}
	return bars
}

// barPath outlines a bar that stands on the base line, its top rounded.
func barPath(x, width, height float64) string {
	r := min(chartRadius, width/2, height)
	y := ChartHeight - height
	return fmt.Sprintf("M%s %s V%s Q%s %s %s %s H%s Q%s %s %s %s V%s Z",
		coord(x), coord(ChartHeight), coord(y+r),
		coord(x), coord(y), coord(x+r), coord(y),
		coord(x+width-r),
		coord(x+width), coord(y), coord(x+width), coord(y+r),
		coord(ChartHeight))
}

// coord writes a position with at most two decimals.
func coord(v float64) string {
	return strconv.FormatFloat(float64(int64(v*100+0.5))/100, 'f', -1, 64)
}

// ViewBox is the frame of the drawing.
func (c Chart) ViewBox() string {
	return "0 0 " + coord(ChartWidth) + " " + coord(ChartHeight)
}

// Period names the days the chart covers: "Dec 2 – Dec 15".
func (c Chart) Period() string {
	if len(c.Days) == 0 {
		return ""
	}
	return c.Days[0].Label() + " – " + c.Days[len(c.Days)-1].Label()
}

// DayLabels are the days named below the chart: first, middle and last.
func (c Chart) DayLabels() []string {
	n := len(c.Days)
	if n < 3 {
		return nil
	}
	return []string{c.Days[0].Label(), c.Days[n/2].Label(), c.Days[n-1].Label()}
}

// Summary says in words what the chart shows, for those who cannot see it.
func (c Chart) Summary() string {
	if len(c.Days) == 0 {
		return "Views per day"
	}
	first, last := c.Days[0].Label(), c.Days[len(c.Days)-1].Label()
	peak, at := c.peak()
	if peak == 0 {
		return "Views per day from " + first + " to " + last + ": none"
	}
	low := peak
	for _, day := range c.Days {
		low = min(low, day.Views)
	}
	return "Views per day from " + first + " to " + last + ", between " + FormatNumber(low) + " and " +
		FormatNumber(peak) + ", most on " + c.Days[at].Label()
}
