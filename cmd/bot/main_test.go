package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineCheck(t *testing.T) {
	t.Setenv("BOT_TOKEN", "")
	t.Setenv("OWNER_USER_ID", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "bot.db")
	t.Setenv("DB_PATH", path)
	if run() {
		t.Fatal("must require credentials")
	}
	if err := check(path); err != nil {
		t.Fatal(err)
	}
	if names, err := os.ReadDir(dir); err != nil || len(names) > 0 {
		t.Fatal("offline check left files behind", names, err)
	}
}
