//go:build cgo

// Command cabi 导出极简稳定的 C-ABI 原生库入口，支持编译为 iOS c-archive（XCFramework）、
// Android NDK c-shared（.so）与桌面端共享库（.so / .dylib / .dll）。
package main

/*
#include <stdlib.h>
#include <stdint.h>
#include <stddef.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"unsafe"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

const (
	pocketuniOK               = 0
	pocketuniErrInvalidHandle = -1
	pocketuniErrInvalidArgs   = -2
	pocketuniErrOutOfMemory   = -3
	maxCABIInputBytes         = uint64(64 << 20)
)

type runtimeEntry struct {
	eng      *bridge.Engine
	inflight sync.WaitGroup
}

var (
	nextHandle atomic.Uint64
	handlesMu  sync.RWMutex
	handles    = make(map[uint64]*runtimeEntry)
)

func writeCBytes(data []byte, outPtr **C.char, outLen *C.size_t) bool {
	if outPtr == nil {
		return true
	}
	n := len(data)
	buf := C.malloc(C.size_t(n + 1))
	if buf == nil {
		*outPtr = nil
		if outLen != nil {
			*outLen = 0
		}
		return false
	}
	dst := unsafe.Slice((*byte)(buf), n+1)
	copy(dst, data)
	dst[n] = 0
	*outPtr = (*C.char)(buf)
	if outLen != nil {
		*outLen = C.size_t(n)
	}
	return true
}

func readCBytes(ptr *C.char, length C.size_t) ([]byte, bool) {
	uLen := uint64(length)
	if uLen == 0 {
		return nil, true
	}
	if ptr == nil || uLen > maxCABIInputBytes || uLen > math.MaxInt32 {
		return nil, false
	}
	return C.GoBytes(unsafe.Pointer(ptr), C.int(uLen)), true
}

func acquireHandle(handle uint64) *runtimeEntry {
	handlesMu.RLock()
	entry, ok := handles[handle]
	if ok && entry != nil {
		entry.inflight.Add(1)
	}
	handlesMu.RUnlock()
	if !ok {
		return nil
	}
	return entry
}

//export pocketuni_abi_version
func pocketuni_abi_version() C.uint32_t {
	return C.uint32_t(bridge.ABIVersion)
}

//export pocketuni_runtime_new
func pocketuni_runtime_new(configJSON *C.char, configLen C.size_t, errOut **C.char, errLen *C.size_t) C.uint64_t {
	if errOut != nil {
		*errOut = nil
	}
	if errLen != nil {
		*errLen = 0
	}
	rawBytes, ok := readCBytes(configJSON, configLen)
	if !ok {
		errBytes, _ := json.Marshal(bridge.NewError(pocketuni.CodeInvalidRequest, "配置参数指针无效或超过大小上限", http.StatusBadRequest, false))
		_ = writeCBytes(errBytes, errOut, errLen)
		return 0
	}
	eng, err := bridge.NewEngine(rawBytes, bridge.HostHooks{})
	if err != nil {
		errBytes, _ := json.Marshal(bridge.NormalizeError(err))
		_ = writeCBytes(errBytes, errOut, errLen)
		return 0
	}
	id := nextHandle.Add(1)
	handlesMu.Lock()
	handles[id] = &runtimeEntry{eng: eng}
	handlesMu.Unlock()
	return C.uint64_t(id)
}

//export pocketuni_runtime_free
func pocketuni_runtime_free(handle C.uint64_t) {
	id := uint64(handle)
	if id == 0 {
		return
	}
	handlesMu.Lock()
	entry, ok := handles[id]
	if ok {
		delete(handles, id)
	}
	handlesMu.Unlock()
	if !ok || entry == nil {
		return
	}
	entry.eng.Close()
	entry.inflight.Wait()
}

//export pocketuni_invoke
func pocketuni_invoke(handle C.uint64_t, reqJSON *C.char, reqLen C.size_t, respOut **C.char, respLen *C.size_t) C.int32_t {
	if respOut == nil {
		return pocketuniErrInvalidArgs
	}
	*respOut = nil
	if respLen != nil {
		*respLen = 0
	}
	entry := acquireHandle(uint64(handle))
	if entry == nil {
		return pocketuniErrInvalidHandle
	}
	defer entry.inflight.Done()

	reqBytes, ok := readCBytes(reqJSON, reqLen)
	if !ok || len(reqBytes) == 0 {
		return pocketuniErrInvalidArgs
	}
	resp := entry.eng.Invoke(context.Background(), reqBytes)
	if !writeCBytes(resp, respOut, respLen) {
		return pocketuniErrOutOfMemory
	}
	return pocketuniOK
}

//export pocketuni_cancel
func pocketuni_cancel(handle C.uint64_t, callID *C.char, callIDLen C.size_t) C.int32_t {
	entry := acquireHandle(uint64(handle))
	if entry == nil {
		return pocketuniErrInvalidHandle
	}
	defer entry.inflight.Done()

	idBytes, ok := readCBytes(callID, callIDLen)
	if !ok || len(idBytes) == 0 {
		return pocketuniErrInvalidArgs
	}
	if entry.eng.Cancel(string(idBytes)) {
		return 1
	}
	return 0
}

//export pocketuni_bytes_free
func pocketuni_bytes_free(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}

// 供 cabi_test.go 调用的内部包装函数（未标注 //export，不进入 C-ABI 导出表）。
func callABIVersionForTest() uint32 {
	return uint32(pocketuni_abi_version())
}

func callRuntimeNewForTest(cfg string) (uint64, string) {
	var cCfg *C.char
	if cfg != "" {
		cCfg = C.CString(cfg)
		defer C.free(unsafe.Pointer(cCfg))
	}
	var errPtr *C.char
	var errLen C.size_t
	h := uint64(pocketuni_runtime_new(cCfg, C.size_t(len(cfg)), &errPtr, &errLen))
	if errPtr != nil {
		defer pocketuni_bytes_free(errPtr)
		return h, string(C.GoBytes(unsafe.Pointer(errPtr), C.int(errLen)))
	}
	return h, ""
}

func callRuntimeFreeForTest(handle uint64) {
	pocketuni_runtime_free(C.uint64_t(handle))
}

func callInvokeForTest(handle uint64, req string) (int32, []byte) {
	cReq := C.CString(req)
	defer C.free(unsafe.Pointer(cReq))
	var respPtr *C.char
	var respLen C.size_t
	rc := int32(pocketuni_invoke(C.uint64_t(handle), cReq, C.size_t(len(req)), &respPtr, &respLen))
	if respPtr == nil {
		return rc, nil
	}
	defer pocketuni_bytes_free(respPtr)
	return rc, C.GoBytes(unsafe.Pointer(respPtr), C.int(respLen))
}

func callCancelForTest(handle uint64, callID string) int32 {
	cID := C.CString(callID)
	defer C.free(unsafe.Pointer(cID))
	return int32(pocketuni_cancel(C.uint64_t(handle), cID, C.size_t(len(callID))))
}

func main() {}
