package envcfg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFromDotEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "custom.env")
	content := "\ufeff# 账号配置\r\n" +
		"school=\"测试大学\"\r\n" +
		"export username='20250001'\r\n" +
		"password=\"p@ss #word\"\r\n" +
		"schoolId=12345 # 学校 ID\r\n" +
		"device=android\r\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	creds, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if creds.School != "测试大学" || creds.Username != "20250001" || creds.Password != "p@ss #word" || creds.SchoolID != 12345 || creds.Device != "android" {
		t.Fatalf("unexpected credentials: %+v", creds)
	}
}

func TestLoadEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("school=旧学校\nusername=old\npassword=oldpass\ndevice=pc\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	t.Setenv("POCKETUNI_SCHOOL", "新学校")
	t.Setenv("POCKETUNI_USERNAME", "newuser")
	t.Setenv("POCKETUNI_PASSWORD", "newpass")
	t.Setenv("POCKETUNI_SCHOOL_ID", "98765")
	t.Setenv("POCKETUNI_DEVICE", "ios")
	creds, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if creds.School != "新学校" || creds.Username != "newuser" || creds.Password != "newpass" || creds.SchoolID != 98765 || creds.Device != "ios" {
		t.Fatalf("unexpected credentials: %+v", creds)
	}
}
