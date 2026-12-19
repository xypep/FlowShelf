package uploads

import (
	"errors"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// category creates a category with upload rules and returns its ID.
func (f *fixture) category(parent int64, name, limit, types string) int64 {
	f.t.Helper()
	p := categories.Params{Name: name, Visibility: store.CategoryInherit, UploadLimit: limit, UploadTypes: types}
	if parent != 0 {
		p.ParentID = &parent
	}
	c, err := categories.NewService(f.db).Create(ctx, p)
	if err != nil {
		f.t.Fatalf("create category %q: %v", name, err)
	}
	return c.ID
}

func (f *fixture) setQuota(role string, bytes any) {
	f.t.Helper()
	if _, err := f.db.Exec(`UPDATE roles SET quota_bytes = ? WHERE key = ?`, bytes, role); err != nil {
		f.t.Fatal(err)
	}
}

// wantRule checks that err is a *RuleError for the given rule and returns
// its message.
func wantRule(t *testing.T, err error, rule error) string {
	t.Helper()
	var broken *RuleError
	if !errors.As(err, &broken) || !errors.Is(err, rule) {
		t.Fatalf("error = %v, want rule %v", err, rule)
	}
	return broken.Message()
}

func TestInstanceLimit(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Create(ctx, f.ulli, "exact.bin", testMaxBytes); err != nil {
		t.Errorf("a file of exactly the limit: %v", err)
	}
	_, err := f.svc.Create(ctx, f.ulli, "big.bin", testMaxBytes+1)
	if msg := wantRule(t, err, ErrTooLarge); msg != "Larger than the limit of 1 GB per file." {
		t.Errorf("message = %q", msg)
	}
}

func TestCategoryLimitReplacesTheInstanceLimit(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", "100 B", "")
	minecraft := f.category(games, "Minecraft", "", "")
	maps := f.category(minecraft, "Maps", "2 GB", "")
	series := f.category(0, "Series", "", "")

	// Smaller than the instance limit, also for the subcategory without its own.
	for _, id := range []int64{games, minecraft} {
		if _, err := f.svc.CreateIn(ctx, f.ulli, id, "save.zip", 100); err != nil {
			t.Errorf("category %d, file of exactly the limit: %v", id, err)
		}
		_, err := f.svc.CreateIn(ctx, f.ulli, id, "save.zip", 101)
		if msg := wantRule(t, err, ErrTooLarge); msg != "Larger than the limit of 100 B per file." {
			t.Errorf("category %d: message = %q", id, msg)
		}
	}
	// Larger than the instance limit where the category says so.
	if _, err := f.svc.CreateIn(ctx, f.ulli, maps, "world.zip", testMaxBytes+5); err != nil {
		t.Errorf("category with a higher limit: %v", err)
	}
	if _, err := f.svc.CreateIn(ctx, f.ulli, maps, "world.zip", 2<<30+1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("above the higher limit: %v", err)
	}
	// Everywhere else the instance limit stays.
	for _, id := range []int64{series, 0, 9999} {
		if _, err := f.svc.CreateIn(ctx, f.ulli, id, "episode.mkv", testMaxBytes); err != nil {
			t.Errorf("category %d at the instance limit: %v", id, err)
		}
		if _, err := f.svc.CreateIn(ctx, f.ulli, id, "episode.mkv", testMaxBytes+1); !errors.Is(err, ErrTooLarge) {
			t.Errorf("category %d above the instance limit: %v", id, err)
		}
	}
}

func TestRulesOfAHiddenCategoryAreNotUsed(t *testing.T) {
	f := newFixture(t)
	p := categories.Params{Name: "Staff", Visibility: store.CategoryRoles, Roles: []string{store.RoleModerator}, UploadLimit: "5 GB"}
	staff, err := categories.NewService(f.db).Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	// ulli cannot see the category, so its higher limit is not theirs to use.
	if _, err := f.svc.CreateIn(ctx, f.ulli, staff.ID, "big.zip", testMaxBytes+1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("uploader in a hidden category: %v", err)
	}
	if _, err := f.svc.CreateIn(ctx, f.mona, staff.ID, "big.zip", testMaxBytes+1); err != nil {
		t.Errorf("moderator in their category: %v", err)
	}
}

func TestInstanceFileTypes(t *testing.T) {
	f := newFixture(t)
	// Without a list every type is fine, also files without an ending.
	for _, name := range []string{"tool.exe", "README", "world.zip"} {
		f.create(f.ulli, name, 1)
	}

	if err := f.svc.SetInstanceTypes(ctx, f.admin, " ZIP, .png *.tar.gz "); err != nil {
		t.Fatal(err)
	}
	if types, err := f.svc.InstanceTypes(ctx); err != nil || types.String() != "zip, png, tar.gz" {
		t.Fatalf("stored types = %q, %v", types, err)
	}
	for _, name := range []string{"world.zip", "WORLD.ZIP", "shot.final.png", "backup.tar.gz", "C:\\Users\\me\\world.zip"} {
		if _, err := f.svc.Create(ctx, f.ulli, name, 1); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"tool.exe", "world.zip.exe", "README", "zip", ".zip", "archive.gz", ""} {
		_, err := f.svc.Create(ctx, f.ulli, name, 1)
		if msg := wantRule(t, err, ErrTypeNotAllowed); msg != "This file type is not allowed here. Allowed: zip, png, tar.gz." {
			t.Errorf("%q: message = %q", name, msg)
		}
	}
	// The type is checked before anything is stored.
	var count int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM uploads WHERE filename LIKE '%exe'`).Scan(&count); err != nil || count != 1 {
		t.Errorf("uploads named *.exe = %d, %v; want only the one from before the list", count, err)
	}

	// An empty list opens uploads again.
	if err := f.svc.SetInstanceTypes(ctx, f.admin, "  "); err != nil {
		t.Fatal(err)
	}
	f.create(f.ulli, "tool.exe", 1)
}

func TestOnlyAdminsSetTheInstanceFileTypes(t *testing.T) {
	f := newFixture(t)
	for _, subject := range []authz.Subject{f.anon, f.viewer, f.ulli, f.mona} {
		if err := f.svc.SetInstanceTypes(ctx, subject, "zip"); !errors.Is(err, ErrForbidden) {
			t.Errorf("level %v: %v", subject.Level, err)
		}
	}
	if err := f.svc.SetInstanceTypes(ctx, f.admin, "zip"); err != nil {
		t.Fatal(err)
	}
	// A list that cannot be read changes nothing.
	var fields validation.Errors
	if err := f.svc.SetInstanceTypes(ctx, f.admin, "zip, image/png"); !errors.As(err, &fields) || fields["upload_types"] == "" {
		t.Errorf("unreadable list: %v", err)
	}
	if types, _ := f.svc.InstanceTypes(ctx); types.String() != "zip" {
		t.Errorf("types after a rejected change = %q", types)
	}
}

func TestBrokenStoredFileTypesDoNotOpenUploads(t *testing.T) {
	f := newFixture(t)
	if _, err := f.db.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, 'zip, <oops>', 1)`, SettingTypes); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(ctx, f.ulli, "tool.exe", 1); err == nil || errors.Is(err, ErrTypeNotAllowed) {
		t.Errorf("upload with an unreadable type list: %v, want a server error", err)
	}
}

func TestCategoryFileTypesReplaceTheInstanceList(t *testing.T) {
	f := newFixture(t)
	if err := f.svc.SetInstanceTypes(ctx, f.admin, "zip, png"); err != nil {
		t.Fatal(err)
	}
	minecraft := f.category(0, "Minecraft", "", "schematic, litematic")
	builds := f.category(minecraft, "Builds", "", "")
	pictures := f.category(0, "Pictures", "", "")

	for _, id := range []int64{minecraft, builds} {
		if _, err := f.svc.CreateIn(ctx, f.ulli, id, "castle.schematic", 1); err != nil {
			t.Errorf("category %d: %v", id, err)
		}
		_, err := f.svc.CreateIn(ctx, f.ulli, id, "castle.zip", 1)
		if msg := wantRule(t, err, ErrTypeNotAllowed); msg != "This file type is not allowed here. Allowed: schematic, litematic." {
			t.Errorf("category %d: message = %q", id, msg)
		}
	}
	if _, err := f.svc.CreateIn(ctx, f.ulli, pictures, "castle.schematic", 1); !errors.Is(err, ErrTypeNotAllowed) {
		t.Errorf("category without its own list: %v", err)
	}
	if _, err := f.svc.CreateIn(ctx, f.ulli, pictures, "castle.png", 1); err != nil {
		t.Errorf("category without its own list: %v", err)
	}
}

func TestQuotaPerRole(t *testing.T) {
	f := newFixture(t)
	f.setQuota(store.RoleUploader, 1000)

	first := f.create(f.ulli, "a.bin", 600)
	// An unfinished upload already holds its full size.
	_, err := f.svc.Create(ctx, f.ulli, "b.bin", 401)
	if msg := wantRule(t, err, ErrQuotaExceeded); msg != "Not enough storage left: 600 B of your 1000 B are in use." {
		t.Errorf("message = %q", msg)
	}
	second := f.create(f.ulli, "b.bin", 400) // exactly full
	if _, err := f.svc.Create(ctx, f.ulli, "c.bin", 1); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("one byte over a full quota: %v", err)
	}
	f.create(f.ulli, "empty.txt", 0) // an empty file needs no room

	if st, err := f.svc.Storage(ctx, f.ulli); err != nil || st.Used != 1000 || !st.Limited || st.Quota != 1000 || st.Left() != 0 {
		t.Errorf("storage = %+v, %v", st, err)
	}

	// The quota is per member, and per role.
	f.create(f.olga, "a.bin", 1000)
	f.create(f.mona, "a.bin", 5000)
	if st, _ := f.svc.Storage(ctx, f.mona); st.Limited || st.Used != 5000 {
		t.Errorf("moderator storage = %+v", st)
	}

	// Finishing an upload changes nothing; cancelling one frees its room.
	f.append(f.ulli, second.ID, 0, string(make([]byte, 400)))
	if _, err := f.svc.Create(ctx, f.ulli, "c.bin", 1); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("after finishing an upload: %v", err)
	}
	if err := f.svc.Cancel(ctx, f.ulli, first.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.svc.Storage(ctx, f.ulli); st.Used != 400 || st.Left() != 600 {
		t.Errorf("storage after cancelling = %+v", st)
	}
	f.create(f.ulli, "c.bin", 600)

	// A larger quota, or none, takes effect at once.
	f.setQuota(store.RoleUploader, 1500)
	f.create(f.ulli, "d.bin", 500)
	f.setQuota(store.RoleUploader, nil)
	f.create(f.ulli, "e.bin", 100000)
	// A smaller one never removes anything, it only stops new uploads.
	f.setQuota(store.RoleUploader, 10)
	if _, err := f.svc.Create(ctx, f.ulli, "f.bin", 1); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("under a lowered quota: %v", err)
	}
}

func TestQuotaFollowsTheRoleOfTheMember(t *testing.T) {
	f := newFixture(t)
	f.setQuota(store.RoleUploader, 100)
	f.setQuota("custom1", 5000)
	if _, err := f.svc.Create(ctx, f.ulli, "a.bin", 101); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("as uploader: %v", err)
	}
	if _, err := f.db.Exec(`UPDATE users SET role = 'custom1' WHERE id = ?`, f.ulli.UserID); err != nil {
		t.Fatal(err)
	}
	// The subject of a running session may still carry the old role: the
	// stored role decides.
	f.create(f.ulli, "a.bin", 101)
}
