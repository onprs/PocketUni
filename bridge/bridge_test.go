package bridge_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
	"github.com/onprs/PocketUni/pocketunitest"
)

type fakeHostTransport struct {
	mu    sync.Mutex
	calls int
}

func (f *fakeHostTransport) DoJSON(reqJSON []byte) ([]byte, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	var req bridge.HostHTTPRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return nil, err
	}
	body := `{"code":0,"message":"成功","data":{"list":[{"id":1,"name":"宿主学校","short":"HSXX"}]}}`
	return json.Marshal(bridge.HostHTTPResponse{
		Status:     200,
		Headers:    map[string][]string{"Content-Type": {"application/json"}},
		BodyBase64: base64.StdEncoding.EncodeToString([]byte(body)),
	})
}

type fakeHostStore struct {
	mu   sync.Mutex
	data []byte
}

func (s *fakeHostStore) LoadJSON() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.data...), nil
}

func (s *fakeHostStore) SaveJSON(b []byte) error {
	s.mu.Lock()
	s.data = append([]byte(nil), b...)
	s.mu.Unlock()
	return nil
}

func (s *fakeHostStore) Clear() error {
	s.mu.Lock()
	s.data = nil
	s.mu.Unlock()
	return nil
}

func TestBridgeSyncMethodsAndHostHooks(t *testing.T) {
	// 1. 测试宿主传输注入（HostTransport）
	tr := &fakeHostTransport{}
	store := &fakeHostStore{}
	eng, err := bridge.NewEngine([]byte(`{"base_url":"https://mock.local"}`), bridge.HostHooks{
		Transport:        tr,
		HostSessionStore: store,
	})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	raw := eng.Invoke(context.Background(), []byte(`{"api_version":"v1","call_id":"c1","method":"school.list"}`))
	data, bErr := bridge.UnmarshalEnvelope[struct {
		List []pocketuni.School `json:"list"`
	}](raw)
	if bErr != nil || len(data.List) != 1 || data.List[0].Name != "宿主学校" {
		t.Fatalf("HostTransport school.list failed: data=%+v err=%v", data, bErr)
	}

	// 2. 测试真实 Mock 服务端的登录、会话保存、材料报错与取消
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			42: pocketunitest.MockDetail("测试活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
		Materials: map[int64][]pocketuni.JoinMaterialField{
			42: {{ID: 9, Title: "姓名", Type: 1, Must: 1}},
		},
	}
	srv := pocketunitest.NewServer(t, state)
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{BaseURL: srv.URL, Device: "android"})
	eng2, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{HostSessionStore: store})
	if err != nil {
		t.Fatalf("NewEngine 2 failed: %v", err)
	}
	defer eng2.Close()

	loginRaw := eng2.Invoke(context.Background(), []byte(`{"api_version":"v1","call_id":"login1","method":"auth.login","payload":{"userName":"u","password":"p","sid":208754666766336}}`))
	if _, bErr := bridge.UnmarshalEnvelope[pocketuni.LoginResult](loginRaw); bErr != nil {
		t.Fatalf("auth.login failed: %v", bErr)
	}
	// 验证 HostSessionStore 已被自动保存。
	saved, _ := store.LoadJSON()
	if len(saved) == 0 {
		t.Fatalf("expected HostSessionStore populated after login")
	}

	// 验证缺少材料时返回稳定机器码 materials_required。
	joinRaw := eng2.Invoke(context.Background(), []byte(`{"api_version":"v1","method":"activity.join","payload":{"activityId":42}}`))
	if _, bErr := bridge.UnmarshalEnvelope[any](joinRaw); bErr == nil || bErr.Code != pocketuni.CodeMaterialsRequired {
		t.Fatalf("expected materials_required, got %+v", bErr)
	}
}

func TestBridgeCancelInFlightCall(t *testing.T) {
	started := make(chan struct{})
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer slowSrv.Close()

	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{BaseURL: slowSrv.URL})
	eng, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	done := make(chan []byte, 1)
	go func() {
		done <- eng.Invoke(context.Background(), []byte(`{"api_version":"v1","call_id":"slow-1","method":"school.list"}`))
	}()

	<-started
	if !eng.Cancel("slow-1") {
		t.Fatalf("expected Cancel to return true")
	}

	resp := <-done
	if _, bErr := bridge.UnmarshalEnvelope[any](resp); bErr == nil || bErr.Code != pocketuni.CodeCancelled {
		t.Fatalf("expected cancelled error, got %+v (raw=%s)", bErr, resp)
	}
}

func TestBridgeValidationErrorsReturn400AndAliasIDs(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			42: pocketunitest.MockDetail("别名校验活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	srv := pocketunitest.NewServer(t, state)
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		BaseURL: srv.URL,
		Token:   pocketunitest.DefaultToken,
		SID:     pocketunitest.DefaultSID,
	})
	eng, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	invalidCases := []struct {
		name string
		req  string
	}{
		{"login_missing_password", `{"api_version":"v1","method":"auth.login","payload":{"userName":"u","sid":1}}`},
		{"school_resolve_empty", `{"api_version":"v1","method":"school.resolve","payload":{"query":""}}`},
		{"school_resolve_unknown", `{"api_version":"v1","method":"school.resolve","payload":{"query":"不存在的学校"}}`},
		{"evaluate_zero_id", `{"api_version":"v1","method":"activity.submit_evaluate","payload":{"activityId":0,"star":5}}`},
		{"news_zero_id", `{"api_version":"v1","method":"activity.news","payload":{"id":0}}`},
		{"get_zero_id", `{"api_version":"v1","method":"activity.get","payload":{"activityId":0}}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			raw := eng.Invoke(context.Background(), []byte(tc.req))
			_, bErr := bridge.UnmarshalEnvelope[any](raw)
			if bErr == nil || bErr.Code != pocketuni.CodeInvalidRequest || bErr.HTTPStatus != http.StatusBadRequest {
				t.Fatalf("%s: expected 400 invalid_request, got %+v (raw=%s)", tc.name, bErr, raw)
			}
		})
	}

	aliasCases := []string{
		`{"api_version":"v1","method":"activity.get","payload":{"activityId":42}}`,
		`{"api_version":"v1","method":"activity.basic","payload":{"activityId":42}}`,
		`{"api_version":"v1","method":"activity.news","payload":{"id":42,"page":1,"limit":10}}`,
		`{"api_version":"v1","method":"activity.members","payload":{"id":42,"page":1,"limit":10}}`,
		`{"api_version":"v1","method":"activity.evaluates","payload":{"id":42,"page":1,"limit":10}}`,
	}
	for _, req := range aliasCases {
		raw := eng.Invoke(context.Background(), []byte(req))
		if _, bErr := bridge.UnmarshalEnvelope[any](raw); bErr != nil {
			t.Fatalf("alias request failed: %s -> %+v", req, bErr)
		}
	}
}

func TestBridgeSignUsesConfiguredKeyAndClient(t *testing.T) {
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		SignKeyHex: "00112233445566778899aabbccddeeff",
		SignClient: "android-custom",
	})
	eng, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	genRaw := eng.Invoke(context.Background(), []byte(`{"api_version":"v1","method":"sign.generate","payload":{}}`))
	gen, bErr := bridge.UnmarshalEnvelope[struct {
		Sign string `json:"sign"`
	}](genRaw)
	if bErr != nil || gen.Sign == "" {
		t.Fatalf("sign.generate failed: %+v err=%v", gen, bErr)
	}

	// 使用默认密钥解密应失败，证明已应用 RuntimeConfig 中的自定义密钥。
	if _, err := pocketuni.DecryptSign(gen.Sign, nil); err == nil {
		t.Fatalf("expected default key decryption to fail when custom sign_key_hex is configured")
	}

	verifyReq, _ := json.Marshal(map[string]any{
		"api_version": "v1",
		"method":      "sign.verify",
		"payload":     map[string]any{"sign": gen.Sign},
	})
	verifyRaw := eng.Invoke(context.Background(), verifyReq)
	payload, bErr := bridge.UnmarshalEnvelope[pocketuni.SignPayload](verifyRaw)
	if bErr != nil {
		t.Fatalf("sign.verify failed with configured key: %v", bErr)
	}
	if payload.Client != "android-custom" {
		t.Fatalf("expected configured sign_client android-custom, got %q", payload.Client)
	}
}
