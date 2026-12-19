package bridge

import (
	"bytes"
	"context"
	"crypto/aes"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pocketuni "github.com/onprs/PocketUni"
)

type activeCall struct {
	token  uint64
	cancel context.CancelFunc
}

// Engine 是面向跨语言边界的单一运行时实例，封装协议客户端、调用取消表与托管抢活动任务。
type Engine struct {
	client     *pocketuni.Client
	signKey    []byte
	signClient string

	baseCtx    context.Context
	baseCancel context.CancelFunc

	lifeMu sync.RWMutex
	closed bool

	callsMu sync.Mutex
	calls   map[string]activeCall

	jobsMu   sync.Mutex
	jobs     map[string]*managedJob
	jobOrder []string

	sinkMu sync.RWMutex
	sink   EventSink

	seqGen atomic.Uint64
	wg     sync.WaitGroup
}

// NewEngine 使用 JSON 配置与可选宿主扩展钩子创建跨语言桥接引擎。
func NewEngine(configJSON []byte, hooks HostHooks) (*Engine, error) {
	var cfg RuntimeConfig
	if trimmed := bytes.TrimSpace(configJSON); len(trimmed) > 0 && string(trimmed) != "null" {
		if err := decodeStrictJSON(trimmed, &cfg); err != nil {
			return nil, NewError(pocketuni.CodeInvalidConfig, "引擎配置 JSON 无效: "+err.Error(), http.StatusBadRequest, false)
		}
	}
	return NewEngineFromConfig(cfg, hooks)
}

// NewEngineFromConfig 使用结构化 RuntimeConfig 创建跨语言桥接引擎。
func NewEngineFromConfig(cfg RuntimeConfig, hooks HostHooks) (*Engine, error) {
	clientCfg := pocketuni.Config{
		BaseURL:     cfg.BaseURL,
		Token:       cfg.Token,
		SID:         cfg.SID,
		Device:      cfg.Device,
		UserAgent:   cfg.UserAgent,
		ProxyURL:    cfg.ProxyURL,
		ExtraCAPEMs: cfg.ExtraCAPEMs,
		AutoRelogin: cfg.AutoRelogin,
		Now:         hooks.Now,
		ClockOffset: time.Duration(cfg.ClockOffsetMS) * time.Millisecond,
	}
	if cfg.TimeoutMS > 0 {
		clientCfg.Timeout = time.Duration(cfg.TimeoutMS) * time.Millisecond
	}
	if hooks.HTTPClient != nil {
		clientCfg.HTTPClient = hooks.HTTPClient
	} else if hooks.Transport != nil {
		timeout := clientCfg.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		clientCfg.HTTPClient = &http.Client{
			Timeout:   timeout,
			Transport: hostRoundTripper{host: hooks.Transport},
		}
	}
	if hooks.SessionStore != nil {
		clientCfg.SessionStore = hooks.SessionStore
	} else if hooks.HostSessionStore != nil {
		clientCfg.SessionStore = hostSessionStoreAdapter{host: hooks.HostSessionStore}
	}
	var (
		engineSignKey    []byte
		engineSignClient string
	)
	if cfg.SignKeyHex != "" || cfg.SignClient != "" {
		signer := pocketuni.NewSigner()
		signer.Now = nil // 交由 Client.NewClientE 自动绑定校准后时钟 c.Now
		if cfg.SignKeyHex != "" {
			key, err := hex.DecodeString(strings.TrimSpace(cfg.SignKeyHex))
			if err != nil {
				return nil, NewError(pocketuni.CodeInvalidConfig, "sign_key_hex 格式无效: "+err.Error(), http.StatusBadRequest, false)
			}
			if _, err := aes.NewCipher(key); err != nil {
				return nil, NewError(pocketuni.CodeInvalidConfig, "sign_key_hex 密钥长度无效: "+err.Error(), http.StatusBadRequest, false)
			}
			signer.Key = key
			engineSignKey = append([]byte(nil), key...)
		}
		if strings.TrimSpace(cfg.SignClient) != "" {
			signer.Client = strings.TrimSpace(cfg.SignClient)
			engineSignClient = signer.Client
		}
		clientCfg.Signer = signer
	}

	client, err := pocketuni.NewClientE(clientCfg)
	if err != nil {
		return nil, NewError(pocketuni.CodeInvalidConfig, err.Error(), http.StatusBadRequest, false)
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &Engine{
		client:     client,
		signKey:    engineSignKey,
		signClient: engineSignClient,
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		calls:      make(map[string]activeCall),
		jobs:       make(map[string]*managedJob),
		sink:       hooks.EventSink,
	}, nil
}

// Client 返回底层 Go 客户端（供同进程 Go 嵌入与测试使用）。
func (e *Engine) Client() *pocketuni.Client {
	if e == nil {
		return nil
	}
	return e.client
}

// SetEventSink 动态更新后台任务事件推送回调，传 nil 则仅保留 PollEvents 拉取。
func (e *Engine) SetEventSink(sink EventSink) {
	if e == nil {
		return
	}
	e.sinkMu.Lock()
	e.sink = sink
	e.sinkMu.Unlock()
}

func (e *Engine) eventSink() EventSink {
	e.sinkMu.RLock()
	sink := e.sink
	e.sinkMu.RUnlock()
	return sink
}

func (e *Engine) acquireActive() bool {
	if e == nil {
		return false
	}
	e.lifeMu.RLock()
	if e.closed {
		e.lifeMu.RUnlock()
		return false
	}
	e.wg.Add(1)
	e.lifeMu.RUnlock()
	return true
}

// Invoke 执行一次标准 JSON-Envelope 请求，始终返回合法 JSON 响应信封。
func (e *Engine) Invoke(ctx context.Context, reqJSON []byte) []byte {
	var env EnvelopeRequest
	if err := json.Unmarshal(reqJSON, &env); err != nil {
		return MarshalError("", NewError(pocketuni.CodeInvalidRequest, "请求信封 JSON 格式无效: "+err.Error(), http.StatusBadRequest, false))
	}
	if env.APIVersion != "" && env.APIVersion != APIVersion {
		return MarshalError(env.CallID, NewError(pocketuni.CodeInvalidRequest, "不支持的 api_version: "+env.APIVersion, http.StatusBadRequest, false))
	}
	method := strings.TrimSpace(env.Method)
	if method == "" {
		return MarshalError(env.CallID, NewError(pocketuni.CodeInvalidRequest, "method 不能为空", http.StatusBadRequest, false))
	}
	if method == "bridge.cancel" {
		if !e.acquireActive() {
			return MarshalError(env.CallID, NewError(pocketuni.CodeRuntimeClosed, "引擎未初始化或已关闭", http.StatusGone, false))
		}
		defer e.wg.Done()
		var p struct {
			CallID string `json:"call_id"`
		}
		if err := decodePayload(env.Payload, &p); err != nil {
			return MarshalError(env.CallID, err)
		}
		cancelled := e.Cancel(p.CallID)
		return MarshalOK(env.CallID, map[string]any{"call_id": p.CallID, "cancelled": cancelled})
	}
	return e.InvokeMethod(ctx, env.CallID, method, env.Payload)
}

// InvokeMethod 直接以分离的 callID、method 与 payloadJSON 执行命令，返回标准 JSON 响应信封。
func (e *Engine) InvokeMethod(parentCtx context.Context, callID, method string, payloadJSON []byte) []byte {
	if !e.acquireActive() {
		return MarshalError(callID, NewError(pocketuni.CodeRuntimeClosed, "引擎未初始化或已关闭", http.StatusGone, false))
	}
	defer e.wg.Done()

	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	stopBase := context.AfterFunc(e.baseCtx, cancel)
	defer func() {
		stopBase()
		cancel()
	}()

	var token uint64
	if callID != "" {
		token = e.seqGen.Add(1)
		e.callsMu.Lock()
		if prev, ok := e.calls[callID]; ok {
			prev.cancel()
		}
		e.calls[callID] = activeCall{token: token, cancel: cancel}
		e.callsMu.Unlock()
		defer func() {
			e.callsMu.Lock()
			if cur, ok := e.calls[callID]; ok && cur.token == token {
				delete(e.calls, callID)
			}
			e.callsMu.Unlock()
		}()
	}

	result, err := e.dispatch(ctx, strings.TrimSpace(method), payloadJSON)
	if err != nil {
		return MarshalError(callID, err)
	}
	return MarshalOK(callID, result)
}

// Cancel 从任意协程/线程协作式取消指定 callID 对应的在途调用。
func (e *Engine) Cancel(callID string) bool {
	if e == nil || callID == "" {
		return false
	}
	e.callsMu.Lock()
	entry, ok := e.calls[callID]
	e.callsMu.Unlock()
	if !ok {
		return false
	}
	entry.cancel()
	return true
}

// Close 关闭引擎，取消所有在途同步调用与后台任务并等待其安全退出。
func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.lifeMu.Lock()
	if e.closed {
		e.lifeMu.Unlock()
		return
	}
	e.closed = true
	e.lifeMu.Unlock()

	e.baseCancel()
	e.SetEventSink(nil)

	e.callsMu.Lock()
	for _, entry := range e.calls {
		entry.cancel()
	}
	e.calls = map[string]activeCall{}
	e.callsMu.Unlock()

	e.jobsMu.Lock()
	for _, job := range e.jobs {
		job.cancel()
	}
	e.jobsMu.Unlock()

	e.wg.Wait()
	if e.client != nil {
		e.client.Close()
	}
}

func decodeStrictJSON(raw []byte, target any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	return nil
}

func decodePayload(raw []byte, target any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if err := json.Unmarshal(trimmed, target); err != nil {
		return NewError(pocketuni.CodeInvalidRequest, "请求参数 JSON 格式无效: "+err.Error(), http.StatusBadRequest, false)
	}
	return nil
}
