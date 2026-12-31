package config

import "testing"

func TestConfig(t *testing.T) {
	for _, k := range []string{"BOT_TOKEN", "OWNER_USER_ID", "MASTER_KEY", "DB_PATH", "DEFAULT_MODEL"} {
		t.Setenv(k, "")
	}
	if _, e := Load(); e == nil {
		t.Fatal("missing token")
	}
	t.Setenv("BOT_TOKEN", "offline")
	t.Setenv("OWNER_USER_ID", "5")
	c, e := Load()
	if e != nil || c.Master != nil || c.Owner != 5 || c.Path == "" {
		t.Fatal("no AI mode", e)
	}
	t.Setenv("MASTER_KEY", "invalid")
	if _, e = Load(); e == nil {
		t.Fatal("invalid master")
	}
}
