package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	pocketuni "github.com/onprs/PocketUni"
)

// RuntimeConfig 是可序列化的跨语言引擎初始化配置。
type RuntimeConfig struct {
	BaseURL       string   `json:"base_url,omitempty"`
	Token         string   `json:"token,omitempty"`
	SID           int64    `json:"sid,omitempty"`
	Device        string   `json:"device,omitempty"`
	UserAgent     string   `json:"user_agent,omitempty"`
	ProxyURL      string   `json:"proxy_url,omitempty"`
	ExtraCAPEMs   []string `json:"extra_ca_pems,omitempty"`
	TimeoutMS     int      `json:"timeout_ms,omitempty"`
	AutoRelogin   *bool    `json:"auto_relogin,omitempty"`
	SignKeyHex    string   `json:"sign_key_hex,omitempty"`
	SignClient    string   `json:"sign_client,omitempty"`
	ClockOffsetMS int64    `json:"clock_offset_ms,omitempty"`
}

// HostHTTPRequest 描述宿主接管单次 HTTP 请求时收到的 JSON 结构。
type HostHTTPRequest struct {
	Method     string              `json:"method"`
	URL        string              `json:"url"`
	Headers    map[string][]string `json:"headers,omitempty"`
	BodyBase64 string              `json:"body_base64,omitempty"`
}

// HostHTTPResponse 描述宿主执行 HTTP 请求后返回的 JSON 结构。
type HostHTTPResponse struct {
	Status     int                 `json:"status"`
	StatusText string              `json:"status_text,omitempty"`
	Headers    map[string][]string `json:"headers,omitempty"`
	BodyBase64 string              `json:"body_base64,omitempty"`
}

// HostTransport 允许 Android OkHttp / iOS URLSession 或其他宿主环境接管底层 HTTP 请求。
type HostTransport interface {
	DoJSON(reqJSON []byte) ([]byte, error)
}

// HostSessionStore 允许移动端（DataStore / EncryptedSharedPreferences / Keychain）接管会话持久化。
type HostSessionStore interface {
	LoadJSON() ([]byte, error)
	SaveJSON(sessionJSON []byte) error
	Clear() error
}

// EventSink 接收后台任务（如 grab.start）产出的有序 JSON 事件推送。
// 回调内应仅执行轻量投递或入队，禁止在回调线程中同步重入 Engine.Close() 或 Engine.SetEventSink()。
type EventSink interface {
	OnEvent(eventJSON []byte)
}

// EventSinkFunc 允许使用函数作为 EventSink。
type EventSinkFunc func(eventJSON []byte)

// OnEvent 实现 EventSink 接口。
func (f EventSinkFunc) OnEvent(eventJSON []byte) {
	if f != nil {
		f(eventJSON)
	}
}

// HostHooks 聚合可选的宿主扩展注入钩子；任意字段均可为 nil。
type HostHooks struct {
	HTTPClient       *http.Client
	Transport        HostTransport
	SessionStore     pocketuni.SessionStore
	HostSessionStore HostSessionStore
	EventSink        EventSink
	Now              func() time.Time
}

type hostRoundTripper struct {
	host HostTransport
}

func (rt hostRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	var bodyB64 string
	if req.Body != nil {
		data, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > 0 {
			bodyB64 = base64.StdEncoding.EncodeToString(data)
		}
	}
	payload, err := json.Marshal(HostHTTPRequest{
		Method:     req.Method,
		URL:        req.URL.String(),
		Headers:    req.Header,
		BodyBase64: bodyB64,
	})
	if err != nil {
		return nil, err
	}
	respRaw, err := rt.host.DoJSON(payload)
	if err != nil {
		return nil, err
	}
	var hostResp HostHTTPResponse
	if err := json.Unmarshal(respRaw, &hostResp); err != nil {
		return nil, fmt.Errorf("pocketuni/bridge: 解析宿主 HTTP 响应失败: %w", err)
	}
	var bodyBytes []byte
	if hostResp.BodyBase64 != "" {
		bodyBytes, err = base64.StdEncoding.DecodeString(hostResp.BodyBase64)
		if err != nil {
			return nil, fmt.Errorf("pocketuni/bridge: 解码宿主响应体 Base64 失败: %w", err)
		}
	}
	status := hostResp.Status
	if status <= 0 {
		status = http.StatusOK
	}
	statusText := hostResp.StatusText
	if statusText == "" {
		statusText = fmt.Sprintf("%d %s", status, http.StatusText(status))
	}
	hdr := make(http.Header, len(hostResp.Headers))
	for k, vals := range hostResp.Headers {
		hdr[http.CanonicalHeaderKey(k)] = append([]string(nil), vals...)
	}
	return &http.Response{
		StatusCode: status,
		Status:     statusText,
		Header:     hdr,
		Body:       io.NopCloser(bytes.NewReader(bodyBytes)),
		Request:    req,
	}, nil
}

type hostSessionStoreAdapter struct {
	host HostSessionStore
}

func (a hostSessionStoreAdapter) Load(_ context.Context) (pocketuni.Session, error) {
	raw, err := a.host.LoadJSON()
	if err != nil {
		return pocketuni.Session{}, err
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return pocketuni.Session{}, nil
	}
	var s pocketuni.Session
	if err := json.Unmarshal(raw, &s); err != nil {
		return pocketuni.Session{}, err
	}
	return s, nil
}

func (a hostSessionStoreAdapter) Save(_ context.Context, session pocketuni.Session) error {
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	return a.host.SaveJSON(raw)
}

func (a hostSessionStoreAdapter) Clear(_ context.Context) error {
	return a.host.Clear()
}
