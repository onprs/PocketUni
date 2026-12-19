package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/internal/sessionfile"
	"github.com/onprs/PocketUni/pocketunitest"
)

func writeTestEnv(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	content := "school=测试大学\nusername=20250001\npassword=secret\ndevice=android\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write test env: %v", err)
	}
	return path
}

func TestCLIVersionAndSchools(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"version", "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("version failed: %v", err)
	}
	var ver map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &ver); err != nil {
		t.Fatalf("invalid version json: %v (%s)", err, stdout.String())
	}
	if ver["version"] == "" {
		t.Fatalf("missing version field: %+v", ver)
	}

	server := pocketunitest.NewServer(t, &pocketunitest.State{})
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"schools", "--base-url", server.URL, "--no-session", "--query", "测试", "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("schools failed: %v", err)
	}
	var schools []pocketuni.School
	if err := json.Unmarshal(stdout.Bytes(), &schools); err != nil {
		t.Fatalf("invalid schools json: %v", err)
	}
	if len(schools) != 1 || schools[0].Name != "测试大学" {
		t.Fatalf("unexpected schools: %+v", schools)
	}
}

func TestCLILoginSessionCacheReuseAndLogout(t *testing.T) {
	state := &pocketunitest.State{
		List: []pocketuni.ActivityListItem{{ID: 100, Name: "缓存验证活动", StatusName: "未开始"}},
	}
	server := pocketunitest.NewServer(t, state)
	envPath := writeTestEnv(t)
	sessionPath := filepath.Join(t.TempDir(), "session.json")

	var stdout, stderr bytes.Buffer
	if err := run([]string{"login", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("login failed: %v", err)
	}
	stdout.Reset()
	if err := run([]string{"activities", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("activities failed: %v", err)
	}
	state.Mu.Lock()
	loginCount := state.LoginCount
	reqDevice := state.LoginRequests[0].Device
	state.Mu.Unlock()
	if loginCount != 1 {
		t.Fatalf("expected session reuse (loginCount=1), got %d", loginCount)
	}
	if reqDevice != "android" {
		t.Fatalf("expected device from .env (android), got %q", reqDevice)
	}

	stdout.Reset()
	if err := run([]string{"logout", "--base-url", server.URL, "--session", sessionPath}, &stdout, &stderr); err != nil {
		t.Fatalf("logout failed: %v", err)
	}
	if _, err := os.Stat(sessionPath); !os.IsNotExist(err) {
		t.Fatalf("expected session file removed after logout, stat err=%v", err)
	}
}

func TestCLIActivityJoinCancelCreditAndGrab(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			42: pocketunitest.MockDetail("测试讲座", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	server := pocketunitest.NewServer(t, state)
	envPath := writeTestEnv(t)
	sessionPath := filepath.Join(t.TempDir(), "session.json")

	cases := [][]string{
		{"activity", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--basic", "42"},
		{"join", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "42"},
		{"cancel", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "42"},
		{"cancel-apply", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--reason", "时间冲突", "42"},
		{"my", "--base-url", server.URL, "--env", envPath, "--session", sessionPath},
		{"credit", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--details"},
		{"grab", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--id", "42", "--dry-run", "--once", "--json"},
	}

	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err != nil {
			t.Fatalf("cmd %v failed: %v (stderr=%s)", args[0], err, stderr.String())
		}
		if strings.TrimSpace(stdout.String()) == "" {
			t.Fatalf("cmd %v produced empty stdout", args[0])
		}
	}
}

func TestCLIInvalidBaseURLReturnsErrorWithoutPanic(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"schools", "--base-url", "://bad-url", "--no-session"}, &stdout, &stderr); err == nil {
		t.Fatalf("expected error for invalid --base-url")
	}
}

func TestCLIRevokedSessionCacheAutoRecovers(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Token: "tok_fresh",
		List:  []pocketuni.ActivityListItem{{ID: 100, Name: "自恢复活动", StatusName: "未开始"}},
		Details: map[int64]pocketuni.ActivityDetail{
			42: pocketunitest.MockDetail("自恢复抢报活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	server := pocketunitest.NewServer(t, state)
	envPath := writeTestEnv(t)
	sessionPath := filepath.Join(t.TempDir(), "session.json")

	// 写入服务端已吊销但未到 deadline 的缓存令牌。
	store := sessionfile.NewForBaseURL(sessionPath, server.URL)
	if err := store.Save(context.Background(), pocketuni.Session{
		Token:    "tok_revoked",
		SID:      pocketunitest.DefaultSID,
		Deadline: time.Now().Add(time.Hour).Unix(),
		Device:   "android",
	}); err != nil {
		t.Fatalf("seed stale session failed: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"activities", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("activities did not recover from revoked cache: %v (stderr=%s)", err, stderr.String())
	}

	// 再次写入吊销令牌，验证 grab 命令预检同样自动回退重登。
	if err := store.Save(context.Background(), pocketuni.Session{
		Token:    "tok_revoked_2",
		SID:      pocketunitest.DefaultSID,
		Deadline: time.Now().Add(time.Hour).Unix(),
		Device:   "android",
	}); err != nil {
		t.Fatalf("seed second stale session failed: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"grab", "--base-url", server.URL, "--env", envPath, "--session", sessionPath, "--id", "42", "--dry-run", "--once", "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("grab did not recover from revoked cache: %v (stderr=%s)", err, stderr.String())
	}

	state.Mu.Lock()
	loginCount := state.LoginCount
	state.Mu.Unlock()
	if loginCount != 2 {
		t.Fatalf("expected 2 fallback logins (activities + grab), got %d", loginCount)
	}
}
