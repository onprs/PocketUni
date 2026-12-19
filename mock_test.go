package pocketuni

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	mockToken = "tok123"
	mockSID   = int64(208754666766336)
)

type mockJoinCall struct {
	At   time.Time
	Sign string
}

type mockState struct {
	mu                  sync.Mutex
	loginCount          int
	joinAttempts        []mockJoinCall
	failJoinFirst       int
	failMessage         string
	list                []ActivityListItem
	details             map[int64]ActivityDetail
	materials           map[int64][]JoinMaterialField
	materialSubmissions []map[string]any
	unauthorizedOnce    bool
	signErrors          []string
	lastListAuth        string
}

func newMockServer(t *testing.T, state *mockState) *httptest.Server {
	t.Helper()
	if state.details == nil {
		state.details = map[int64]ActivityDetail{}
	}
	if state.materials == nil {
		state.materials = map[int64][]JoinMaterialField{}
	}
	if state.failMessage == "" {
		state.failMessage = "报名未开始"
	}

	mux := http.NewServeMux()
	writeEnvelope := func(w http.ResponseWriter, code int, message string, data any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":    code,
			"message": message,
			"data":    data,
		})
	}
	requireAuth := func(w http.ResponseWriter, r *http.Request) bool {
		want := fmt.Sprintf("Bearer %s:%d", mockToken, mockSID)
		if r.Header.Get("Authorization") != want {
			writeEnvelope(w, 401, "Please Login", map[string]any{})
			return false
		}
		return true
	}

	mux.HandleFunc("/uc/user/login", func(w http.ResponseWriter, r *http.Request) {
		var req LoginRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeEnvelope(w, 500, "bad request", map[string]any{})
			return
		}
		if req.UserName == "" || req.Password == "" || req.SID == 0 {
			writeEnvelope(w, 500, "字段缺失", map[string]any{})
			return
		}
		state.mu.Lock()
		state.loginCount++
		state.mu.Unlock()
		writeEnvelope(w, 0, "成功", LoginResult{
			Token:    mockToken,
			SID:      mockSID,
			Deadline: time.Now().Add(24 * time.Hour).Unix(),
			BaseUserInfo: UserInfo{
				ID:       1001,
				SID:      mockSID,
				Username: req.UserName,
				Realname: "测试用户",
			},
		})
	})

	mux.HandleFunc("/apis/activity/list", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		state.mu.Lock()
		state.lastListAuth = r.Header.Get("Authorization")
		if state.unauthorizedOnce {
			state.unauthorizedOnce = false
			state.mu.Unlock()
			writeEnvelope(w, 401, "Please Login", map[string]any{})
			return
		}
		list := append([]ActivityListItem(nil), state.list...)
		state.mu.Unlock()
		if list == nil {
			list = []ActivityListItem{}
		}
		writeEnvelope(w, 0, "成功", ActivityListResult{
			PageInfo: PageInfo{Count: len(list), Total: 1, Page: 1, Limit: 10},
			List:     list,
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
		state.mu.Lock()
		detail, ok := state.details[req.ID]
		state.mu.Unlock()
		if !ok {
			writeEnvelope(w, 9405, "活动不存在", map[string]any{})
			return
		}
		writeEnvelope(w, 0, "成功", detail)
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
		state.mu.Lock()
		fields := state.materials[req.ActivityID]
		state.mu.Unlock()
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
		state.mu.Lock()
		state.materialSubmissions = append(state.materialSubmissions, payload)
		state.mu.Unlock()
		writeEnvelope(w, 0, "成功", map[string]any{})
	})

	mux.HandleFunc("/apis/activity/join", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		sign := r.Header.Get("X-Sign")
		if err := verifyMockSign(sign, time.Now()); err != nil {
			state.mu.Lock()
			state.signErrors = append(state.signErrors, err.Error())
			state.mu.Unlock()
			writeEnvelope(w, 500, "签名无效", map[string]any{})
			return
		}
		var payload struct {
			ActivityID int64 `json:"activityId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeEnvelope(w, 500, "bad request", map[string]any{})
			return
		}
		state.mu.Lock()
		state.joinAttempts = append(state.joinAttempts, mockJoinCall{At: time.Now(), Sign: sign})
		shouldFail := state.failJoinFirst > 0
		if shouldFail {
			state.failJoinFirst--
		}
		msg := state.failMessage
		state.mu.Unlock()
		if shouldFail {
			writeEnvelope(w, 500, msg, map[string]any{})
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{"msg": "报名成功"})
	})

	mux.HandleFunc("/apis/system/time", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeEnvelope(w, 0, "成功", map[string]any{"timestamp": time.Now().Unix()})
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func verifyMockSign(sign string, now time.Time) error {
	if sign == "" {
		return fmt.Errorf("缺少 X-Sign")
	}
	raw, err := base64.StdEncoding.DecodeString(sign)
	if err != nil {
		return fmt.Errorf("X-Sign 不是有效 base64: %w", err)
	}
	if len(raw) < aes.BlockSize*2 || (len(raw)-aes.BlockSize)%aes.BlockSize != 0 {
		return fmt.Errorf("X-Sign 长度无效")
	}
	iv := raw[:aes.BlockSize]
	ciphertext := raw[aes.BlockSize:]
	block, err := aes.NewCipher(defaultSignKey)
	if err != nil {
		return err
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ciphertext)
	padLen := int(plain[len(plain)-1])
	if padLen <= 0 || padLen > aes.BlockSize || padLen > len(plain) {
		return fmt.Errorf("填充无效")
	}
	for _, b := range plain[len(plain)-padLen:] {
		if int(b) != padLen {
			return fmt.Errorf("填充无效")
		}
	}
	plain = plain[:len(plain)-padLen]
	var payload signPayload
	if err := json.Unmarshal(plain, &payload); err != nil {
		return fmt.Errorf("X-Sign JSON 无效: %w", err)
	}
	if len(payload.Echo) != 16 {
		return fmt.Errorf("echo 长度错误: %d", len(payload.Echo))
	}
	for _, r := range payload.Echo {
		if !strings.ContainsRune(signAlphabet, r) {
			return fmt.Errorf("echo 包含非法字符")
		}
	}
	if payload.Client != "web" {
		return fmt.Errorf("client 错误: %s", payload.Client)
	}
	ts, err := time.ParseDuration(payload.Timestamp + "s")
	if err != nil {
		return fmt.Errorf("timestamp 无效: %w", err)
	}
	delta := now.Sub(time.Unix(int64(ts.Seconds()), 0))
	if delta < -10*time.Second || delta > 10*time.Second {
		return fmt.Errorf("timestamp 超出范围: %s", delta)
	}
	return nil
}

func mockCST() *time.Location { return time.FixedZone("CST", 8*60*60) }

func mockDetail(id int64, name string, joinStart, joinEnd time.Time, buttonEvent string) ActivityDetail {
	loc := mockCST()
	return ActivityDetail{
		BaseInfo: ActivityBaseInfo{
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
		UserStatus: ActivityUserStatus{},
		ButtonInfo: []ActivityButton{
			{Name: "收藏", Event: "collect"},
			{Name: "报名", Event: buttonEvent},
		},
	}
}

func newLoggedInTestClient(t *testing.T, serverURL string) *Client {
	t.Helper()
	client := NewClient(Config{BaseURL: serverURL})
	_, err := client.Login(context.Background(), LoginRequest{
		UserName: "user",
		Password: "pass",
		SID:      mockSID,
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	return client
}
