// Package main 提供纯离线计算原语的 WASM（wasip1 / js）适配入口。
//
// 仅开放无网络依赖的确定性计算方法（meta.info、sign.generate、sign.verify、
// materials.prepare、time.parse、time.estimate_offset 与 grab.is_retryable），
// 供浏览器扩展、前端预处理或边缘沙箱直接复用。
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

var allowedComputeMethods = map[string]bool{
	"meta.info":            true,
	"sign.generate":        true,
	"sign.verify":          true,
	"materials.prepare":    true,
	"time.parse":           true,
	"time.estimate_offset": true,
	"grab.is_retryable":    true,
}

func computeMethodList() []string {
	list := make([]string, 0, len(allowedComputeMethods))
	for m := range allowedComputeMethods {
		list = append(list, m)
	}
	sort.Strings(list)
	return list
}

func newComputeEngine() (*bridge.Engine, error) {
	return bridge.NewEngine(nil, bridge.HostHooks{})
}

func invokeCompute(eng *bridge.Engine, reqJSON []byte) []byte {
	var peek struct {
		APIVersion string `json:"api_version"`
		CallID     string `json:"call_id"`
		Method     string `json:"method"`
	}
	if err := json.Unmarshal(reqJSON, &peek); err == nil {
		if peek.APIVersion != "" && peek.APIVersion != bridge.APIVersion {
			return bridge.MarshalError(
				peek.CallID,
				bridge.NewError(pocketuni.CodeInvalidRequest, "不支持的 api_version: "+peek.APIVersion, http.StatusBadRequest, false),
			)
		}
		method := strings.TrimSpace(peek.Method)
		if method == "meta.info" {
			return bridge.MarshalOK(peek.CallID, map[string]any{
				"api_version":   bridge.APIVersion,
				"abi_version":   bridge.ABIVersion,
				"sdk_version":   pocketuni.Version,
				"build_version": bridge.BuildVersion,
				"mode":          "wasm-compute",
				"methods":       computeMethodList(),
				"job_methods":   []string{},
			})
		}
		if method != "" && !allowedComputeMethods[method] {
			return bridge.MarshalError(
				peek.CallID,
				bridge.NewError(pocketuni.CodeUnknownMethod, "WASM 纯计算内核不支持该方法", http.StatusNotFound, false).
					WithDetails(map[string]any{"method": method}),
			)
		}
	}
	return eng.Invoke(context.Background(), reqJSON)
}
