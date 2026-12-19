package sessionfile

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	pocketuni "github.com/onprs/PocketUni"
)

func TestStoreSaveLoadClear(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nested", "session.json")
	store := New(path)

	empty, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load missing file failed: %v", err)
	}
	if empty.Valid() {
		t.Fatalf("expected invalid empty session, got %+v", empty)
	}

	want := pocketuni.Session{
		Token:    "tok_abc",
		SID:      123456,
		Deadline: 1800000000,
		Device:   "android",
	}
	if err := store.Save(ctx, want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	got, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got != want {
		t.Fatalf("session mismatch: got=%+v want=%+v", got, want)
	}
	if err := store.Clear(ctx); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	afterClear, err := store.Load(ctx)
	if err != nil || afterClear.Valid() {
		t.Fatalf("expected cleared session, got %+v err=%v", afterClear, err)
	}
}

func TestStoreBaseURLIsolationAndLegacyCompat(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "session.json")

	storeA := NewForBaseURL(path, "https://env-a.example.com/")
	storeASame := NewForBaseURL(path, "https://env-a.example.com")
	storeB := NewForBaseURL(path, "https://env-b.example.com")

	want := pocketuni.Session{Token: "tok_env_a", SID: 42, Deadline: 1900000000, Device: "web"}
	if err := storeA.Save(ctx, want); err != nil {
		t.Fatalf("Save env-a failed: %v", err)
	}
	gotSame, err := storeASame.Load(ctx)
	if err != nil || gotSame != want {
		t.Fatalf("expected normalized baseURL match, got=%+v err=%v", gotSame, err)
	}
	gotB, err := storeB.Load(ctx)
	if err != nil || gotB.Valid() {
		t.Fatalf("expected empty session for different baseURL, got=%+v err=%v", gotB, err)
	}

	// 验证向后兼容旧版裸 Session JSON。
	legacyPath := filepath.Join(t.TempDir(), "legacy.json")
	rawLegacy, _ := json.Marshal(want)
	if err := os.WriteFile(legacyPath, rawLegacy, 0o600); err != nil {
		t.Fatalf("write legacy session failed: %v", err)
	}
	gotLegacy, err := NewForBaseURL(legacyPath, "https://env-a.example.com").Load(ctx)
	if err != nil || gotLegacy != want {
		t.Fatalf("expected legacy session compatibility, got=%+v err=%v", gotLegacy, err)
	}
}
