package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
	"github.com/onprs/PocketUni/pocketunitest"
)

func TestHTTPBridgeAuthInvokeAndSSEStream(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			42: pocketunitest.MockDetail("SSE 演练活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	upstream := pocketunitest.NewServer(t, state)
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		BaseURL: upstream.URL,
		Token:   pocketunitest.DefaultToken,
		SID:     pocketunitest.DefaultSID,
	})

	srv, err := newHTTPBridgeServer(cfgJSON, "secret-token")
	if err != nil {
		t.Fatalf("newHTTPBridgeServer failed: %v", err)
	}
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /healthz 无需鉴权
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz failed: %v status=%v", err, resp)
	}
	resp.Body.Close()

	// 2. /v1/meta 未带令牌返回 401
	resp, err = http.Get(ts.URL + "/v1/meta")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %v", resp)
	}
	resp.Body.Close()

	doAuth := func(method, path, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("Do %s %s: %v", method, path, err)
		}
		return r
	}

	// 3. POST /v1/invoke
	r := doAuth(http.MethodPost, "/v1/invoke", `{"api_version":"v1","call_id":"h1","method":"school.list"}`)
	raw, _ := io.ReadAll(r.Body)
	r.Body.Close()
	var env bridge.EnvelopeResponse
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("/v1/invoke failed: %s", raw)
	}

	// 4. 启动 grab 任务并通过 SSE /v1/jobs/{jobID}/stream 接收完整事件流
	r = doAuth(http.MethodPost, "/v1/jobs", `{"method":"grab.run","params":{"ids":[42],"dry_run":true,"once":true}}`)
	raw, _ = io.ReadAll(r.Body)
	r.Body.Close()
	started, bErr := bridge.UnmarshalEnvelope[bridge.JobStartResult](raw)
	if bErr != nil || started.JobID == "" {
		t.Fatalf("/v1/jobs failed: %s (%v)", raw, bErr)
	}

	r = doAuth(http.MethodGet, "/v1/jobs/"+started.JobID+"/stream", "")
	streamBody, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !strings.Contains(string(streamBody), "event: dry_run") || !strings.Contains(string(streamBody), "event: completed") {
		t.Fatalf("unexpected SSE stream (status=%d): %s", r.StatusCode, streamBody)
	}
}

func TestNonLoopbackRequiresToken(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"serve", "--listen", "0.0.0.0:18775"}, strings.NewReader(""), &stdout, &stderr)
	if err == nil {
		t.Fatalf("expected error when serving 0.0.0.0 without token")
	}
}

func TestStdioServerNDJSON(t *testing.T) {
	input := "{\"api_version\":\"v1\",\"call_id\":\"s1\",\"method\":\"meta.info\"}\n" +
		"{\"api_version\":\"v1\",\"call_id\":\"s2\",\"method\":\"sign.generate\",\"payload\":{\"client\":\"web\"}}\n"
	var stdout bytes.Buffer
	srv, err := newStdioServer(nil, strings.NewReader(input), &stdout)
	if err != nil {
		t.Fatalf("newStdioServer failed: %v", err)
	}
	if err := srv.Run(context.Background()); err != nil {
		t.Fatalf("stdio Run failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 response lines, got %d: %s", len(lines), stdout.String())
	}
	for _, line := range lines {
		var env bridge.EnvelopeResponse
		if err := json.Unmarshal([]byte(line), &env); err != nil || !env.OK {
			t.Fatalf("invalid stdio response line: %s (%v)", line, err)
		}
	}
}

func TestHTTPBridgeRejectsMalformedQueryParamsAndSupportsLastEventID(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			42: pocketunitest.MockDetail("SSE 断点续传活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	upstream := pocketunitest.NewServer(t, state)
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		BaseURL: upstream.URL,
		Token:   pocketunitest.DefaultToken,
		SID:     pocketunitest.DefaultSID,
	})
	srv, err := newHTTPBridgeServer(cfgJSON, "")
	if err != nil {
		t.Fatalf("newHTTPBridgeServer failed: %v", err)
	}
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	badQueries := []struct {
		method string
		path   string
		header map[string]string
	}{
		{http.MethodDelete, "/v1/jobs/j1?handle=abc", nil},
		{http.MethodGet, "/v1/jobs/j1/events?handle=abc", nil},
		{http.MethodGet, "/v1/jobs/j1/events?after_seq=-1", nil},
		{http.MethodGet, "/v1/jobs/j1/events?wait_ms=-5", nil},
		{http.MethodGet, "/v1/jobs/j1/stream?handle=abc", nil},
		{http.MethodGet, "/v1/jobs/j1/stream?after_seq=bad", nil},
		{http.MethodGet, "/v1/jobs/j1/stream", map[string]string{"Last-Event-ID": "bad"}},
	}
	for _, tc := range badQueries {
		req, _ := http.NewRequest(tc.method, ts.URL+tc.path, nil)
		for k, v := range tc.header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("Do %s %s: %v", tc.method, tc.path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s %s: expected 400, got %d (body=%s)", tc.method, tc.path, resp.StatusCode, raw)
		}
		if _, bErr := bridge.UnmarshalEnvelope[any](raw); bErr == nil || bErr.Code != pocketuni.CodeInvalidRequest {
			t.Fatalf("%s %s: expected invalid_request, got %+v", tc.method, tc.path, bErr)
		}
	}

	// 启动演练任务，等待完成后验证 Last-Event-ID 断点续传。
	resp, err := http.Post(ts.URL+"/v1/jobs", "application/json", strings.NewReader(`{"method":"grab.run","params":{"ids":[42],"dry_run":true,"once":true}}`))
	if err != nil {
		t.Fatalf("start job failed: %v", err)
	}
	startRaw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	started, bErr := bridge.UnmarshalEnvelope[bridge.JobStartResult](startRaw)
	if bErr != nil || started.JobID == "" {
		t.Fatalf("unexpected start response: %s (%v)", startRaw, bErr)
	}

	// 拉满一次确保任务已完成并产生至少 2 条事件（seq 1 dry_run, seq 2 completed）。
	fullResp, err := http.Get(ts.URL + "/v1/jobs/" + started.JobID + "/stream")
	if err != nil {
		t.Fatalf("full stream failed: %v", err)
	}
	_, _ = io.ReadAll(fullResp.Body)
	fullResp.Body.Close()

	resumeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/jobs/"+started.JobID+"/stream", nil)
	resumeReq.Header.Set("Last-Event-ID", "1")
	resumeResp, err := http.DefaultClient.Do(resumeReq)
	if err != nil {
		t.Fatalf("resume stream failed: %v", err)
	}
	resumeBody, _ := io.ReadAll(resumeResp.Body)
	resumeResp.Body.Close()
	if resumeResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on Last-Event-ID resume, got %d (%s)", resumeResp.StatusCode, resumeBody)
	}
	bodyStr := string(resumeBody)
	if strings.Contains(bodyStr, "id: 1\n") || !strings.Contains(bodyStr, "event: completed") {
		t.Fatalf("Last-Event-ID did not skip seq 1: %s", bodyStr)
	}
}

func TestStdioServerExitsOnContextCancelWhileBlocked(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()

	var stdout bytes.Buffer
	srv, err := newStdioServer(nil, pr, &stdout)
	if err != nil {
		t.Fatalf("newStdioServer failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	time.Sleep(40 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled on cancel, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("stdioServer.Run blocked after context cancel")
	}
}
