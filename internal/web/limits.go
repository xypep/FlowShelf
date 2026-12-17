package web

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/xypep/flowshelf/internal/ratelimit"
)

// limits holds one limiter per action that attracts spam or guessing.
// The numbers are generous for people and tight for scripts.
type limits struct {
	loginIP      *ratelimit.Limiter // sign-in attempts per address
	loginAccount *ratelimit.Limiter // sign-in attempts per address and username
	register     *ratelimit.Limiter // sign-up attempts per address
	comments     *ratelimit.Limiter // comments and replies to suggestions per member
	uploads      *ratelimit.Limiter // started uploads per member
	sync         *ratelimit.Limiter // questions to repository hosts a member causes
	backups      *ratelimit.Limiter // backups made by hand
	requests     *ratelimit.Limiter // reports and category suggestions per member
}

func newLimits() *limits {
	return &limits{
		loginIP:      ratelimit.New(20, 10*time.Minute),
		loginAccount: ratelimit.New(5, 5*time.Minute),
		register:     ratelimit.New(10, time.Hour),
		comments:     ratelimit.New(10, time.Minute),
		uploads:      ratelimit.New(60, time.Minute),
		sync:         ratelimit.New(10, time.Minute),
		backups:      ratelimit.New(6, time.Hour),
		requests:     ratelimit.New(20, time.Hour),
	}
}

func (l *limits) all() []*ratelimit.Limiter {
	return []*ratelimit.Limiter{l.loginIP, l.loginAccount, l.register, l.comments, l.uploads, l.sync, l.backups, l.requests}
}

// sweep frees the memory of keys that are no longer throttled.
func (l *limits) sweep() {
	for _, limiter := range l.all() {
		limiter.Sweep()
	}
}

// rateLimit refuses requests beyond the limiter's budget with 429.
func (s *Server) rateLimit(limiter *ratelimit.Limiter, key func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, retry := limiter.Allow(key(r)); !ok {
				s.tooManyRequests(w, r, retry)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// tooManyRequests answers 429 and tells well-behaved clients when to retry.
func (s *Server) tooManyRequests(w http.ResponseWriter, r *http.Request, retry time.Duration) {
	setRetryAfter(w, retry)
	s.renderError(w, r, http.StatusTooManyRequests)
}

func setRetryAfter(w http.ResponseWriter, retry time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
}

// waitText phrases a waiting time for people: "30 seconds", "2 minutes".
func waitText(d time.Duration) string {
	if d < time.Minute {
		seconds := max(int(math.Ceil(d.Seconds())), 1)
		if seconds == 1 {
			return "1 second"
		}
		return fmt.Sprintf("%d seconds", seconds)
	}
	minutes := int(math.Ceil(d.Minutes()))
	if minutes == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", minutes)
}

// keyByIP identifies the visitor by network address.
func (s *Server) keyByIP(r *http.Request) string {
	return "ip:" + s.clientIP(r)
}

// keyByVisitor identifies a member by account and everyone else by address,
// so people behind one router do not share a budget once signed in.
func (s *Server) keyByVisitor(r *http.Request) string {
	if id := identity(r); id != nil {
		return "u:" + strconv.FormatInt(id.User.ID, 10)
	}
	return s.keyByIP(r)
}

// clientIP returns the address used for rate limiting. Behind a reverse
// proxy (trust_proxy) it is the address the proxy saw, i.e. the last entry
// of X-Forwarded-For; everything further left is supplied by the client and
// cannot be trusted. IPv6 addresses are reduced to their /64 network because
// one customer usually controls all of it.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if s.cfg.TrustProxy {
		if forwarded := lastForwardedFor(r); forwarded != "" {
			host = forwarded
		}
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// lastForwardedFor returns the right-most valid address in X-Forwarded-For.
func lastForwardedFor(r *http.Request) string {
	values := r.Header.Values("X-Forwarded-For")
	if len(values) == 0 {
		return ""
	}
	parts := strings.Split(values[len(values)-1], ",")
	last := strings.TrimSpace(parts[len(parts)-1])
	if _, err := netip.ParseAddr(last); err != nil {
		return ""
	}
	return last
}

// loginAllowed spends one sign-in attempt for this address and for this
// address/username pair. The pair limit stops guessing one account's
// password; nobody else can lock a member out from a different address.
func (s *Server) loginAllowed(r *http.Request, username string) (bool, time.Duration) {
	if ok, retry := s.limits.loginIP.Allow(s.keyByIP(r)); !ok {
		return false, retry
	}
	return s.limits.loginAccount.Allow(s.loginAccountKey(r, username))
}

func (s *Server) loginAccountKey(r *http.Request, username string) string {
	name := strings.ToLower(username)
	if len(name) > 64 {
		name = name[:64] // bound the key size; longer names are never valid anyway
	}
	return s.keyByIP(r) + "|" + name
}
