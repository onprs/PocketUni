package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

const maxBridgeRequestBytes = 64 << 20

type httpBridgeServer struct {
	reg           *bridge.Registry
	defaultHandle uint64
	token         string
	maxBodyBytes  int64

	closeCtx    context.Context
	closeCancel context.CancelFunc

	mu       sync.Mutex
	closed   bool
	handles  map[uint64]struct{}
	closeOne sync.Once
}

func newHTTPBridgeServer(defaultConfigJSON []byte, token string) (*httpBridgeServer, error) {
	reg := bridge.NewRegistry()
	handle, envRaw := reg.CreateEngine(defaultConfigJSON, bridge.HostHooks{})
	if handle == 0 {
		_, bErr := bridge.UnmarshalEnvelope[any](envRaw)
		if bErr != nil {
			return nil, bErr
		}
		return nil, errors.New("创建默认桥接引擎失败")
	}
	closeCtx, closeCancel := context.WithCancel(context.Background())
	return &httpBridgeServer{
		reg:           reg,
		defaultHandle: handle,
		token:         strings.TrimSpace(token),
		maxBodyBytes:  maxBridgeRequestBytes,
		closeCtx:      closeCtx,
		closeCancel:   closeCancel,
		handles:       map[uint64]struct{}{handle: {}},
	}, nil
}

func (s *httpBridgeServer) Close() {
	s.closeOne.Do(func() {
		s.closeCancel()
		s.mu.Lock()
		s.closed = true
		s.handles = map[uint64]struct{}{}
		s.mu.Unlock()
		s.reg.CloseAll()
	})
}

func (s *httpBridgeServer) requestContext(r *http.Request) (context.Context, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	stopClose := context.AfterFunc(s.closeCtx, cancel)
	return ctx, func() {
		stopClose()
		cancel()
	}
}

func (s *httpBridgeServer) resolveHandle(handle uint64) uint64 {
	if handle == 0 {
		return s.defaultHandle
	}
	return handle
}

func (s *httpBridgeServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/meta", s.withAuth(s.handleMeta))
	mux.HandleFunc("POST /v1/engines", s.withAuth(s.handleCreateEngine))
	mux.HandleFunc("DELETE /v1/engines/{handle}", s.withAuth(s.handleCloseEngine))
	mux.HandleFunc("POST /v1/invoke", s.withAuth(s.handleInvoke))
	mux.HandleFunc("POST /v1/cancel", s.withAuth(s.handleCancel))
	mux.HandleFunc("POST /v1/jobs", s.withAuth(s.handleStartJob))
	mux.HandleFunc("DELETE /v1/jobs/{jobID}", s.withAuth(s.handleStopJob))
	mux.HandleFunc("GET /v1/jobs/{jobID}/events", s.withAuth(s.handlePollEvents))
	mux.HandleFunc("GET /v1/jobs/{jobID}/stream", s.withAuth(s.handleStreamEvents))
	return mux
}

func parseBearerAuth(header string) (scheme, token string, ok bool) {
	fields := strings.Fields(header)
	if len(fields) != 2 {
		return "", "", false
	}
	return fields[0], fields[1], true
}

func (s *httpBridgeServer) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token != "" {
			scheme, supplied, ok := parseBearerAuth(r.Header.Get("Authorization"))
			if !ok || !strings.EqualFold(scheme, "Bearer") {
				writeEnvelope(w, http.StatusUnauthorized, bridge.MarshalError("", bridge.NewError(pocketuni.CodeUnauthorized, "缺少有效的 Bearer 访问令牌", http.StatusUnauthorized, false)))
				return
			}
			if subtle.ConstantTimeCompare([]byte(supplied), []byte(s.token)) != 1 {
				writeEnvelope(w, http.StatusUnauthorized, bridge.MarshalError("", bridge.NewError(pocketuni.CodeUnauthorized, "访问令牌无效", http.StatusUnauthorized, false)))
				return
			}
		}
		next(w, r)
	}
}

func writeEnvelope(w http.ResponseWriter, status int, envJSON []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(envJSON)
}

func (s *httpBridgeServer) readLimitedBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	limit := s.maxBodyBytes
	if limit <= 0 {
		limit = maxBridgeRequestBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	defer r.Body.Close()
	return io.ReadAll(r.Body)
}

func writeReadBodyError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeEnvelope(w, http.StatusRequestEntityTooLarge, bridge.MarshalError("", bridge.NewError(pocketuni.CodePayloadTooLarge, "请求体超出单请求大小上限", http.StatusRequestEntityTooLarge, false)))
		return
	}
	writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInvalidRequest, "读取请求体失败", http.StatusBadRequest, false)))
}

func (s *httpBridgeServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeEnvelope(w, http.StatusOK, bridge.MarshalOK("", map[string]any{"status": "ok"}))
}

func (s *httpBridgeServer) handleMeta(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := s.requestContext(r)
	defer cancel()
	resp := s.reg.Invoke(ctx, s.defaultHandle, []byte(`{"api_version":"v1","method":"meta.info"}`))
	writeEnvelope(w, http.StatusOK, resp)
}

func (s *httpBridgeServer) handleCreateEngine(w http.ResponseWriter, r *http.Request) {
	raw, err := s.readLimitedBody(w, r)
	if err != nil {
		writeReadBodyError(w, err)
		return
	}
	handle, envRaw := s.reg.CreateEngine(raw, bridge.HostHooks{})
	if handle == 0 {
		writeEnvelope(w, http.StatusBadRequest, envRaw)
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.reg.CloseEngine(handle)
		writeEnvelope(w, http.StatusGone, bridge.MarshalError("", bridge.NewError(pocketuni.CodeRuntimeClosed, "服务已关闭", http.StatusGone, false)))
		return
	}
	s.handles[handle] = struct{}{}
	s.mu.Unlock()
	writeEnvelope(w, http.StatusOK, envRaw)
}

func (s *httpBridgeServer) handleCloseEngine(w http.ResponseWriter, r *http.Request) {
	handleStr := r.PathValue("handle")
	handle, err := strconv.ParseUint(handleStr, 10, 64)
	if err != nil || handle == 0 {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInvalidRequest, "引擎 handle 无效", http.StatusBadRequest, false)))
		return
	}
	if handle == s.defaultHandle {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInvalidRequest, "禁止关闭默认引擎句柄", http.StatusBadRequest, false)))
		return
	}
	s.mu.Lock()
	delete(s.handles, handle)
	s.mu.Unlock()
	closed := s.reg.CloseEngine(handle)
	writeEnvelope(w, http.StatusOK, bridge.MarshalOK("", map[string]any{"handle": handle, "closed": closed}))
}

func (s *httpBridgeServer) handleInvoke(w http.ResponseWriter, r *http.Request) {
	raw, err := s.readLimitedBody(w, r)
	if err != nil {
		writeReadBodyError(w, err)
		return
	}
	var req struct {
		Handle     uint64          `json:"handle"`
		APIVersion string          `json:"api_version"`
		CallID     string          `json:"call_id"`
		Method     string          `json:"method"`
		Payload    json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInvalidRequest, "请求 JSON 格式无效: "+err.Error(), http.StatusBadRequest, false)))
		return
	}
	envBytes, _ := json.Marshal(bridge.EnvelopeRequest{
		APIVersion: req.APIVersion,
		CallID:     req.CallID,
		Method:     req.Method,
		Payload:    req.Payload,
	})
	ctx, cancel := s.requestContext(r)
	defer cancel()
	resp := s.reg.Invoke(ctx, s.resolveHandle(req.Handle), envBytes)
	writeEnvelope(w, http.StatusOK, resp)
}

func (s *httpBridgeServer) handleCancel(w http.ResponseWriter, r *http.Request) {
	raw, err := s.readLimitedBody(w, r)
	if err != nil {
		writeReadBodyError(w, err)
		return
	}
	var req struct {
		Handle uint64 `json:"handle"`
		CallID string `json:"call_id"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || strings.TrimSpace(req.CallID) == "" {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInvalidRequest, "call_id 不能为空", http.StatusBadRequest, false)))
		return
	}
	cancelled := s.reg.Cancel(s.resolveHandle(req.Handle), req.CallID)
	writeEnvelope(w, http.StatusOK, bridge.MarshalOK("", map[string]any{"call_id": req.CallID, "cancelled": cancelled}))
}

func (s *httpBridgeServer) handleStartJob(w http.ResponseWriter, r *http.Request) {
	raw, err := s.readLimitedBody(w, r)
	if err != nil {
		writeReadBodyError(w, err)
		return
	}
	var req struct {
		Handle uint64          `json:"handle"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInvalidRequest, "任务请求 JSON 格式无效", http.StatusBadRequest, false)))
		return
	}
	method := strings.TrimSpace(req.Method)
	if method == "" {
		method = "grab.run"
	}
	resp := s.reg.StartJob(s.resolveHandle(req.Handle), method, req.Params)
	writeEnvelope(w, http.StatusOK, resp)
}

func parseOptionalUint64Query(r *http.Request, key string) (uint64, *bridge.BridgeError) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return 0, nil
	}
	val, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, bridge.NewError(pocketuni.CodeInvalidRequest, fmt.Sprintf("查询参数 %s 无效: %q", key, raw), http.StatusBadRequest, false)
	}
	return val, nil
}

func parseOptionalNonNegInt64Query(r *http.Request, key string) (int64, bool, *bridge.BridgeError) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return 0, false, nil
	}
	val, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || val < 0 {
		return 0, false, bridge.NewError(pocketuni.CodeInvalidRequest, fmt.Sprintf("查询参数 %s 必须为非负整数: %q", key, raw), http.StatusBadRequest, false)
	}
	return val, true, nil
}

func (s *httpBridgeServer) handleStopJob(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobID")
	handle, qErr := parseOptionalUint64Query(r, "handle")
	if qErr != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", qErr))
		return
	}
	resp := s.reg.StopJob(s.resolveHandle(handle), jobID)
	writeEnvelope(w, http.StatusOK, resp)
}

func (s *httpBridgeServer) handlePollEvents(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobID")
	handle, qErr := parseOptionalUint64Query(r, "handle")
	if qErr != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", qErr))
		return
	}
	afterSeq, _, qErr := parseOptionalNonNegInt64Query(r, "after_seq")
	if qErr != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", qErr))
		return
	}
	waitMS, _, qErr := parseOptionalNonNegInt64Query(r, "wait_ms")
	if qErr != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", qErr))
		return
	}

	ctx, cancel := s.requestContext(r)
	defer cancel()
	resp := s.reg.PollEventsContext(ctx, s.resolveHandle(handle), jobID, afterSeq, waitMS)
	writeEnvelope(w, http.StatusOK, resp)
}

func (s *httpBridgeServer) handleStreamEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeEnvelope(w, http.StatusInternalServerError, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInternal, "当前服务不支持 SSE 流式推送", http.StatusInternalServerError, false)))
		return
	}
	jobID := r.PathValue("jobID")
	handle, qErr := parseOptionalUint64Query(r, "handle")
	if qErr != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", qErr))
		return
	}
	afterSeq, hasAfterSeq, qErr := parseOptionalNonNegInt64Query(r, "after_seq")
	if qErr != nil {
		writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", qErr))
		return
	}
	// 兼容标准 SSE 断线重连请求头 Last-Event-ID（仅在未显式传入 after_seq 时采用）。
	if !hasAfterSeq {
		if lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastID != "" {
			val, err := strconv.ParseInt(lastID, 10, 64)
			if err != nil || val < 0 {
				writeEnvelope(w, http.StatusBadRequest, bridge.MarshalError("", bridge.NewError(pocketuni.CodeInvalidRequest, "请求头 Last-Event-ID 必须为非负整数", http.StatusBadRequest, false)))
				return
			}
			afterSeq = val
		}
	}
	resolved := s.resolveHandle(handle)

	ctx, cancel := s.requestContext(r)
	defer cancel()

	// 先做一次非阻塞探测校验 jobID 有效性。
	firstRaw := s.reg.PollEventsContext(ctx, resolved, jobID, afterSeq, 0)
	first, bErr := bridge.UnmarshalEnvelope[bridge.JobPollResult](firstRaw)
	if bErr != nil {
		status := bErr.HTTPStatus
		if status <= 0 {
			status = http.StatusBadRequest
		}
		writeEnvelope(w, status, firstRaw)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	writeEvents := func(poll bridge.JobPollResult) {
		for _, ev := range poll.Events {
			data, _ := json.Marshal(ev)
			_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, data)
			if ev.Seq > afterSeq {
				afterSeq = ev.Seq
			}
		}
		flusher.Flush()
	}

	writeEvents(first)
	if first.Done {
		return
	}

	for {
		if ctx.Err() != nil {
			return
		}
		raw := s.reg.PollEventsContext(ctx, resolved, jobID, afterSeq, 15_000)
		poll, err := bridge.UnmarshalEnvelope[bridge.JobPollResult](raw)
		if err != nil {
			return
		}
		if len(poll.Events) > 0 {
			writeEvents(poll)
		} else {
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
		if poll.Done {
			return
		}
	}
}

func isLoopbackListen(addr string) bool {
	if isUnixListen(addr) {
		return true
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
