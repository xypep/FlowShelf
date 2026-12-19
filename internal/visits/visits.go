// Package visits decides which page views count: those of people, once
// per visit. Programs that fetch pages are left out by their name, and a
// visitor who looks at the same entry again shortly after is not counted
// twice. Nothing of this is stored: who looked is remembered as a salted
// hash, in memory, for the length of the window.
package visits

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"strings"
	"sync"
	"time"
)

// botMarks are parts of the User-Agent header that programs carry and
// browsers do not: crawlers, link previews of chat programs, monitors,
// command line tools and HTTP libraries. The list is short on purpose;
// it is a filter for the statistics, not a defence.
var botMarks = []string{
	"bot", "crawl", "spider", "slurp", "scrapy", "archiver",
	"preview", "facebookexternalhit", "whatsapp", "embedly",
	"monitor", "uptime", "pingdom", "lighthouse", "headless",
	"curl/", "wget/", "python-", "go-http-client", "java/", "libwww", "okhttp", "axios", "node-fetch", "httpclient", "postman",
}

// IsBot reports whether a User-Agent header belongs to a program rather
// than to a person's browser. No header at all counts as a program:
// every browser sends one.
func IsBot(userAgent string) bool {
	agent := strings.ToLower(strings.TrimSpace(userAgent))
	if agent == "" {
		return true
	}
	for _, mark := range botMarks {
		if strings.Contains(agent, mark) {
			return true
		}
	}
	return false
}

// Recent remembers who looked at what a short while ago.
type Recent struct {
	mu     sync.Mutex
	window time.Duration
	limit  int
	// seen maps a visit to the time (Unix seconds) until which the same
	// visit does not count again.
	seen map[uint64]int64
	salt [16]byte
	now  func() time.Time
}

// NewRecent returns a memory that lets the same visitor count once per
// window for each entry and holds at most limit visits.
func NewRecent(window time.Duration, limit int) *Recent {
	r := &Recent{window: window, limit: max(limit, 1), seen: map[uint64]int64{}, now: time.Now}
	// A salt per process: the hashes say nothing outside of it. Without
	// random numbers the memory still works, only with a known salt.
	_, _ = rand.Read(r.salt[:])
	return r
}

// First reports whether the visitor looks at the entry for the first time
// within the window, and remembers the visit. The window starts with the
// visit that counted; looking again does not extend it.
func (r *Recent) First(visitor string, entryID int64) bool {
	key := r.key(visitor, entryID)
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if until, ok := r.seen[key]; ok && now.Unix() < until {
		return false
	}
	if len(r.seen) >= r.limit {
		r.makeRoom(now.Unix())
	}
	r.seen[key] = now.Add(r.window).Unix()
	return true
}

// makeRoom forgets the visits whose window is over. If the memory is
// still full, it forgets everything: a bounded memory matters more than
// a few views counted twice.
func (r *Recent) makeRoom(now int64) {
	for key, until := range r.seen {
		if until <= now {
			delete(r.seen, key)
		}
	}
	if len(r.seen) >= r.limit {
		clear(r.seen)
	}
}

func (r *Recent) key(visitor string, entryID int64) uint64 {
	h := sha256.New()
	h.Write(r.salt[:])
	h.Write([]byte(strconv.FormatInt(entryID, 10)))
	h.Write([]byte{0})
	h.Write([]byte(visitor))
	return binary.BigEndian.Uint64(h.Sum(nil))
}
