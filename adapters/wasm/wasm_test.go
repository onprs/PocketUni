package main

import (
	"encoding/json"
	"reflect"
	"testing"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

func TestWASMComputeAllowsOfflineAndRejectsNetwork(t *testing.T) {
	eng, err := newComputeEngine()
	if err != nil {
		t.Fatalf("newComputeEngine failed: %v", err)
	}
	defer eng.Close()

	// 允许离线原语
	raw := invokeCompute(eng, []byte(`{"api_version":"v1","call_id":"w1","method":"sign.generate","payload":{"client":"web"}}`))
	var env bridge.EnvelopeResponse
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("sign.generate failed: %s (%v)", raw, err)
	}

	// 拒绝网络方法
	netRaw := invokeCompute(eng, []byte(`{"api_version":"v1","call_id":"w2","method":"school.list"}`))
	var netEnv bridge.EnvelopeResponse
	if err := json.Unmarshal(netRaw, &netEnv); err != nil || netEnv.OK || netEnv.Error == nil || netEnv.Error.Code != pocketuni.CodeUnknownMethod {
		t.Fatalf("expected unknown_method for network call in wasm, got: %s", netRaw)
	}
}

func TestWASMComputeMetaInfoExposesOnlyComputeMethods(t *testing.T) {
	eng, err := newComputeEngine()
	if err != nil {
		t.Fatalf("newComputeEngine failed: %v", err)
	}
	defer eng.Close()

	raw := invokeCompute(eng, []byte(`{"api_version":"v1","call_id":"w-meta","method":"meta.info"}`))
	meta, bErr := bridge.UnmarshalEnvelope[struct {
		Mode       string   `json:"mode"`
		Methods    []string `json:"methods"`
		JobMethods []string `json:"job_methods"`
	}](raw)
	if bErr != nil {
		t.Fatalf("meta.info failed: %v (raw=%s)", bErr, raw)
	}
	if meta.Mode != "wasm-compute" {
		t.Fatalf("expected mode=wasm-compute, got %q", meta.Mode)
	}
	wantMethods := []string{
		"grab.is_retryable",
		"materials.prepare",
		"meta.info",
		"sign.generate",
		"sign.verify",
		"time.estimate_offset",
		"time.parse",
	}
	if !reflect.DeepEqual(meta.Methods, wantMethods) {
		t.Fatalf("unexpected wasm meta methods: got=%v want=%v", meta.Methods, wantMethods)
	}
	if len(meta.JobMethods) != 0 {
		t.Fatalf("expected empty job_methods in wasm compute mode, got %v", meta.JobMethods)
	}
}
