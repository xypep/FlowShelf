package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/backup"
	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/web/templates"
)

// The page shows the schedule and the kept backups; "Back up now" makes one.
func TestBackupsPage(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.BackupInterval = 6 * time.Hour; c.BackupKeep = 3 })
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	entryWithFile(t, signedIn(t, srv, "ulli"), srv, games, "Iron farm", "public", "publish", false, "farm.txt", "one")
	admin := adminClient(t, srv)

	page := admin.get(templates.BackupsAdminPath).Body.String()
	for _, want := range []string{
		`aria-current="page">Backups</a>`, "A backup is made every 6 hours. The newest 3 backups are kept",
		">On</span>", "None yet", "Due now", filepath.Join(srv.cfg.DataDir, backup.DirName), "No backup yet.",
		"docker compose run --rm flowshelf restore-backup &lt;name&gt;", "Keep the secret key", ">Back up now</button>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("backups page lacks %q", want)
		}
	}

	rec := admin.post(templates.BackupsAdminPath, url.Values{})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != templates.BackupsAdminPath {
		t.Fatalf("back up now = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	list, err := srv.backups.List()
	if err != nil || len(list) != 1 || list[0].Info.Reason != backup.Manual || list[0].Info.Counts["entries"] != 1 || list[0].Info.Files != 1 {
		t.Fatalf("backups after the click: %+v, %v", list, err)
	}
	page = admin.get(templates.BackupsAdminPath).Body.String()
	for _, want := range []string{
		"Backup made.", "<code>" + list[0].Name + "</code>", "By hand", "1 entry, 1 file (3 B)", "just now", templates.FormatDateTime(list[0].Info.CreatedAt.Add(6 * time.Hour).Unix()),
		"restore-backup " + list[0].Name,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("backups page after the click lacks %q", want)
		}
	}

	// Others may neither look nor make one.
	mona := signedIn(t, srv, "mona")
	if rec := mona.post(templates.BackupsAdminPath, url.Values{}); rec.Code != http.StatusForbidden {
		t.Errorf("moderator backup = %d", rec.Code)
	}
	if list, _ := srv.backups.List(); len(list) != 1 {
		t.Errorf("%d backups after the refused request", len(list))
	}
}

func TestBackupsPageWhenOff(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.BackupInterval = 0 })
	page := adminClient(t, srv).get(templates.BackupsAdminPath).Body.String()
	for _, want := range []string{"Automatic backups are off. Set backup_interval in the config file", ">Off</span>"} {
		if !strings.Contains(page, want) {
			t.Errorf("backups page lacks %q", want)
		}
	}
	if strings.Contains(page, "Next backup") {
		t.Error("a next backup is named although backups are off")
	}
}

// Making backups by hand has a budget.
func TestBackupNowIsLimited(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	codes := []int{}
	for i := 0; i < 7; i++ {
		codes = append(codes, admin.post(templates.BackupsAdminPath, url.Values{}).Code)
	}
	if codes[5] != http.StatusSeeOther || codes[6] != http.StatusTooManyRequests {
		t.Errorf("codes = %v, want six backups and then 429", codes)
	}
}

// The background work makes the backup that was due while the server was
// stopped, and the cleanup keeps the files a backup needs.
func TestBackgroundMakesDueBackups(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	entry := entryWithFile(t, signedIn(t, srv, "ulli"), srv, games, "Iron farm", "public", "publish", false, "farm.txt", "kept by the backup")

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.RunBackground(ctx)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if list, _ := srv.backups.List(); len(list) == 1 {
			if list[0].Info.Reason != backup.Scheduled {
				t.Errorf("reason = %q", list[0].Info.Reason)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no backup after the start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	<-done

	// The entry goes and its file loses its last reference long ago.
	if _, err := srv.db.Exec(`DELETE FROM entries WHERE id = ?`, entry.entry); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.db.Exec(`UPDATE blobs SET refs = 0, unreferenced_since = 1`); err != nil {
		t.Fatal(err)
	}
	srv.housekeeping(context.Background())
	var hash string
	if err := srv.db.QueryRow(`SELECT hash FROM backup_files`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	path, err := srv.files.Path(hash)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "kept by the backup" {
		t.Errorf("file of the backup after the cleanup: %q, %v", body, err)
	}
}
