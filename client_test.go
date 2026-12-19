package pocketuni_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/pocketunitest"
)

func TestClientLoginSessionStoreAndAutoReloginPreservesDevice(t *testing.T) {
	state := &pocketunitest.State{
		UnauthorizedOnce: true,
		List: []pocketuni.ActivityListItem{
			{ID: 1, Name: "测试活动", StatusName: "已结束"},
		},
	}
	server := pocketunitest.NewServer(t, state)
	store := pocketuni.NewMemorySessionStore()

	var (
		mu       sync.Mutex
		sessions []pocketuni.Session
	)
	client := pocketuni.NewClient(pocketuni.Config{
		BaseURL:      server.URL,
		Device:       "android",
		SessionStore: store,
		OnSessionChange: func(s pocketuni.Session) {
			mu.Lock()
			sessions = append(sessions, s)
			mu.Unlock()
		},
	})
	defer client.Close()

	ctx := context.Background()
	if _, err := client.Login(ctx, pocketuni.LoginRequest{
		UserName: "20250001",
		Password: "secret",
		SID:      pocketunitest.DefaultSID,
		Device:   "android",
		Type:     2,
	}); err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	restoredClient := pocketuni.NewClient(pocketuni.Config{
		BaseURL:      server.URL,
		SessionStore: store,
	})
	loaded, err := restoredClient.RestoreSession(ctx)
	if err != nil || !loaded {
		t.Fatalf("RestoreSession failed: loaded=%v err=%v", loaded, err)
	}
	if restoredClient.Session().Device != "android" || restoredClient.Token() != pocketunitest.DefaultToken {
		t.Fatalf("unexpected restored session: %+v", restoredClient.Session())
	}

	result, err := client.ListActivities(ctx, pocketuni.ActivityListQuery{Page: 1, Limit: 1})
	if err != nil {
		t.Fatalf("ListActivities failed: %v", err)
	}
	if len(result.List) != 1 || result.List[0].ID != 1 {
		t.Fatalf("unexpected list result: %+v", result)
	}

	state.Mu.Lock()
	loginCount := state.LoginCount
	loginReqs := append([]pocketuni.LoginRequest(nil), state.LoginRequests...)
	state.Mu.Unlock()
	if loginCount != 2 {
		t.Fatalf("expected auto relogin, loginCount=%d", loginCount)
	}
	if loginReqs[1].Device != "android" || loginReqs[1].Type != 2 {
		t.Fatalf("relogin lost device/type: %+v", loginReqs[1])
	}

	mu.Lock()
	changeCount := len(sessions)
	mu.Unlock()
	if changeCount < 2 {
		t.Fatalf("expected OnSessionChange callbacks, got %d", changeCount)
	}

	if err := client.Logout(ctx); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	if client.IsLoggedIn() {
		t.Fatalf("expected logged out client")
	}
	saved, _ := store.Load(ctx)
	if saved.Valid() {
		t.Fatalf("expected session store cleared after logout, got %+v", saved)
	}
}

func TestLoginMobileVerificationRequiredPreservesResult(t *testing.T) {
	state := &pocketunitest.State{RequireMobileCheck: true}
	server := pocketunitest.NewServer(t, state)
	client := pocketuni.NewClient(pocketuni.Config{BaseURL: server.URL})

	_, err := client.Login(context.Background(), pocketuni.LoginRequest{
		UserName: "20250001",
		Password: "secret",
		SID:      pocketunitest.DefaultSID,
	})
	var verifyErr *pocketuni.MobileVerificationRequiredError
	if !errors.As(err, &verifyErr) {
		t.Fatalf("expected MobileVerificationRequiredError, got %v", err)
	}
	if verifyErr.Result == nil || verifyErr.Result.MobileLogin.Phone != "138****0000" {
		t.Fatalf("expected preserved mobileLogin result, got %+v", verifyErr.Result)
	}
	if client.IsLoggedIn() {
		t.Fatalf("session must not be active when mobile verification is required")
	}
}

func TestCalibrateTimeUpdatesSignerTimestamp(t *testing.T) {
	localNow := time.Unix(1700000000, 0)
	serverNow := int64(1700000060)
	state := &pocketunitest.State{ServerTimestamp: serverNow}
	server := pocketunitest.NewServer(t, state)

	client := pocketuni.NewClient(pocketuni.Config{
		BaseURL: server.URL,
		Now:     func() time.Time { return localNow },
	})
	ctx := context.Background()
	if _, err := client.Login(ctx, pocketuni.LoginRequest{
		UserName: "user",
		Password: "pass",
		SID:      pocketunitest.DefaultSID,
	}); err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	offset, err := client.CalibrateTime(ctx)
	if err != nil {
		t.Fatalf("CalibrateTime failed: %v", err)
	}
	if offset < 59*time.Second || offset > 61*time.Second {
		t.Fatalf("unexpected clock offset: %s", offset)
	}
	offset2, err := client.CalibrateTime(ctx)
	if err != nil {
		t.Fatalf("second CalibrateTime failed: %v", err)
	}
	if offset2 != offset {
		t.Fatalf("CalibrateTime not idempotent: first=%s second=%s", offset, offset2)
	}

	if _, err := client.JoinRaw(ctx, 100); err != nil {
		t.Fatalf("JoinRaw failed: %v", err)
	}
	state.Mu.Lock()
	attempts := append([]pocketunitest.JoinCall(nil), state.JoinAttempts...)
	state.Mu.Unlock()
	if len(attempts) != 1 {
		t.Fatalf("expected 1 join attempt, got %d", len(attempts))
	}
	payload, err := pocketuni.DecryptSign(attempts[0].Sign, nil)
	if err != nil {
		t.Fatalf("DecryptSign failed: %v", err)
	}
	ts, _ := strconv.ParseInt(payload.Timestamp, 10, 64)
	if ts != serverNow {
		t.Fatalf("expected calibrated X-Sign timestamp %d, got %d", serverNow, ts)
	}
}

func TestNewClientEValidation(t *testing.T) {
	if _, err := pocketuni.NewClientE(pocketuni.Config{BaseURL: "://bad-url"}); err == nil {
		t.Fatalf("expected error for invalid base_url")
	}
	if _, err := pocketuni.NewClientE(pocketuni.Config{ProxyURL: "not-a-proxy"}); err == nil {
		t.Fatalf("expected error for invalid proxy")
	}
	if _, err := pocketuni.NewClientE(pocketuni.Config{ExtraCAPEMs: []string{"invalid-pem"}}); err == nil {
		t.Fatalf("expected error for invalid pem")
	}
}

func TestNewClientNeverNilOnInvalidBaseURL(t *testing.T) {
	client := pocketuni.NewClient(pocketuni.Config{BaseURL: "://bad-url"})
	if client == nil {
		t.Fatalf("NewClient must never return nil on invalid BaseURL")
	}
	defer client.Close()
	if got := client.BaseURL(); got != pocketuni.DefaultBaseURL {
		t.Fatalf("expected fallback BaseURL=%q, got %q", pocketuni.DefaultBaseURL, got)
	}
}

func TestAutoReloginPreservesMobileVerificationAndRealError(t *testing.T) {
	t.Run("mobile_verification", func(t *testing.T) {
		state := &pocketunitest.State{}
		server := pocketunitest.NewServer(t, state)
		client := pocketunitest.NewLoggedInClient(t, server.URL)
		defer client.Close()

		state.Mu.Lock()
		state.UnauthorizedOnce = true
		state.RequireMobileCheck = true
		state.Mu.Unlock()

		_, err := client.ListActivities(context.Background(), pocketuni.ActivityListQuery{Page: 1, Limit: 1})
		var verifyErr *pocketuni.MobileVerificationRequiredError
		if !errors.As(err, &verifyErr) {
			t.Fatalf("expected MobileVerificationRequiredError on relogin, got %v", err)
		}
		if verifyErr.Result == nil || verifyErr.Result.MobileLogin.Phone != "138****0000" {
			t.Fatalf("expected mobile verification detail preserved, got %+v", verifyErr.Result)
		}
	})

	t.Run("relogin_failure_wrapped", func(t *testing.T) {
		var loginCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/uc/user/login":
				if loginCalls.Add(1) == 1 {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"code":    0,
						"message": "成功",
						"data": map[string]any{
							"token":    "tok1",
							"sid":      pocketunitest.DefaultSID,
							"deadline": time.Now().Add(time.Hour).Unix(),
						},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":    500,
					"message": "密码已更改",
					"data":    map[string]any{},
				})
			case "/apis/activity/list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":    401,
					"message": "Please Login",
					"data":    map[string]any{},
				})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		client := pocketuni.NewClient(pocketuni.Config{BaseURL: srv.URL})
		defer client.Close()
		if _, err := client.Login(context.Background(), pocketuni.LoginRequest{
			UserName: "u",
			Password: "p",
			SID:      pocketunitest.DefaultSID,
		}); err != nil {
			t.Fatalf("initial Login failed: %v", err)
		}

		_, err := client.ListActivities(context.Background(), pocketuni.ActivityListQuery{Page: 1, Limit: 1})
		if err == nil {
			t.Fatalf("expected error on 401 + failed relogin")
		}
		if !errors.Is(err, pocketuni.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized in error chain, got %v", err)
		}
		if !strings.Contains(err.Error(), "密码已更改") {
			t.Fatalf("expected relogin failure message preserved, got %v", err)
		}
	})
}

func TestLogoutPreventsInFlightReloginResurrection(t *testing.T) {
	var loginCalls atomic.Int32
	reloginEntered := make(chan struct{})
	releaseRelogin := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/uc/user/login":
			n := loginCalls.Add(1)
			if n == 2 {
				close(reloginEntered)
				<-releaseRelogin
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"message": "成功",
				"data": map[string]any{
					"token":    "tok_" + strconv.Itoa(int(n)),
					"sid":      pocketunitest.DefaultSID,
					"deadline": time.Now().Add(time.Hour).Unix(),
				},
			})
		case "/uc/user/exit":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"message": "退出成功",
				"data":    map[string]any{},
			})
		case "/apis/activity/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    401,
				"message": "Please Login",
				"data":    map[string]any{},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := pocketuni.NewMemorySessionStore()
	client := pocketuni.NewClient(pocketuni.Config{
		BaseURL:      srv.URL,
		SessionStore: store,
	})
	defer client.Close()

	ctx := context.Background()
	if _, err := client.Login(ctx, pocketuni.LoginRequest{
		UserName: "u",
		Password: "p",
		SID:      pocketunitest.DefaultSID,
	}); err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	reqDone := make(chan error, 1)
	go func() {
		_, err := client.ListActivities(ctx, pocketuni.ActivityListQuery{Page: 1, Limit: 1})
		reqDone <- err
	}()

	select {
	case <-reloginEntered:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for auto relogin")
	}

	if err := client.Logout(ctx); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	close(releaseRelogin)

	select {
	case err := <-reqDone:
		if !errors.Is(err, pocketuni.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized after concurrent logout, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for in-flight request")
	}

	if client.IsLoggedIn() || client.Token() != "" {
		t.Fatalf("session resurrected after Logout: token=%q loggedIn=%v", client.Token(), client.IsLoggedIn())
	}
	saved, _ := store.Load(ctx)
	if saved.Valid() {
		t.Fatalf("session store resurrected after Logout: %+v", saved)
	}
}

type failingSaveStore struct{}

func (failingSaveStore) Load(context.Context) (pocketuni.Session, error) {
	return pocketuni.Session{}, nil
}
func (failingSaveStore) Save(context.Context, pocketuni.Session) error {
	return errors.New("disk full")
}
func (failingSaveStore) Clear(context.Context) error { return nil }

func TestLoginPersistFailureDoesNotMutateMemory(t *testing.T) {
	srv := pocketunitest.NewServer(t, &pocketunitest.State{})
	client := pocketuni.NewClient(pocketuni.Config{
		BaseURL:      srv.URL,
		SessionStore: failingSaveStore{},
	})
	defer client.Close()

	_, err := client.Login(context.Background(), pocketuni.LoginRequest{
		UserName: "u",
		Password: "p",
		SID:      pocketunitest.DefaultSID,
	})
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("expected persist error, got %v", err)
	}
	if client.IsLoggedIn() || client.Token() != "" {
		t.Fatalf("memory session must not be committed when Save fails: %+v", client.Session())
	}
}

func TestAll35EndpointsCoverage(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		List: []pocketuni.ActivityListItem{{ID: 42, Name: "示例活动"}},
		Details: map[int64]pocketuni.ActivityDetail{
			42: pocketunitest.MockDetail("示例活动", now.Add(-time.Hour), now.Add(time.Hour), "join"),
		},
		Materials: map[int64][]pocketuni.JoinMaterialField{
			42: {{ID: 7, Title: "姓名", Type: 1, Must: 1}},
		},
	}
	server := pocketunitest.NewServer(t, state)
	client := pocketunitest.NewLoggedInClient(t, server.URL)
	ctx := context.Background()

	if schools, err := client.ListSchools(ctx); err != nil || len(schools) != 2 {
		t.Fatalf("ListSchools failed: %v %+v", err, schools)
	}
	if found, err := client.FindSchools(ctx, "csdx"); err != nil || len(found) != 1 {
		t.Fatalf("FindSchools failed: %v %+v", err, found)
	}
	if resolved, err := client.ResolveSchool(ctx, "测试大学"); err != nil || resolved.ID != pocketunitest.DefaultSID {
		t.Fatalf("ResolveSchool failed: %v %+v", err, resolved)
	}
	if _, err := client.CurrentUser(ctx); err != nil {
		t.Fatalf("CurrentUser failed: %v", err)
	}
	if info, err := client.GetSchoolInfo(ctx); err != nil || info.Name != "测试大学" {
		t.Fatalf("GetSchoolInfo failed: %v %+v", err, info)
	}
	if enabled, err := client.IsModuleEnabled(ctx, "activity_exit_audit"); err != nil || !enabled {
		t.Fatalf("IsModuleEnabled failed: enabled=%v err=%v", enabled, err)
	}
	if _, err := client.ServerTime(ctx); err != nil {
		t.Fatalf("ServerTime failed: %v", err)
	}
	if stats, err := client.GetUserHomeStats(ctx); err != nil || !stats.ShowAddEvent.Bool() {
		t.Fatalf("GetUserHomeStats failed: %v %+v", err, stats)
	}

	if _, err := client.ListActivities(ctx, pocketuni.ActivityListQuery{Page: 1, Limit: 10}); err != nil {
		t.Fatalf("ListActivities failed: %v", err)
	}
	if filters, err := client.GetActivityFilters(ctx, 0); err != nil || len(filters) == 0 {
		t.Fatalf("GetActivityFilters failed: %v", err)
	}
	if detail, err := client.GetActivity(ctx, 42); err != nil || detail.BaseInfo.Name != "示例活动" {
		t.Fatalf("GetActivity failed: %v", err)
	}
	if _, err := client.GetActivity(ctx, 999); !func() bool {
		apiErr, ok := pocketuni.AsAPIError(err)
		return ok && apiErr.Code == 9405
	}() {
		t.Fatalf("expected APIError 9405, got %v", err)
	}
	if basic, err := client.GetActivityBasic(ctx, 42); err != nil || basic.ID != 42 {
		t.Fatalf("GetActivityBasic failed: %v", err)
	}
	if _, err := client.JoinActivity(ctx, 42); !func() bool {
		var reqErr *pocketuni.MaterialsRequiredError
		return errors.As(err, &reqErr) && len(reqErr.Fields) == 1
	}() {
		t.Fatalf("expected MaterialsRequiredError, got %v", err)
	}
	if res, err := client.JoinActivity(ctx, 42, pocketuni.MaterialAnswer{Mid: 7, TextVal: "张三"}); err != nil || res.Message != "报名成功" {
		t.Fatalf("JoinActivity failed: %v %+v", err, res)
	}
	if _, err := client.CancelJoin(ctx, 42); err != nil {
		t.Fatalf("CancelJoin failed: %v", err)
	}
	if _, err := client.CancelJoinApplication(ctx, 42, "课程冲突"); err != nil {
		t.Fatalf("CancelJoinApplication failed: %v", err)
	}
	if _, err := client.CollectActivity(ctx, 42); err != nil {
		t.Fatalf("CollectActivity failed: %v", err)
	}
	if _, err := client.UncollectActivity(ctx, 42); err != nil {
		t.Fatalf("UncollectActivity failed: %v", err)
	}
	if _, err := client.ListCollectedActivities(ctx, 1, 10); err != nil {
		t.Fatalf("ListCollectedActivities failed: %v", err)
	}
	if _, err := client.ListMyActivities(ctx, 1, 10); err != nil {
		t.Fatalf("ListMyActivities failed: %v", err)
	}
	if _, err := client.ListMyManagedActivities(ctx, 1, 10, 0); err != nil {
		t.Fatalf("ListMyManagedActivities failed: %v", err)
	}
	if items, err := client.ListCanSignActivities(ctx); err != nil || len(items) != 1 {
		t.Fatalf("ListCanSignActivities failed: %v", err)
	}
	if _, err := client.GetTodoHome(ctx); err != nil {
		t.Fatalf("GetTodoHome failed: %v", err)
	}
	if _, err := client.ListSignInTodo(ctx, 1, 10); err != nil {
		t.Fatalf("ListSignInTodo failed: %v", err)
	}
	if _, err := client.ListSignOutTodo(ctx, 1, 10); err != nil {
		t.Fatalf("ListSignOutTodo failed: %v", err)
	}
	if _, err := client.ListActivityNews(ctx, 42, 1, 10); err != nil {
		t.Fatalf("ListActivityNews failed: %v", err)
	}
	if _, err := client.ListActivityMembers(ctx, 42, 1, 10); err != nil {
		t.Fatalf("ListActivityMembers failed: %v", err)
	}
	if _, err := client.ListActivityEvaluates(ctx, 42, 1, 10); err != nil {
		t.Fatalf("ListActivityEvaluates failed: %v", err)
	}
	if _, err := client.SubmitActivityEvaluate(ctx, pocketuni.ActivityEvaluateRequest{ActivityID: 42, Star: 5, Content: "不错"}); err != nil {
		t.Fatalf("SubmitActivityEvaluate failed: %v", err)
	}

	if overview, err := client.GetCreditOverview(ctx, pocketuni.CreditFilter{Year: 2026}); err != nil || overview.TotalCredit != 10.5 {
		t.Fatalf("GetCreditOverview failed: %v %+v", err, overview)
	}
	if _, err := client.GetCreditActivityModules(ctx, 0, 2026); err != nil {
		t.Fatalf("GetCreditActivityModules failed: %v", err)
	}
	if _, err := client.GetCreditApplyModules(ctx, 0, 2026); err != nil {
		t.Fatalf("GetCreditApplyModules failed: %v", err)
	}
	if hist, err := client.ListCreditActivities(ctx, pocketuni.CreditHistoryQuery{Page: 1, Limit: 10}); err != nil || len(hist.List) != 1 {
		t.Fatalf("ListCreditActivities failed: %v", err)
	}
	if applyHist, err := client.ListCreditApplies(ctx, pocketuni.CreditHistoryQuery{Page: 1, Limit: 10}); err != nil || len(applyHist.List) != 1 {
		t.Fatalf("ListCreditApplies failed: %v", err)
	}
	if raw, err := client.Raw(ctx, pocketuni.RawRequest{
		Method: http.MethodGet,
		Path:   "/apis/system/time",
	}); err != nil || len(raw) == 0 {
		t.Fatalf("Raw failed: %v %s", err, raw)
	}
}
