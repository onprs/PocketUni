package pocketuni

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// TestLiveEnv 使用当前目录 .env 中的真实账号验证登录、读取接口与 X-Sign。
// 默认跳过，设置 POCKETUNI_LIVE=1 后运行。
func TestLiveEnv(t *testing.T) {
	if os.Getenv("POCKETUNI_LIVE") != "1" {
		t.Skip("设置 POCKETUNI_LIVE=1 后运行真实账号验证")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	creds, err := LoadCredentials("")
	if err != nil {
		t.Fatalf("LoadCredentials failed: %v", err)
	}
	if creds.Username == "" || creds.Password == "" {
		t.Fatalf("missing credentials in .env")
	}
	client := NewClient(Config{})
	if creds.SchoolID == 0 {
		if creds.School == "" {
			t.Fatalf("missing school in .env")
		}
		school, err := client.ResolveSchool(ctx, creds.School)
		if err != nil {
			t.Fatalf("ResolveSchool failed: %v", err)
		}
		creds.SchoolID = school.ID
	}
	if _, err := client.Login(ctx, LoginRequest{
		UserName: creds.Username,
		Password: creds.Password,
		SID:      creds.SchoolID,
	}); err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	user, err := client.CurrentUser(ctx)
	if err != nil {
		t.Fatalf("CurrentUser failed: %v", err)
	}
	list, err := client.ListActivities(ctx, ActivityListQuery{Page: 1, Limit: 1})
	if err != nil {
		t.Fatalf("ListActivities failed: %v", err)
	}
	filters, err := client.GetActivityFilters(ctx, 0)
	if err != nil {
		t.Fatalf("GetActivityFilters failed: %v", err)
	}
	overview, err := client.GetCreditOverview(ctx)
	if err != nil {
		t.Fatalf("GetCreditOverview failed: %v", err)
	}
	if _, err := client.GetCreditActivityModules(ctx, 0, 0); err != nil {
		t.Fatalf("GetCreditActivityModules failed: %v", err)
	}
	if _, err := client.ServerTime(ctx); err != nil {
		t.Fatalf("ServerTime failed: %v", err)
	}

	// 使用不存在的活动验证 Go 实现的 X-Sign 能被服务端接受且无状态副作用。
	_, err = client.JoinRaw(ctx, 1)
	apiErr, ok := AsAPIError(err)
	if !ok || apiErr.Code != 9405 {
		t.Fatalf("X-Sign live check failed, expected code 9405, got %v", err)
	}
	if errors.Is(err, ErrUnauthorized) {
		t.Fatalf("unexpected unauthorized error: %v", err)
	}
	t.Logf("live ok: userId=%d activities=%d filters=%d totalCredit=%g serverSynced",
		user.ID, list.PageInfo.Count, len(filters), overview.TotalCredit)
}
