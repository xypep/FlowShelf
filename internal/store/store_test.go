package store_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
)

func TestSettingsRoundTrip(t *testing.T) {
	conn := testutil.NewDB(t)
	q := store.New(conn)
	ctx := context.Background()

	if _, err := q.GetSetting(ctx, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing key: err = %v, want sql.ErrNoRows", err)
	}
	if err := q.UpsertSetting(ctx, store.UpsertSettingParams{Key: "site_name", Value: "Shelf", UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertSetting(ctx, store.UpsertSettingParams{Key: "site_name", Value: "FlowShelf", UpdatedAt: 2}); err != nil {
		t.Fatal(err)
	}
	got, err := q.GetSetting(ctx, "site_name")
	if err != nil || got != "FlowShelf" {
		t.Fatalf("GetSetting = %q, %v; want updated value", got, err)
	}
	all, err := q.ListSettings(ctx)
	if err != nil || len(all) != 1 || all[0].UpdatedAt != 2 {
		t.Fatalf("ListSettings = %+v, %v", all, err)
	}
	if err := q.DeleteSetting(ctx, "site_name"); err != nil {
		t.Fatal(err)
	}
	if all, _ := q.ListSettings(ctx); len(all) != 0 {
		t.Fatalf("setting not deleted: %+v", all)
	}
}
