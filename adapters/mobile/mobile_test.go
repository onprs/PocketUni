package pocketunimobile_test

import (
	"encoding/json"
	"testing"

	mobile "github.com/onprs/PocketUni/adapters/mobile"
	"github.com/onprs/PocketUni/bridge"
	"github.com/onprs/PocketUni/pocketunitest"
)

func TestMobileRuntimeBasicInvoke(t *testing.T) {
	if mobile.ABIVersion() != int(bridge.ABIVersion) {
		t.Fatalf("unexpected ABIVersion: %d", mobile.ABIVersion())
	}
	srv := pocketunitest.NewServer(t, &pocketunitest.State{})
	cfg, _ := json.Marshal(bridge.RuntimeConfig{BaseURL: srv.URL, Device: "android"})
	rt, err := mobile.NewRuntime(string(cfg))
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	resp := rt.Invoke(`{"api_version":"v1","call_id":"m1","method":"school.list"}`)
	var env bridge.EnvelopeResponse
	if err := json.Unmarshal([]byte(resp), &env); err != nil || !env.OK {
		t.Fatalf("mobile school.list failed: %s (%v)", resp, err)
	}
	if rt.Cancel("non-existent") {
		t.Fatalf("expected false for non-existent call")
	}
}

func TestMobileRuntimeRejectsUnknownConfigFields(t *testing.T) {
	if _, err := mobile.NewRuntime(`{"unknown_field":1}`); err == nil {
		t.Fatalf("expected error for unknown RuntimeConfig field")
	}
}
