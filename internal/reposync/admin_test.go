package reposync

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/repohost"
)

const token = "ghp_0123456789abcdefghijklmnopqrstuvwxyz"

func private() Config {
	c := releases()
	c.Token = token
	return c
}

// sealed returns the token column of the fixture's entry as stored.
func (f *fixture) sealed() []byte {
	f.t.Helper()
	var raw []byte
	if err := f.svc.db.QueryRow(`SELECT token FROM entry_sync WHERE entry_id = ?`, f.entry).Scan(&raw); err != nil {
		f.t.Fatal(err)
	}
	return raw
}

func TestTheTokenIsStoredEncryptedAndUsed(t *testing.T) {
	f := newFixture(t)
	f.follow(private())
	// Setting up asks the host with the token that was typed.
	if got, want := f.asked, []string{"GitHub:" + token}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	raw := f.sealed()
	if len(raw) == 0 || bytes.Contains(raw, []byte(token)) || bytes.Contains(raw, []byte(token[4:20])) {
		t.Errorf("the token is stored in the clear or not at all (%d bytes)", len(raw))
	}
	if state := f.state(); !state.HasToken {
		t.Error("the state does not say a token is stored")
	}
	// Nothing else in the database holds it either.
	var dump strings.Builder
	rows, err := f.svc.db.Query(`SELECT COALESCE(message, '') || etag || seen || seen_files || repo FROM entry_sync`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		dump.WriteString(text)
	}
	if strings.Contains(dump.String(), token) {
		t.Error("the token shows up in another column")
	}

	// A check opens the host with the token.
	f.asked = nil
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	if result := f.run(); !result.Changed {
		t.Fatalf("result: %+v (%s)", result, f.state().Message)
	}
	if got, want := f.asked, []string{"GitHub:" + token}; !reflect.DeepEqual(got, want) {
		t.Errorf("the check asked %q, want %q", got, want)
	}
}

func TestTheTokenStaysUntilItIsReplacedOrRemoved(t *testing.T) {
	f := newFixture(t)
	f.follow(private())
	first := f.sealed()

	// Saving other settings without a token keeps it, and uses it to ask.
	f.asked = nil
	weekly := releases()
	weekly.Interval = 7 * 24 * time.Hour
	f.follow(weekly)
	if got := f.sealed(); !bytes.Equal(got, first) {
		t.Error("saving without a token changed the stored one")
	}
	if got, want := f.asked, []string{"GitHub:" + token}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}

	// A new token takes its place; the next check is due at once and asks
	// without the ETag the old token got.
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	f.run()
	f.clock = f.clock.Add(time.Hour)
	replaced := weekly
	replaced.Token = "  glpat-another-token\n"
	f.asked = nil
	f.follow(replaced)
	if got, want := f.asked, []string{"GitHub:glpat-another-token"}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	if got := f.sealed(); bytes.Equal(got, first) || len(got) == 0 {
		t.Error("the token was not replaced")
	}
	state := f.state()
	if !state.NextAt.Equal(f.clock) || state.Status != OK {
		t.Errorf("after a new token: next check %v, status %s", state.NextAt, state.Status)
	}
	f.run()
	if got := f.host.calls[0]; got != "release lumen/factorio-bus etag=" {
		t.Errorf("asked %q, want a request without ETag", got)
	}
	if n := len(f.versions()); n != 1 {
		t.Errorf("%d versions after changing the token, want 1", n)
	}

	// Removing it.
	removed := weekly
	removed.ClearToken = true
	f.asked = nil
	f.follow(removed)
	if got := f.sealed(); got != nil {
		t.Error("the token is still stored after removing it")
	}
	if got, want := f.asked, []string{"GitHub:"}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	if f.state().HasToken {
		t.Error("the state still says a token is stored")
	}
}

func TestATokenNeverGoesToAnotherHost(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO sync_hosts (id, kind, name, base_url, created_at) VALUES (2, 'gitea', 'Codeberg', 'https://codeberg.org', 1)`)
	f.follow(private())

	elsewhere := releases()
	elsewhere.SourceID = 2
	f.asked = nil
	f.follow(elsewhere)
	if got, want := f.asked, []string{"Codeberg:"}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	if f.sealed() != nil || f.state().HasToken {
		t.Error("the token for GitHub was kept for Codeberg")
	}
}

func TestATokenSealedWithAnotherKeyIsReported(t *testing.T) {
	f := newFixture(t)
	f.follow(private())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	// The instance comes back with another secret key.
	other := NewService(f.svc.db, f.entries, f.uploads, f.files, Options{Secret: []byte(strings.Repeat("z", 40)), Enabled: true})
	other.now = f.svc.now
	asked := 0
	other.UseHosts(func(Source, string) (repohost.Host, error) { asked++; return f.host, nil })

	result, err := other.Run(ctx, f.entry)
	if err != nil {
		t.Fatal(err)
	}
	state := f.state()
	if result.Status != Failed || !strings.Contains(state.Message, "can no longer be read") || asked != 0 {
		t.Errorf("result %+v, message %q, host asked %d times", result, state.Message, asked)
	}
	// Saving without a new token cannot work either, and says why.
	_, err = other.Configure(ctx, f.ulli, f.entry, releases())
	if errs := problems(t, err); !strings.Contains(errs[TokenField], "can no longer be read") {
		t.Errorf("problems: %v", errs)
	}
	// Entering it again repairs the sync.
	if _, err := other.Configure(ctx, f.ulli, f.entry, private()); err != nil {
		t.Fatal(err)
	}
	if result, err := other.Run(ctx, f.entry); err != nil || !result.Changed {
		t.Errorf("after entering the token again: %+v, %v", result, err)
	}

	// A token moved to the row of another entry does not open there.
	second := f.draft(f.ulli, "Second")
	if _, err := other.Configure(ctx, f.ulli, second, releases()); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE entry_sync SET token = (SELECT token FROM entry_sync WHERE entry_id = ?) WHERE entry_id = ?`, f.entry, second)
	if result, _ := other.Run(ctx, second); result.Status != Failed {
		t.Errorf("a copied token was accepted: %+v", result)
	}
}

func TestTokensAreChecked(t *testing.T) {
	f := newFixture(t)
	for name, typed := range map[string]string{
		"spaces inside": "ghp_abc def",
		"line break":    "ghp_abc\nghp_def",
		"too long":      strings.Repeat("a", TokenMaxLen+1),
	} {
		c := releases()
		c.Token = typed
		_, err := f.svc.Configure(ctx, f.ulli, f.entry, c)
		if errs := problems(t, err); errs[TokenField] == "" {
			t.Errorf("%s: no problem reported: %v", name, errs)
		}
	}
	if len(f.asked) != 0 {
		t.Errorf("a host was asked with a broken token: %d times", len(f.asked))
	}
	// The host rejects the token: the problem is shown at the token.
	f.host.infoErr = repohost.ErrUnauthorized
	_, err := f.svc.Configure(ctx, f.ulli, f.entry, private())
	if errs := problems(t, err); !strings.Contains(errs[TokenField], "did not accept the access token") || strings.Contains(errs.Error(), token) {
		t.Errorf("problems: %v", errs)
	}
	// Not found without a token points to the token; with one it does not.
	f.host.infoErr = repohost.ErrNotFound
	_, err = f.svc.Configure(ctx, f.ulli, f.entry, releases())
	if errs := problems(t, err); !strings.Contains(errs[RepoField], "A private repository needs an access token") {
		t.Errorf("problems: %v", errs)
	}
	_, err = f.svc.Configure(ctx, f.ulli, f.entry, private())
	if errs := problems(t, err); strings.Contains(errs[RepoField], "needs an access token") || errs[RepoField] == "" {
		t.Errorf("problems: %v", errs)
	}

	// Without a secret key nothing can be sealed, and nothing is stored.
	bare := NewService(f.svc.db, f.entries, f.uploads, f.files, Options{Enabled: true})
	bare.UseHosts(func(Source, string) (repohost.Host, error) { return &fakeHost{}, nil })
	_, err = bare.Configure(ctx, f.ulli, f.entry, private())
	if errs := problems(t, err); !strings.Contains(errs[TokenField], "no secret key") {
		t.Errorf("problems: %v", errs)
	}
	if _, ok, _ := f.svc.Of(ctx, f.entry); ok {
		t.Error("a sync was stored although the token could not be")
	}
}

func TestTheSwitch(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	if on, err := f.svc.Enabled(ctx); err != nil || !on {
		t.Fatalf("enabled: %v, %v; want the default from the config", on, err)
	}
	for _, subject := range []authz.Subject{{}, f.vera, f.ulli, f.mona} {
		if err := f.svc.SetEnabled(ctx, subject, false); !errors.Is(err, ErrForbidden) {
			t.Errorf("switch off as %+v: %v, want ErrForbidden", subject, err)
		}
	}
	if err := f.svc.SetEnabled(ctx, f.root, false); err != nil {
		t.Fatal(err)
	}
	if on, _ := f.svc.Enabled(ctx); on {
		t.Error("still on after switching off")
	}
	// Off: no check runs, the host is not asked, nothing is recorded.
	f.host.calls = nil
	if _, err := f.svc.Run(ctx, f.entry); !errors.Is(err, ErrDisabled) {
		t.Errorf("run while off: %v, want ErrDisabled", err)
	}
	if state := f.state(); len(f.host.calls) != 0 || state.Status != Pending || !state.CheckedAt.IsZero() {
		t.Errorf("while off: asked %q, state %+v", f.host.calls, state)
	}
	// The choice outlives a restart, whatever the config file says.
	again := NewService(f.svc.db, f.entries, f.uploads, f.files, Options{Enabled: true})
	if on, _ := again.Enabled(ctx); on {
		t.Error("a new service forgot that sync was switched off")
	}
	if err := f.svc.SetEnabled(ctx, f.root, true); err != nil {
		t.Fatal(err)
	}
	offByConfig := NewService(f.svc.db, f.entries, f.uploads, f.files, Options{Enabled: false})
	if on, _ := offByConfig.Enabled(ctx); !on {
		t.Error("the setting does not override the config file")
	}
	if result := f.run(); !result.Changed {
		t.Errorf("after switching on again: %+v", result)
	}

	// Untouched, the config file decides.
	f.exec(`DELETE FROM settings WHERE key = 'sync.enabled'`)
	if on, _ := offByConfig.Enabled(ctx); on {
		t.Error("sync is on although the config file says off")
	}
}

func TestSourcesAreManagedByAdmins(t *testing.T) {
	f := newFixture(t)
	for _, subject := range []authz.Subject{{}, f.vera, f.ulli, f.mona} {
		if _, err := f.svc.AddSource(ctx, subject, repohost.Gitea, "Codeberg", "https://codeberg.org"); !errors.Is(err, ErrForbidden) {
			t.Errorf("add as %+v: %v, want ErrForbidden", subject, err)
		}
		if err := f.svc.RemoveSource(ctx, subject, 1); !errors.Is(err, ErrForbidden) {
			t.Errorf("remove as %+v: %v, want ErrForbidden", subject, err)
		}
		if _, err := f.svc.Overview(ctx, subject); !errors.Is(err, ErrForbidden) {
			t.Errorf("overview as %+v: %v, want ErrForbidden", subject, err)
		}
	}
	source, err := f.svc.AddSource(ctx, f.root, repohost.Gitea, "  Codeberg  ", " https://codeberg.org/ ")
	if err != nil {
		t.Fatal(err)
	}
	if source.Name != "Codeberg" || source.BaseURL != "https://codeberg.org" || source.ID == 0 {
		t.Errorf("source: %+v", source)
	}

	cases := map[string]struct {
		kind          repohost.Kind
		name, address string
		field         string
	}{
		"unknown kind":      {"svn", "Old", "https://svn.example.org", KindField},
		"no name":           {repohost.GitLab, " ", "https://gitlab.example.org", NameField},
		"long name":         {repohost.GitLab, strings.Repeat("n", SourceNameMaxLen+1), "https://gitlab.example.org", NameField},
		"name taken":        {repohost.GitLab, "codeberg", "https://gitlab.example.org", NameField},
		"address taken":     {repohost.Gitea, "Berg", "https://CODEBERG.org/", AddressField},
		"not an address":    {repohost.Gitea, "Berg", "codeberg", AddressField},
		"with credentials":  {repohost.Gitea, "Berg", "https://me:secret@codeberg.example", AddressField},
		"another scheme":    {repohost.Gitea, "Berg", "ftp://codeberg.example", AddressField},
		"address with data": {repohost.Gitea, "Berg", "https://codeberg.example/?x=1", AddressField},
	}
	for name, tc := range cases {
		_, err := f.svc.AddSource(ctx, f.root, tc.kind, tc.name, tc.address)
		if errs := problems(t, err); errs[tc.field] == "" {
			t.Errorf("%s: no problem at %s: %v", name, tc.field, errs)
		}
	}

	// A source in use stays.
	onCodeberg := releases()
	onCodeberg.SourceID = source.ID
	f.follow(onCodeberg)
	f.host.releaseErr = repohost.ErrNotFound
	f.run()
	overview, err := f.svc.Overview(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	if !overview.Enabled || overview.Entries != 1 || overview.Failed != 1 || len(overview.Sources) != 2 ||
		overview.Sources[0].Name != "GitHub" || overview.Sources[0].Entries != 0 || overview.Sources[1].Entries != 1 {
		t.Errorf("overview: %+v", overview)
	}
	if err := f.svc.RemoveSource(ctx, f.root, source.ID); !errors.Is(err, ErrSourceInUse) {
		t.Errorf("remove a source in use: %v, want ErrSourceInUse", err)
	}
	if err := f.svc.Remove(ctx, f.ulli, f.entry); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveSource(ctx, f.root, source.ID); err != nil {
		t.Errorf("remove a free source: %v", err)
	}
	if err := f.svc.RemoveSource(ctx, f.root, source.ID); err != nil {
		t.Errorf("remove it twice: %v", err)
	}
	// Even GitHub can go; a member then finds no such source.
	if err := f.svc.RemoveSource(ctx, f.root, 1); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Configure(ctx, f.ulli, f.entry, releases())
	if errs := problems(t, err); errs[SourceField] == "" {
		t.Errorf("problems: %v", errs)
	}

	// The list has an end.
	for i := 0; i < MaxSources; i++ {
		_, err = f.svc.AddSource(ctx, f.root, repohost.Gitea, "Forge "+strings.Repeat("i", i+1), "https://forge"+strings.Repeat("i", i+1)+".example.org")
		if err != nil {
			t.Fatalf("add source %d: %v", i+1, err)
		}
	}
	_, err = f.svc.AddSource(ctx, f.root, repohost.Gitea, "One more", "https://more.example.org")
	if errs := problems(t, err); !strings.Contains(errs[NameField], "at most 20") {
		t.Errorf("problems: %v", errs)
	}
}
