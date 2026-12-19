// Package bridge 提供语言无关的 JSON-Envelope 命令调度总线、协作式 CallID 取消管理、
// 后台抢活动任务事件流（推/拉双模）与宿主传输/会话/事件回调反向桥接。
//
// 移动端 gomobile 门面（adapters/mobile）、C-ABI 原生库（adapters/cabi）、
// WASM 纯计算入口（adapters/wasm）与独立 Sidecar（cmd/pocketuni-bridge）
// 均统一委托本包执行，保证全生态的请求、响应、错误码与取消语义完全一致。
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/grab"
)

// APIVersion 标识 JSON-Envelope 跨语言契约版本。
const APIVersion = "v1"

// ABIVersion 标识 C-ABI 与移动端绑定版本号。
const ABIVersion uint32 = 1

// BuildVersion 由构建脚本通过 -ldflags 注入，开发态默认为 "dev"。
var BuildVersion = "dev"

// EnvelopeRequest 是统一的 JSON-Envelope 请求信封。
type EnvelopeRequest struct {
	APIVersion string          `json:"api_version,omitempty"`
	CallID     string          `json:"call_id,omitempty"`
	Method     string          `json:"method"`
	Payload    json.RawMessage `json:"payload,omitempty"`
}

// BridgeError 是跨语言统一的结构化错误载荷。
type BridgeError struct {
	Code         string         `json:"code"`
	Message      string         `json:"message"`
	HTTPStatus   int            `json:"http_status,omitempty"`
	Retryable    bool           `json:"retryable"`
	UpstreamCode int            `json:"upstream_code,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
}

func (e *BridgeError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

// NewError 构造结构化桥接错误。
func NewError(code, message string, httpStatus int, retryable bool) *BridgeError {
	return &BridgeError{
		Code:       code,
		Message:    message,
		HTTPStatus: httpStatus,
		Retryable:  retryable,
	}
}

// WithDetails 为错误附加结构化诊断字段。
func (e *BridgeError) WithDetails(details map[string]any) *BridgeError {
	if e == nil {
		return nil
	}
	e.Details = details
	return e
}

// EnvelopeResponse 是统一的 JSON-Envelope 响应信封。
type EnvelopeResponse struct {
	APIVersion string          `json:"api_version"`
	CallID     string          `json:"call_id,omitempty"`
	OK         bool            `json:"ok"`
	Data       json.RawMessage `json:"data,omitempty"`
	Error      *BridgeError    `json:"error,omitempty"`
}

// MarshalOK 将成功结果编码为标准 v1 响应信封 JSON。
func MarshalOK(callID string, data any) []byte {
	var raw json.RawMessage
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			return MarshalError(callID, NewError(pocketuni.CodeInternal, "响应序列化失败: "+err.Error(), http.StatusInternalServerError, false))
		}
		raw = encoded
	}
	out, _ := json.Marshal(EnvelopeResponse{
		APIVersion: APIVersion,
		CallID:     callID,
		OK:         true,
		Data:       raw,
	})
	return out
}

// MarshalError 将任意 Go error 归一化为携带稳定机器码的标准 v1 错误信封 JSON。
func MarshalError(callID string, err error) []byte {
	out, _ := json.Marshal(EnvelopeResponse{
		APIVersion: APIVersion,
		CallID:     callID,
		OK:         false,
		Error:      NormalizeError(err),
	})
	return out
}

// NormalizeError 将任意 Go error 映射为稳定结构化 BridgeError。
func NormalizeError(err error) *BridgeError {
	if err == nil {
		return NewError(pocketuni.CodeInternal, "未知错误", http.StatusInternalServerError, false)
	}
	var bridgeErr *BridgeError
	if errors.As(err, &bridgeErr) && bridgeErr != nil {
		cp := *bridgeErr
		if cp.Code == "" {
			cp.Code = pocketuni.CodeInternal
		}
		return &cp
	}
	if errors.Is(err, pocketuni.ErrInvalidArgument) {
		return NewError(pocketuni.CodeInvalidRequest, err.Error(), http.StatusBadRequest, false)
	}
	var mobileErr *pocketuni.MobileVerificationRequiredError
	if errors.As(err, &mobileErr) {
		return NewError(pocketuni.CodeMobileVerificationRequired, mobileErr.Error(), http.StatusForbidden, false).
			WithDetails(map[string]any{"result": mobileErr.Result})
	}
	var matErr *pocketuni.MaterialsRequiredError
	if errors.As(err, &matErr) {
		return NewError(pocketuni.CodeMaterialsRequired, matErr.Error(), http.StatusUnprocessableEntity, false).
			WithDetails(map[string]any{
				"activityId": matErr.ActivityID,
				"fields":     matErr.Fields,
			})
	}
	if pocketuni.IsUnauthorized(err) {
		be := NewError(pocketuni.CodeUnauthorized, err.Error(), http.StatusUnauthorized, false)
		if apiErr, ok := pocketuni.AsAPIError(err); ok {
			be.UpstreamCode = apiErr.Code
		}
		return be
	}
	if apiErr, ok := pocketuni.AsAPIError(err); ok {
		code := pocketuni.CodeAPIError
		status := apiErr.HTTPStatus
		if status <= 0 {
			status = http.StatusBadGateway
		}
		if apiErr.HTTPStatus == http.StatusTooManyRequests || apiErr.Code == http.StatusTooManyRequests {
			code = pocketuni.CodeRateLimited
			status = http.StatusTooManyRequests
		}
		be := NewError(code, apiErr.Message, status, grab.IsRetryableError(apiErr))
		be.UpstreamCode = apiErr.Code
		return be
	}
	if protoErr, ok := pocketuni.AsProtocolError(err); ok {
		status := protoErr.HTTPStatus
		if status <= 0 {
			status = http.StatusBadGateway
		}
		return NewError(pocketuni.CodeProtocol, protoErr.Message, status, false)
	}
	if errors.Is(err, context.Canceled) {
		return NewError(pocketuni.CodeCancelled, "调用已取消", 499, false)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return NewError(pocketuni.CodeTimeout, "调用超时", http.StatusGatewayTimeout, true)
	}
	var transportErr *pocketuni.TransportError
	if errors.As(err, &transportErr) {
		return NewError(pocketuni.CodeTransport, transportErr.Error(), http.StatusBadGateway, true)
	}
	return NewError(pocketuni.CodeInternal, err.Error(), http.StatusInternalServerError, false)
}

// UnmarshalEnvelope 解析标准 v1 响应信封并解码成功载荷。
func UnmarshalEnvelope[T any](raw []byte) (T, *BridgeError) {
	var zero T
	var env EnvelopeResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		return zero, NewError(pocketuni.CodeInvalidRequest, "桥接响应信封格式无效", http.StatusBadRequest, false)
	}
	if !env.OK {
		if env.Error != nil {
			return zero, env.Error
		}
		return zero, NewError(pocketuni.CodeInternal, "桥接调用失败", http.StatusInternalServerError, false)
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return zero, nil
	}
	var val T
	if err := json.Unmarshal(env.Data, &val); err != nil {
		return zero, NewError(pocketuni.CodeInternal, "桥接响应数据解析失败: "+err.Error(), http.StatusInternalServerError, false)
	}
	return val, nil
}
