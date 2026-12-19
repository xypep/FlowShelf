package visits

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestIsBot(t *testing.T) {
	people := []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
		"Opera/9.80 (Windows NT 6.1) Presto/2.12.388 Version/12.18",
	}
	for _, agent := range people {
		if IsBot(agent) {
			t.Errorf("a browser is taken for a program: %s", agent)
		}
	}
	programs := []string{
		"", "   ",
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
		"Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)",
		"Mozilla/5.0 (compatible; YandexBot/3.0)", "Mozilla/5.0 (compatible; Baiduspider/2.0)",
		"Mozilla/5.0 (compatible; Yahoo! Slurp; http://help.yahoo.com/help/us/ysearch/slurp)",
		"Mozilla/5.0 (compatible; Discordbot/2.0; +https://discordapp.com)", "Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)",
		"TelegramBot (like TwitterBot)", "WhatsApp/2.23.20.0", "facebookexternalhit/1.1",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (compatible; UptimeRobot/2.0)", "Uptime-Kuma/1.23.11", "Pingdom.com_bot_version_1.4",
		"curl/8.5.0", "Wget/1.21.4", "python-requests/2.32.3", "Python-urllib/3.12", "Go-http-client/1.1", "Java/17.0.2", "okhttp/4.12.0",
		"axios/1.7.2", "node-fetch/1.0", "Scrapy/2.11", "PostmanRuntime/7.39.0", "ia_archiver",
	}
	for _, agent := range programs {
		if !IsBot(agent) {
			t.Errorf("a program is taken for a person: %q", agent)
		}
	}
}

// clock is a time the test moves by hand.
type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func newRecent(window time.Duration, limit int) (*Recent, *clock) {
	c := &clock{at: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	r := NewRecent(window, limit)
	r.now = c.now
	return r, c
}

func TestTheSameVisitCountsOncePerWindow(t *testing.T) {
	r, c := newRecent(time.Hour, 100)
	if !r.First("vera", 1) {
		t.Fatal("the first visit does not count")
	}
	for range 3 {
		if r.First("vera", 1) {
			t.Fatal("looking again at once counts again")
		}
	}
	// Another entry, another visitor: each counts for itself.
	if !r.First("vera", 2) || !r.First("otto", 1) {
		t.Error("another entry or another visitor is taken for the same visit")
	}
	// Neither "vera" on entry 12 nor "vera1" on entry 2 is "vera" on entry 1…
	if !r.First("1", 12) || !r.First("21", 1) {
		t.Error("visitor and entry run into each other")
	}

	// Just before the hour is over it still is the same visit; looking
	// again has not moved the hour.
	c.at = c.at.Add(time.Hour - time.Second)
	if r.First("vera", 1) {
		t.Error("counted again within the window")
	}
	c.at = c.at.Add(time.Second)
	if !r.First("vera", 1) {
		t.Error("not counted again after the window")
	}
	if r.First("vera", 1) {
		t.Error("the new window does not hold")
	}
}

func TestTheMemoryIsBounded(t *testing.T) {
	r, c := newRecent(time.Hour, 10)
	for i := range 5 {
		r.First("vera", int64(i))
	}
	c.at = c.at.Add(30 * time.Minute)
	for i := 5; i < 10; i++ {
		r.First("vera", int64(i))
	}
	// Full, and for the first half the hour is over: room is made by
	// forgetting those, the others stay remembered.
	c.at = c.at.Add(30 * time.Minute)
	if !r.First("vera", 100) || len(r.seen) != 6 {
		t.Fatalf("remembered = %d, want the five of the second half and the new one", len(r.seen))
	}
	if r.First("vera", 7) || !r.First("vera", 2) {
		t.Error("the wrong half was forgotten")
	}
	// Full with nothing over: everything goes rather than the memory growing.
	for i := 200; i < 300; i++ {
		r.First("vera", int64(i))
		if len(r.seen) > 10 {
			t.Fatalf("the memory grew to %d", len(r.seen))
		}
	}
	// A limit that makes no sense still leaves a working memory.
	tiny := NewRecent(time.Hour, 0)
	if !tiny.First("vera", 1) || tiny.First("vera", 1) || !tiny.First("vera", 2) || len(tiny.seen) != 1 {
		t.Error("a memory of one does not work")
	}
}

func TestTwoMemoriesDoNotShareTheirSalt(t *testing.T) {
	a, b := NewRecent(time.Hour, 10), NewRecent(time.Hour, 10)
	if a.key("vera", 1) == b.key("vera", 1) {
		t.Error("two processes hash a visit alike")
	}
	if a.key("vera", 1) != a.key("vera", 1) {
		t.Error("the same visit hashes differently")
	}
}

func TestManyAtOnce(t *testing.T) {
	r, _ := newRecent(time.Hour, 1000)
	var wg sync.WaitGroup
	counted := make([]int, 8)
	for worker := range counted {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 500 {
				if r.First(fmt.Sprint("visitor ", i%50), int64(i%4)) {
					counted[worker]++
				}
			}
		}()
	}
	wg.Wait()
	total := 0
	for _, n := range counted {
		total += n
	}
	// 50 visitors, each on the 2 entries their number leads to.
	if total != 100 {
		t.Errorf("counted %d visits, want each of the 100 once", total)
	}
}
