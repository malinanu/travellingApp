package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// Versions count up per email, the newest is the head, and a save from a
// stale base is refused so two admins can't overwrite each other.
func TestEmailTemplateVersions(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	key := fmt.Sprintf("test.template.%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM email_template_versions WHERE email_key = $1`, key)
	})

	v1, err := store.AddEmailTemplateVersion(ctx, EmailTemplateVersion{Key: key, Blocks: map[string]string{"title": "Hi"}, Action: EmailTemplateEdit, Note: "first"}, 0)
	if err != nil || v1.Version != 1 || v1.Blocks["title"] != "Hi" {
		t.Fatalf("first save: %+v %v", v1, err)
	}
	if _, err := store.AddEmailTemplateVersion(ctx, EmailTemplateVersion{Key: key, Action: EmailTemplateEdit}, 0); !errors.Is(err, ErrEmailTemplateConflict) {
		t.Fatalf("stale save: got %v, want a conflict", err)
	}
	v2, err := store.AddEmailTemplateVersion(ctx, EmailTemplateVersion{Key: key, Action: EmailTemplateReset}, 1)
	if err != nil || v2.Version != 2 || len(v2.Blocks) != 0 {
		t.Fatalf("reset: %+v %v", v2, err)
	}
	from := 1
	v3, err := store.AddEmailTemplateVersion(ctx, EmailTemplateVersion{Key: key, Blocks: v1.Blocks, Action: EmailTemplateRestore, RestoredFrom: &from}, 2)
	if err != nil || v3.Version != 3 || v3.RestoredFrom == nil || *v3.RestoredFrom != 1 {
		t.Fatalf("restore: %+v %v", v3, err)
	}
	if _, err := store.AddEmailTemplateVersion(ctx, EmailTemplateVersion{Key: key, Action: "delete"}, 3); err == nil {
		t.Fatal("unknown action saved")
	}

	heads, err := store.EmailTemplateHeads(ctx)
	if err != nil || heads[key].Version != 3 || heads[key].Blocks["title"] != "Hi" {
		t.Fatalf("heads: %+v %v", heads[key], err)
	}
	list, err := store.EmailTemplateVersions(ctx, key, 2)
	if err != nil || len(list) != 2 || list[0].Version != 3 || list[1].Version != 2 {
		t.Fatalf("versions: %+v %v", list, err)
	}
	if got, err := store.EmailTemplateVersionByNumber(ctx, key, 1); err != nil || got.Note != "first" {
		t.Fatalf("version 1: %+v %v", got, err)
	}
	if _, err := store.EmailTemplateVersionByNumber(ctx, key, 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing version: %v", err)
	}
}
