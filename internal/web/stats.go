package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/xypep/flowshelf/internal/stats"
	"github.com/xypep/flowshelf/web/templates"
)

// statsRanges builds the choice of periods, the shown one marked.
func statsRanges(current int) []templates.StatsRange {
	ranges := make([]templates.StatsRange, 0, len(stats.Ranges))
	for _, days := range stats.Ranges {
		ranges = append(ranges, templates.StatsRange{
			Days: days, URL: templates.StatsURL(days, stats.DefaultRange), Current: days == current,
		})
	}
	return ranges
}

// statsView turns the numbers into what the page shows.
func statsView(o stats.Overview) templates.StatsView {
	view := templates.StatsView{
		Days: o.Days, Ranges: statsRanges(o.Days),
		Entries: o.Entries, NewEntries: o.NewEntries, Views: o.Views, Downloads: o.Downloads,
		Favorites: o.Favorites, NewFavorites: o.NewFavorites,
		StoredFiles: o.StoredFiles, StoredBytes: o.StoredBytes,
	}
	for _, day := range o.PerDay {
		view.Chart.Days = append(view.Chart.Days, templates.ChartDay{
			Date: day.Date, Views: day.Views, Downloads: day.Downloads, Favorites: day.Favorites,
		})
	}
	var filed int64
	for _, share := range o.Storage {
		filed += share.Bytes
	}
	for _, share := range o.Storage {
		view.Storage = append(view.Storage, templates.StorageShare{
			Name: share.Name, Bytes: share.Bytes, Percent: 100 * float64(share.Bytes) / float64(filed),
		})
	}
	for _, entry := range o.Top {
		row := templates.StatsEntry{
			Title: entry.Title, URL: templates.EntryURL(entry.ID), Views: entry.Views, Downloads: entry.Downloads,
			Favorites: entry.Favorites,
		}
		if entry.Category != nil {
			row.Category = categoryPath(entry.Category)
		}
		view.Top = append(view.Top, row)
	}
	return view
}

// handleStats shows the statistics of the instance. The period comes from
// ?days=; anything that is not on offer shows the default one.
func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get(templates.StatsRangeParam))
	overview, err := s.stats.Overview(r.Context(), subject(r), days)
	if errors.Is(err, stats.ErrForbidden) {
		s.allow(w, r, false)
		return
	}
	if err != nil {
		s.serverError(w, r, "load statistics", err)
		return
	}
	s.render(w, r, http.StatusOK, templates.StatsPage(s.page(r, "Stats"), statsView(overview)))
}
