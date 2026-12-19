//go:build cgo

package main

import (
	"encoding/json"
	"testing"

	"github.com/onprs/PocketUni/bridge"
)

func TestCABIRuntimeLifecycleAndInvoke(t *testing.T) {
	if got := callABIVersionForTest(); got != bridge.ABIVersion {
		t.Fatalf("unexpected abi version: %d", got)
	}

	// 非法配置返回 handle=0 及结构化 JSON 错误
	if h, errJSON := callRuntimeNewForTest(`{"unknown_field":1}`); h != 0 || errJSON == "" {
		t.Fatalf("expected invalid config error, got h=%d err=%s", h, errJSON)
	}

	handle, errJSON := callRuntimeNewForTest("")
	if handle == 0 {
		t.Fatalf("pocketuni_runtime_new failed: %s", errJSON)
	}
	defer callRuntimeFreeForTest(handle)

	req := `{"api_version":"v1","call_id":"cabi-1","method":"sign.generate","payload":{"client":"web"}}`
	rc, raw := callInvokeForTest(handle, req)
	if rc != pocketuniOK || len(raw) == 0 {
		t.Fatalf("pocketuni_invoke failed: rc=%d", rc)
	}
	var env bridge.EnvelopeResponse
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("unexpected cabi response: %s (%v)", raw, err)
	}

	if got := callCancelForTest(handle, "missing"); got != 0 {
		t.Fatalf("expected cancel=0 for missing call, got %d", got)
	}
	if got := callCancelForTest(999999, "missing"); got != pocketuniErrInvalidHandle {
		t.Fatalf("expected invalid handle error, got %d", got)
	}
}
