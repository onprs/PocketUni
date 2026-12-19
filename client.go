package pocketuni

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultBaseURL 是平台默认 API 地址。
const DefaultBaseURL = "https://apis.pocketuni.net"

// DefaultDevice 是默认的登录设备标识。
const DefaultDevice = "pc"

// Version 是库版本号。
const Version = "0.2.0"

// CSTLocation 返回平台时间使用的固定北京时间时区（UTC+8）。
func CSTLocation() *time.Location {
	return time.FixedZone("CST", 8*60*60)
}

// Config 控制 Client 的创建参数。
type Config struct {
	BaseURL         string
	Token           string
	SID             int64
	Device          string
	HTTPClient      *http.Client
	ProxyURL        string
	ExtraCAPEMs     []string
	Timeout         time.Duration
	UserAgent       string
	Location        *time.Location
	AutoRelogin     *bool
	Signer          *Signer
	SessionStore    SessionStore
	OnSessionChange func(Session)
	Now             func() time.Time
	ClockOffset     time.Duration
}

type requestOptions struct {
	signed    bool
	noAuth    bool
	noRelogin bool
}

// Client 是第二课堂 API 客户端，可安全地并发调用。
type Client struct {
	baseURL         string
	defaultDevice   string
	userAgent       string
	httpClient      *http.Client
	location        *time.Location
	signer          *Signer
	sessionStore    SessionStore
	onSessionChange func(Session)
	nowFn           func() time.Time
	clockOffset     atomic.Int64

	mu           sync.RWMutex
	sessionEpoch uint64
	token        string
	sid          int64
	deadline     int64
	device       string
	username     string
	password     string
	loginSID     int64
	loginDevice  string
	loginType    int
	autoRelogin  bool
	reloginMu    sync.Mutex
}

// NewClient 创建 API 客户端；若配置中存在非法 BaseURL、代理或自定义证书，将回退到默认传输配置。
// 需要严格校验配置时请使用 NewClientE。
func NewClient(cfg Config) *Client {
	c, err := NewClientE(cfg)
	if err != nil {
		cfg.BaseURL = DefaultBaseURL
		cfg.ProxyURL = ""
		cfg.ExtraCAPEMs = nil
		c, _ = NewClientE(cfg)
	}
	return c
}

// NewClientE 创建 API 客户端并严格校验代理地址与自定义根证书。
func NewClientE(cfg Config) (*Client, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if _, err := url.ParseRequestURI(baseURL); err != nil {
		return nil, fmt.Errorf("pocketuni: BaseURL 无效: %w", err)
	}

	defaultDevice := strings.TrimSpace(cfg.Device)
	if defaultDevice == "" {
		defaultDevice = DefaultDevice
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConns = 100
		transport.MaxIdleConnsPerHost = 16
		transport.IdleConnTimeout = 90 * time.Second

		tlsCfg, err := BuildTLSConfig(cfg.ExtraCAPEMs)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = tlsCfg

		if proxyRaw := strings.TrimSpace(cfg.ProxyURL); proxyRaw != "" {
			proxyURL, err := url.Parse(proxyRaw)
			if err != nil || proxyURL.Scheme == "" || proxyURL.Host == "" {
				return nil, fmt.Errorf("pocketuni: ProxyURL 无效: %q", proxyRaw)
			}
			transport.Proxy = http.ProxyURL(proxyURL)
		}

		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		httpClient = &http.Client{
			Timeout:   timeout,
			Transport: transport,
		}
	}

	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = "PocketUni-Go/" + Version
	}

	loc := cfg.Location
	if loc == nil {
		// 平台时间均按北京时间给出且不带时区，默认使用固定 UTC+8 时区。
		loc = CSTLocation()
	}

	autoRelogin := true
	if cfg.AutoRelogin != nil {
		autoRelogin = *cfg.AutoRelogin
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	c := &Client{
		baseURL:         baseURL,
		defaultDevice:   defaultDevice,
		userAgent:       ua,
		httpClient:      httpClient,
		location:        loc,
		sessionStore:    cfg.SessionStore,
		onSessionChange: cfg.OnSessionChange,
		nowFn:           nowFn,
		token:           cfg.Token,
		sid:             cfg.SID,
		device:          defaultDevice,
		autoRelogin:     autoRelogin,
	}
	c.clockOffset.Store(int64(cfg.ClockOffset))

	if cfg.Signer != nil {
		signerCopy := *cfg.Signer
		if signerCopy.Now == nil {
			signerCopy.Now = c.Now
		}
		c.signer = &signerCopy
	} else {
		signer := NewSigner()
		signer.Now = c.Now
		c.signer = signer
	}

	return c, nil
}

// Close 释放底层 HTTP 空闲连接资源。
func (c *Client) Close() {
	if c != nil && c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

// BaseURL 返回当前 API 根地址。
func (c *Client) BaseURL() string { return c.baseURL }

// Location 返回解析平台时间所用时区。
func (c *Client) Location() *time.Location { return c.location }

// Now 返回经服务端时钟偏移校准后的当前时间。
func (c *Client) Now() time.Time {
	return c.nowFn().Add(c.ClockOffset())
}

// ClockOffset 返回当前客户端持有的服务端时钟偏移量。
func (c *Client) ClockOffset() time.Duration {
	return time.Duration(c.clockOffset.Load())
}

// SetClockOffset 手动设置服务端时钟偏移量。
func (c *Client) SetClockOffset(offset time.Duration) {
	c.clockOffset.Store(int64(offset))
}

// SID 返回当前登录的学校 ID。
func (c *Client) SID() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sid
}

// Token 返回当前登录令牌。
func (c *Client) Token() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

// Session 返回当前登录会话快照。
func (c *Client) Session() Session {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return Session{
		Token:    c.token,
		SID:      c.sid,
		Deadline: c.deadline,
		Device:   c.device,
	}
}

// IsLoggedIn 判断客户端是否已持有有效登录会话。
func (c *Client) IsLoggedIn() bool {
	return c.Session().Valid()
}

// SetSession 手动设置登录会话（仅更新 token 与学校 ID）。
func (c *Client) SetSession(token string, sid int64) {
	c.SetSessionState(Session{
		Token:  token,
		SID:    sid,
		Device: c.defaultDevice,
	})
}

// SetSessionState 设置完整的登录会话快照，并触发会话变更回调。
func (c *Client) SetSessionState(session Session) {
	c.mu.Lock()
	c.sessionEpoch++
	c.token = session.Token
	c.sid = session.SID
	c.deadline = session.Deadline
	if strings.TrimSpace(session.Device) != "" {
		c.device = session.Device
	}
	snapshot := Session{
		Token:    c.token,
		SID:      c.sid,
		Deadline: c.deadline,
		Device:   c.device,
	}
	c.mu.Unlock()
	c.notifySessionChange(snapshot)
}

// RestoreSession 从已配置的 SessionStore 恢复会话。未配置或无有效会话时返回 false, nil。
func (c *Client) RestoreSession(ctx context.Context) (bool, error) {
	if c.sessionStore == nil {
		return false, nil
	}
	session, err := c.sessionStore.Load(ctx)
	if err != nil {
		return false, err
	}
	if !session.Valid() {
		return false, nil
	}
	c.SetSessionState(session)
	return true, nil
}

// SaveSession 将当前会话保存到已配置的 SessionStore。
func (c *Client) SaveSession(ctx context.Context) error {
	if c.sessionStore == nil {
		return nil
	}
	return c.sessionStore.Save(ctx, c.Session())
}

// ClearSession 清除内存中的当前登录会话与重登凭据，并触发会话变更回调。
func (c *Client) ClearSession() {
	c.mu.Lock()
	c.sessionEpoch++
	c.token = ""
	c.sid = 0
	c.deadline = 0
	c.username = ""
	c.password = ""
	c.loginSID = 0
	c.loginDevice = ""
	c.loginType = 0
	c.mu.Unlock()
	c.notifySessionChange(Session{})
}

func (c *Client) notifySessionChange(session Session) {
	if c.onSessionChange != nil {
		c.onSessionChange(session)
	}
}

func (c *Client) persistSession(ctx context.Context, session Session) error {
	if c.sessionStore == nil {
		return nil
	}
	return c.sessionStore.Save(ctx, session)
}

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Msg     string          `json:"msg"`
	Data    json.RawMessage `json:"data"`
}

func (e *envelope) text() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	return e.Msg
}

func decodeData(env *envelope, out any) error {
	if out == nil || env == nil || len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return &ProtocolError{
			Code:       500,
			HTTPStatus: http.StatusOK,
			Message:    "解析响应数据失败",
			Err:        err,
		}
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, opts requestOptions) (*envelope, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("pocketuni: 序列化请求体失败: %w", err)
		}
	}

	endpoint := c.baseURL + "/" + strings.TrimLeft(path, "/")
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("pocketuni: 无效的请求地址 %q: %w", endpoint, err)
	}
	if len(query) > 0 {
		q := u.Query()
		for k, vals := range query {
			for _, v := range vals {
				q.Add(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}

	maxAttempts := 1
	if !opts.noAuth && !opts.noRelogin && c.autoReloginEnabled() {
		maxAttempts = 2
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		var reader io.Reader
		if bodyBytes != nil {
			reader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
		if err != nil {
			return nil, fmt.Errorf("pocketuni: 创建请求失败: %w", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", c.userAgent)

		oldToken := ""
		if !opts.noAuth {
			c.mu.RLock()
			token, sid := c.token, c.sid
			c.mu.RUnlock()
			oldToken = token
			if token != "" && sid != 0 {
				req.Header.Set("Authorization", "Bearer "+token+":"+fmt.Sprint(sid))
			}
		}
		if opts.signed {
			sig, signErr := c.signer.Sign()
			if signErr != nil {
				return nil, signErr
			}
			req.Header.Set("X-Sign", sig)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, &TransportError{Method: method, Path: path, Err: err}
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, &TransportError{Method: method, Path: path, Err: readErr}
		}

		var env envelope
		decodeErr := json.Unmarshal(raw, &env)
		if decodeErr != nil {
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil, &ProtocolError{
					Code:       500,
					HTTPStatus: resp.StatusCode,
					Message:    "响应不是有效 JSON",
					Err:        decodeErr,
				}
			}
			return nil, &APIError{
				Code:       resp.StatusCode,
				Message:    strings.TrimSpace(resp.Status),
				HTTPStatus: resp.StatusCode,
			}
		}
		if env.Code == 0 && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
			env.Code = resp.StatusCode
		}
		if env.Code != 0 {
			msg := env.text()
			apiErr := &APIError{
				Code:       env.Code,
				Message:    msg,
				HTTPStatus: resp.StatusCode,
			}
			if !opts.noAuth && (env.Code == 401 || strings.Contains(strings.ToLower(msg), "please login")) {
				if attempt == 0 && !opts.noRelogin && c.canRelogin() {
					reloginErr := c.relogin(ctx, oldToken)
					if reloginErr == nil {
						continue
					}
					var mobileErr *MobileVerificationRequiredError
					if errors.As(reloginErr, &mobileErr) {
						return nil, reloginErr
					}
					return nil, fmt.Errorf("%w: %w (relogin: %w)", ErrUnauthorized, apiErr, reloginErr)
				}
				return nil, fmt.Errorf("%w: %w", ErrUnauthorized, apiErr)
			}
			return nil, apiErr
		}
		return &env, nil
	}
	return nil, ErrUnauthorized
}

func (c *Client) autoReloginEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.autoRelogin
}

func (c *Client) canRelogin() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.autoRelogin && c.username != "" && c.password != "" && c.loginSID != 0
}

// RawRequest 用于调用封包尚未封装的接口。
type RawRequest struct {
	Method      string     `json:"method"`
	Path        string     `json:"path"`
	Query       url.Values `json:"query,omitempty"`
	Body        any        `json:"body,omitempty"`
	Signed      bool       `json:"signed,omitempty"`
	WithoutAuth bool       `json:"withoutAuth,omitempty"`
}

// Raw 发送原始 API 请求并返回 data 字段。
func (c *Client) Raw(ctx context.Context, req RawRequest) (json.RawMessage, error) {
	env, err := c.do(ctx, req.Method, req.Path, req.Query, req.Body, requestOptions{
		signed: req.Signed,
		noAuth: req.WithoutAuth,
	})
	if err != nil {
		return nil, err
	}
	return env.Data, nil
}

// OperationResult 表示操作类接口的统一返回。
type OperationResult struct {
	Message string          `json:"message"`
	Raw     json.RawMessage `json:"raw,omitempty"`
}

func operationResult(env *envelope) *OperationResult {
	res := &OperationResult{}
	if env == nil {
		return res
	}
	res.Message = env.text()
	res.Raw = append(json.RawMessage(nil), env.Data...)
	if len(env.Data) > 0 {
		var payload map[string]any
		if err := json.Unmarshal(env.Data, &payload); err == nil {
			if s, ok := payload["msg"].(string); ok && s != "" {
				res.Message = s
			} else if s, ok := payload["message"].(string); ok && s != "" {
				res.Message = s
			}
		}
	}
	return res
}
