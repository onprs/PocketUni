package pocketuni

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL 是平台默认 API 地址。
const DefaultBaseURL = "https://apis.pocketuni.net"

// Version 是封包版本号。
const Version = "0.1.0"

// Config 控制 Client 的创建参数。
type Config struct {
	BaseURL     string
	Token       string
	SID         int64
	HTTPClient  *http.Client
	UserAgent   string
	Location    *time.Location
	AutoRelogin *bool
}

type requestOptions struct {
	signed    bool
	noAuth    bool
	noRelogin bool
}

// Client 是第二课堂 API 客户端，可安全地并发调用。
type Client struct {
	baseURL    string
	userAgent  string
	httpClient *http.Client
	location   *time.Location
	signer     *Signer

	mu          sync.RWMutex
	token       string
	sid         int64
	username    string
	password    string
	loginSID    int64
	autoRelogin bool
	reloginMu   sync.Mutex
}

// NewClient 创建 API 客户端。
func NewClient(cfg Config) *Client {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConns = 100
		transport.MaxIdleConnsPerHost = 16
		transport.IdleConnTimeout = 90 * time.Second
		httpClient = &http.Client{
			Timeout:   30 * time.Second,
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
		loc = time.FixedZone("CST", 8*60*60)
	}
	autoRelogin := true
	if cfg.AutoRelogin != nil {
		autoRelogin = *cfg.AutoRelogin
	}
	return &Client{
		baseURL:     baseURL,
		userAgent:   ua,
		httpClient:  httpClient,
		location:    loc,
		signer:      NewSigner(),
		token:       cfg.Token,
		sid:         cfg.SID,
		autoRelogin: autoRelogin,
	}
}

// BaseURL 返回当前 API 根地址。
func (c *Client) BaseURL() string { return c.baseURL }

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

// IsLoggedIn 判断客户端是否已持有登录会话。
func (c *Client) IsLoggedIn() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token != "" && c.sid != 0
}

// SetSession 手动设置登录会话。
func (c *Client) SetSession(token string, sid int64) {
	c.mu.Lock()
	c.token = token
	c.sid = sid
	c.mu.Unlock()
}

// ClearSession 清除当前登录会话。
func (c *Client) ClearSession() {
	c.mu.Lock()
	c.token = ""
	c.sid = 0
	c.username = ""
	c.password = ""
	c.loginSID = 0
	c.mu.Unlock()
}

// Location 返回解析平台时间所用时区。
func (c *Client) Location() *time.Location { return c.location }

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
		return fmt.Errorf("pocketuni: 解析响应数据失败: %w", err)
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

	var lastErr error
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
			return nil, fmt.Errorf("pocketuni: 请求 %s %s 失败: %w", method, path, err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("pocketuni: 读取响应失败: %w", readErr)
		}

		var env envelope
		decodeErr := json.Unmarshal(raw, &env)
		if decodeErr != nil {
			apiErr := &APIError{
				Code:       resp.StatusCode,
				Message:    strings.TrimSpace(resp.Status),
				HTTPStatus: resp.StatusCode,
			}
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				apiErr.Message = "响应不是有效 JSON"
				apiErr.Code = 500
			}
			return nil, apiErr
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
					lastErr = reloginErr
				}
				return nil, fmt.Errorf("%w: %v", ErrUnauthorized, apiErr)
			}
			return nil, apiErr
		}
		return &env, nil
	}
	if lastErr != nil {
		return nil, lastErr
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
	Method      string
	Path        string
	Query       url.Values
	Body        any
	Signed      bool
	WithoutAuth bool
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
	Message string
	Raw     json.RawMessage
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
