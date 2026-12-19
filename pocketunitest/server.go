// Package pocketunitest 提供覆盖全部 35 个已验证接口的 PocketUni Mock HTTP 服务端，用于集成测试与外部调试。
package pocketunitest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
)

const (
	DefaultToken = "tok123"
	DefaultSID   = int64(208754666766336)
)

// JoinCall 记录一次报名请求。
type JoinCall struct {
	At         time.Time
	ActivityID int64
	Sign       string
}

// State 控制 Mock 服务端的返回数据与故障注入。
type State struct {
	Mu                  sync.Mutex
	Token               string
	SID                 int64
	LoginCount          int
	LoginRequests       []pocketuni.LoginRequest
	RequireMobileCheck  bool
	UnauthorizedOnce    bool
	FailJoinFirst       int
	FailMessage         string
	ServerTimestamp     int64
	SignClient          string
	SignKey             []byte
	Schools             []pocketuni.School
	List                []pocketuni.ActivityListItem
	Details             map[int64]pocketuni.ActivityDetail
	Materials           map[int64][]pocketuni.JoinMaterialField
	JoinAttempts        []JoinCall
	MaterialSubmissions []map[string]any
	SignErrors          []string
	LastAuthHeader      string
	LastPath            string
	CancelReasons       []string
	Evaluations         []pocketuni.ActivityEvaluateRequest
	CollectedIDs        []int64
	UncollectedIDs      []int64
	LogoutCount         int
}

// NewServer 启动覆盖全部 35 个接口的 Mock HTTP 服务器并在测试结束时自动关闭。
func NewServer(t testing.TB, state *State) *httptest.Server {
	t.Helper()
	if state == nil {
		state = &State{}
	}
	if state.Token == "" {
		state.Token = DefaultToken
	}
	if state.SID == 0 {
		state.SID = DefaultSID
	}
	if state.Details == nil {
		state.Details = map[int64]pocketuni.ActivityDetail{}
	}
	if state.Materials == nil {
		state.Materials = map[int64][]pocketuni.JoinMaterialField{}
	}
	if state.FailMessage == "" {
		state.FailMessage = "报名未开始"
	}
	if len(state.Schools) == 0 {
		state.Schools = []pocketuni.School{
			{ID: state.SID, Name: "测试大学", Short: "CSDX", CasURL: "https://cas.example.edu"},
			{ID: 208754666766337, Name: "示范理工学院", Short: "SFLG"},
		}
	}

	writeEnvelope := func(w http.ResponseWriter, code int, message string, data any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":    code,
			"message": message,
			"data":    data,
		})
	}

	requireAuth := func(w http.ResponseWriter, r *http.Request) bool {
		state.Mu.Lock()
		token := state.Token
		sid := state.SID
		state.LastAuthHeader = r.Header.Get("Authorization")
		state.LastPath = r.URL.Path
		unauthOnce := state.UnauthorizedOnce
		if unauthOnce {
			state.UnauthorizedOnce = false
		}
		state.Mu.Unlock()

		want := fmt.Sprintf("Bearer %s:%d", token, sid)
		if r.Header.Get("Authorization") != want || unauthOnce {
			writeEnvelope(w, 401, "Please Login", map[string]any{})
			return false
		}
		return true
	}

	mux := http.NewServeMux()

	mux.HandleFunc("/uc/school/list", func(w http.ResponseWriter, _ *http.Request) {
		state.Mu.Lock()
		schools := append([]pocketuni.School(nil), state.Schools...)
		state.Mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{"list": schools})
	})

	mux.HandleFunc("/uc/user/login", func(w http.ResponseWriter, r *http.Request) {
		var req pocketuni.LoginRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeEnvelope(w, 500, "bad request", map[string]any{})
			return
		}
		if req.UserName == "" || req.Password == "" || req.SID == 0 {
			writeEnvelope(w, 500, "字段缺失", map[string]any{})
			return
		}
		state.Mu.Lock()
		state.LoginCount++
		state.LoginRequests = append(state.LoginRequests, req)
		token := state.Token
		sid := state.SID
		needCheck := state.RequireMobileCheck
		state.Mu.Unlock()

		res := pocketuni.LoginResult{
			Token:    token,
			SID:      sid,
			Deadline: time.Now().Add(24 * time.Hour).Unix(),
			BaseUserInfo: pocketuni.UserInfo{
				ID:          1001,
				SID:         sid,
				Username:    req.UserName,
				Realname:    "测试用户",
				CollegeName: "计算机学院",
				ClassName:   "计科2301",
			},
		}
		if needCheck {
			res.MobileLogin = pocketuni.MobileLogin{
				NeedCheck: true,
				SID:       sid,
				Username:  req.UserName,
				Phone:     "138****0000",
			}
		}
		writeEnvelope(w, 0, "成功", res)
	})

	mux.HandleFunc("/uc/user/infocurr", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.UserInfo{
			ID:          1001,
			SID:         state.SID,
			Username:    "20250001",
			Realname:    "测试用户",
			CollegeName: "计算机学院",
		})
	})

	mux.HandleFunc("/uc/user/exit", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		state.Mu.Lock()
		state.LogoutCount++
		state.Mu.Unlock()
		writeEnvelope(w, 0, "退出成功", map[string]any{})
	})

	mux.HandleFunc("/uc/school/info", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.SchoolInfo{
			ID:         state.SID,
			Name:       "测试大学",
			Short:      "CSDX",
			CreditName: "第二课堂学分",
			CollegeInfo: []pocketuni.OrgInfo{
				{ID: 10, SID: state.SID, Name: "计算机学院"},
			},
		})
	})

	mux.HandleFunc("/apis/mapping/module", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{
			"list": []pocketuni.SchoolModule{
				{Name: "活动取消审核", Short: "activity_exit_audit", Status: 1},
				{Name: "未启用模块", Short: "disabled_mod", Status: 0},
			},
		})
	})

	mux.HandleFunc("/apis/system/time", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		state.Mu.Lock()
		ts := state.ServerTimestamp
		state.Mu.Unlock()
		if ts == 0 {
			ts = time.Now().Unix()
		}
		writeEnvelope(w, 0, "成功", map[string]any{"timestamp": ts})
	})

	mux.HandleFunc("/apis/user/pc-info", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{
			"showAddEvent": true,
			"credit":       12.5,
			"cx":           "100%",
			"event":        8,
			"tribe":        2,
			"puAmount":     50,
			"star":         4.9,
		})
	})

	mux.HandleFunc("/apis/activity/list", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		state.Mu.Lock()
		list := append([]pocketuni.ActivityListItem(nil), state.List...)
		state.Mu.Unlock()
		if list == nil {
			list = []pocketuni.ActivityListItem{}
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityListResult{
			PageInfo: pocketuni.PageInfo{Count: len(list), Total: 1, Page: 1, Limit: 10},
			List:     list,
		})
	})

	mux.HandleFunc("/apis/mapping/data", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{
			"list": []pocketuni.ActivityFilterGroup{
				{
					Key:      "categorys",
					Name:     "活动分类",
					InfoList: []pocketuni.ActivityFilterOption{{ID: 1, Name: "思想成长"}},
				},
			},
		})
	})

	mux.HandleFunc("/apis/activity/info", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			ID int64 `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeEnvelope(w, 500, "bad request", map[string]any{})
			return
		}
		state.Mu.Lock()
		detail, ok := state.Details[req.ID]
		state.Mu.Unlock()
		if !ok {
			writeEnvelope(w, 9405, "活动不存在", map[string]any{})
			return
		}
		writeEnvelope(w, 0, "成功", detail)
	})

	mux.HandleFunc("/activity/basic/info/", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		rawID := strings.TrimPrefix(r.URL.Path, "/activity/basic/info/")
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil {
			writeEnvelope(w, 500, "invalid id", map[string]any{})
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityBasicInfo{
			ID:             id,
			Name:           "基础活动",
			AllowUserCount: 100,
			College:        &pocketuni.ActivityOrg{ID: 10, Name: "计算机学院"},
			Org:            &pocketuni.ActivityOrg{ID: 20, Name: "学生会"},
		})
	})

	mux.HandleFunc("/activity/join-material/info", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			ActivityID int64 `json:"activityId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeEnvelope(w, 500, "bad request", map[string]any{})
			return
		}
		state.Mu.Lock()
		fields := state.Materials[req.ActivityID]
		state.Mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{"list": fields})
	})

	mux.HandleFunc("/apis/activity/add-material", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeEnvelope(w, 500, "bad request", map[string]any{})
			return
		}
		state.Mu.Lock()
		state.MaterialSubmissions = append(state.MaterialSubmissions, payload)
		state.Mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{})
	})

	mux.HandleFunc("/apis/activity/join", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		sign := r.Header.Get("X-Sign")
		state.Mu.Lock()
		signKey := state.SignKey
		wantClient := state.SignClient
		state.Mu.Unlock()
		if wantClient == "" {
			wantClient = "web"
		}
		payload, err := pocketuni.DecryptSign(sign, signKey)
		if err != nil {
			state.Mu.Lock()
			state.SignErrors = append(state.SignErrors, err.Error())
			state.Mu.Unlock()
			writeEnvelope(w, 500, "签名无效", map[string]any{})
			return
		}
		if payload.Client != wantClient {
			state.Mu.Lock()
			state.SignErrors = append(state.SignErrors, fmt.Sprintf("client mismatch: got %s want %s", payload.Client, wantClient))
			state.Mu.Unlock()
			writeEnvelope(w, 500, "签名客户端无效", map[string]any{})
			return
		}
		var body struct {
			ActivityID int64 `json:"activityId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeEnvelope(w, 500, "bad request", map[string]any{})
			return
		}
		state.Mu.Lock()
		state.JoinAttempts = append(state.JoinAttempts, JoinCall{At: time.Now(), ActivityID: body.ActivityID, Sign: sign})
		shouldFail := state.FailJoinFirst > 0
		if shouldFail {
			state.FailJoinFirst--
		}
		msg := state.FailMessage
		state.Mu.Unlock()
		if shouldFail {
			writeEnvelope(w, 500, msg, map[string]any{})
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{"msg": "报名成功"})
	})

	mux.HandleFunc("/apis/activity/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{"msg": "取消报名成功"})
	})

	mux.HandleFunc("/apis/activity/cancel/apply", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			ActivityID int64  `json:"activityId"`
			Reason     string `json:"reason"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		state.Mu.Lock()
		state.CancelReasons = append(state.CancelReasons, req.Reason)
		state.Mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{"msg": "取消申请已提交"})
	})

	mux.HandleFunc("/apis/activity/collect/add", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			ActivityID int64 `json:"activityId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		state.Mu.Lock()
		state.CollectedIDs = append(state.CollectedIDs, req.ActivityID)
		state.Mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{"msg": "收藏成功"})
	})

	mux.HandleFunc("/apis/activity/collect/del", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			ActivityID int64 `json:"activityId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		state.Mu.Lock()
		state.UncollectedIDs = append(state.UncollectedIDs, req.ActivityID)
		state.Mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{"msg": "已取消收藏"})
	})

	mux.HandleFunc("/apis/activity/collect/list", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityListResult{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []pocketuni.ActivityListItem{{ID: 88, Name: "收藏活动"}},
		})
	})

	mux.HandleFunc("/apis/activity/myList/new", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.MyActivityListResult{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List: []pocketuni.MyActivity{
				{ID: 77, Name: "我报名的活动", Credit: 1.5, Status: 1, CanDelEdit: 1},
			},
		})
	})

	mux.HandleFunc("/apis/myManageEvent/list", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityListResult{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []pocketuni.ActivityListItem{{ID: 66, Name: "我管理的活动"}},
		})
	})

	mux.HandleFunc("/apis/activity/canSignList", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{
			"list": []pocketuni.ActivityListItem{{ID: 55, Name: "可签到活动"}},
		})
	})

	mux.HandleFunc("/apis/todo/home", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{
			"event": 2, "apply": 0, "tribe": 1, "st": 0,
		})
	})

	mux.HandleFunc("/apis/todo/signInTodo", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityListResult{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []pocketuni.ActivityListItem{{ID: 51, Name: "待签到活动"}},
		})
	})

	mux.HandleFunc("/apis/todo/signOutTodo", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityListResult{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []pocketuni.ActivityListItem{{ID: 52, Name: "待签退活动"}},
		})
	})

	mux.HandleFunc("/apis/activity/news/list", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityNoticeList{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []pocketuni.ActivityNotice{{ID: 1, Title: "集合通知", Content: "请提前 10 分钟到达"}},
		})
	})

	mux.HandleFunc("/apis/activity/member", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityMemberList{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []pocketuni.ActivityMember{{ID: 1, UID: 1001, Realname: "张三", ShowSignInOut: 1}},
		})
	})

	mux.HandleFunc("/apis/activity/evaluate/list", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.ActivityEvaluateList{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []pocketuni.ActivityEvaluate{{ID: 1, Realname: "张三", Star: 5, Content: "很棒"}},
		})
	})

	mux.HandleFunc("/apis/activity/evaluate/add", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var req pocketuni.ActivityEvaluateRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		state.Mu.Lock()
		state.Evaluations = append(state.Evaluations, req)
		state.Mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{"msg": "评价成功"})
	})

	mux.HandleFunc("/apis/credit/index", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.CreditOverview{
			TotalCredit:    10.5,
			ActivityCredit: 8.0,
			ApplyCredit:    2.5,
			ActivityCount:  6,
		})
	})

	mux.HandleFunc("/apis/credit/activity", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.CreditModules{
			Credit: 8.0,
			List:   []pocketuni.CreditModule{{Name: "思想成长", Credit: 4.0}, {Name: "志愿公益", Credit: 4.0}},
		})
	})

	mux.HandleFunc("/apis/credit/apply", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.CreditModules{
			Credit: 2.5,
			List:   []pocketuni.CreditModule{{Name: "学科竞赛", Credit: 2.5}},
		})
	})

	mux.HandleFunc("/apis/credit/activityList", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.CreditActivityHistory{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List: []pocketuni.CreditActivityRecord{
				{ID: 77, Name: "学术讲座", Credit: 1.0, FinishStatus: "已完结", StartTime: "2026-09-01 10:00:00"},
			},
		})
	})

	mux.HandleFunc("/apis/credit/applyList", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", pocketuni.CreditApplyHistory{
			PageInfo: pocketuni.PageInfo{Count: 1, Total: 1, Page: 1, Limit: 10},
			List:     []map[string]any{{"id": 99, "name": "竞赛奖项", "credit": 2.5}},
		})
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// NewLoggedInClient 创建已登录到指定 Mock 地址的测试客户端。
func NewLoggedInClient(t testing.TB, serverURL string) *pocketuni.Client {
	t.Helper()
	client := pocketuni.NewClient(pocketuni.Config{BaseURL: serverURL})
	_, err := client.Login(context.Background(), pocketuni.LoginRequest{
		UserName: "user",
		Password: "pass",
		SID:      DefaultSID,
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	return client
}

// MockDetail 构造标准测试用活动详情。
func MockDetail(name string, joinStart, joinEnd time.Time, buttonEvent string) pocketuni.ActivityDetail {
	loc := pocketuni.CSTLocation()
	return pocketuni.ActivityDetail{
		BaseInfo: pocketuni.ActivityBaseInfo{
			Name:           name,
			StatusName:     "未开始",
			JoinType:       1,
			JoinStartTime:  joinStart.In(loc).Format("2006-01-02 15:04:05"),
			JoinEndTime:    joinEnd.In(loc).Format("2006-01-02 15:04:05"),
			StartTime:      joinStart.Add(time.Hour).In(loc).Format("2006-01-02 15:04:05"),
			EndTime:        joinStart.Add(2 * time.Hour).In(loc).Format("2006-01-02 15:04:05"),
			AllowUserCount: 100,
			JoinUserCount:  0,
		},
		UserStatus: pocketuni.ActivityUserStatus{},
		ButtonInfo: []pocketuni.ActivityButton{
			{Name: "收藏", Event: "collect"},
			{Name: "报名", Event: buttonEvent},
		},
	}
}
