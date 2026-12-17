package reposync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const (
	// Tick is how often the scheduler looks for due checks.
	Tick = time.Minute
	// checkTimeout ends a check that hangs; large files take their time.
	checkTimeout = time.Hour
	// batch is how many due checks one look takes on.
	batch = 100
	// lowBudget is the number of requests at which the scheduler leaves a
	// host alone until its limit resets. The rest is for members who set
	// up a sync: those requests are not held back.
	lowBudget = 5
)

// due lists the entries whose check is due, the longest waiting first,
// leaving out the sources that asked for a pause.
func (s *Service) due(ctx context.Context, now time.Time, limit int) ([]int64, error) {
	query := `SELECT entry_id FROM entry_sync WHERE next_at <= ?`
	args := []any{now.Unix()}
	if resting := s.resting(now); len(resting) > 0 {
		query += ` AND host_id NOT IN (?` + strings.Repeat(", ?", len(resting)-1) + `)`
		for _, id := range resting {
			args = append(args, id)
		}
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY next_at, entry_id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list due checks: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read due check: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// rest keeps the scheduler away from a source until the given time.
func (s *Service) rest(sourceID int64, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if until.After(s.paused[sourceID]) {
		s.paused[sourceID] = until
	}
}

// resting lists the sources that are still to be left alone.
func (s *Service) resting(now time.Time) []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []int64
	for id, until := range s.paused {
		if now.Before(until) {
			ids = append(ids, id)
		} else {
			delete(s.paused, id)
		}
	}
	return ids
}

// RunDue runs every check that is due, one after the other, and returns
// how many ran. Checks that were missed while the server was off are due
// like any other, so the first call after a start catches them up. A host
// that asks for a pause, or has almost used up its request limit, is left
// alone until then; the checks of its entries stay due and follow later.
// While sync is switched off nothing runs.
func (s *Service) RunDue(ctx context.Context, log *slog.Logger) (int, error) {
	on, err := s.Enabled(ctx)
	if err != nil || !on {
		return 0, err
	}
	ran := 0
	seen := map[int64]bool{}
	for {
		ids, err := s.due(ctx, s.now(), batch)
		if err != nil {
			return ran, err
		}
		fresh := 0
		for _, id := range ids {
			if seen[id] {
				continue // still due: its host is resting, or its check failed to store
			}
			seen[id] = true
			fresh++
			if s.isResting(ctx, id) {
				continue
			}
			if stop := s.runOne(ctx, log, id); stop != nil {
				return ran, stop
			}
			ran++
		}
		if fresh == 0 {
			return ran, nil
		}
	}
}

// isResting reports whether the host of the entry started to rest since
// the list of due checks was read.
func (s *Service) isResting(ctx context.Context, entryID int64) bool {
	resting := s.resting(s.now())
	if len(resting) == 0 {
		return false
	}
	var hostID int64
	if err := s.db.QueryRowContext(ctx, `SELECT host_id FROM entry_sync WHERE entry_id = ?`, entryID).Scan(&hostID); err != nil {
		return false // gone or unreadable: Run decides
	}
	for _, id := range resting {
		if id == hostID {
			return true
		}
	}
	return false
}

// runOne runs one check for the scheduler. It returns an error only when
// the whole pass should end.
func (s *Service) runOne(ctx context.Context, log *slog.Logger, entryID int64) error {
	checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	result, err := s.Run(checkCtx, entryID)
	cancel()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrDisabled):
		return err
	case errors.Is(err, ErrBusy), errors.Is(err, ErrNotConfigured):
		return nil // somebody else is on it, or it is gone
	case err != nil:
		// Never the token or an address with credentials: errors of hosts
		// are turned into messages before they get here.
		log.Error("repository check", "entry", entryID, "error", err)
	case result.Changed:
		log.Info("entry updated from its repository", "entry", entryID)
	}
	if !result.Wait.IsZero() {
		s.rest(result.SourceID, result.Wait)
		log.Info("repository host asked for a pause", "source", result.SourceID, "until", result.Wait.UTC().Format(time.RFC3339))
	}
	return nil
}

// Schedule runs due checks until ctx ends: once right away, which catches
// up what was missed while the server was off, then at every tick and
// whenever nudge fires.
func (s *Service) Schedule(ctx context.Context, log *slog.Logger, tick time.Duration, nudge <-chan struct{}) {
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		if _, err := s.RunDue(ctx, log); err != nil && ctx.Err() == nil && !errors.Is(err, ErrDisabled) {
			log.Error("run due repository checks", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-nudge:
		}
	}
}
