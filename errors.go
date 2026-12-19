package pocketuni

import (
	"errors"
	"fmt"
	"strings"
)

// 跨语言稳定错误码常量，与 spec/v1/schema/error.schema.json 严格一致。
const (
	CodeInvalidConfig              = "invalid_config"
	CodeInvalidRequest             = "invalid_request"
	CodeUnknownMethod              = "unknown_method"
	CodeInternal                   = "internal_error"
	CodeCancelled                  = "cancelled"
	CodeTimeout                    = "timeout"
	CodeTransport                  = "transport_error"
	CodeProtocol                   = "protocol_error"
	CodeAPIError                   = "api_error"
	CodeUnauthorized               = "unauthorized"
	CodeMaterialsRequired          = "materials_required"
	CodeMobileVerificationRequired = "mobile_verification_required"
	CodeJobNotFound                = "job_not_found"
	CodeRuntimeClosed              = "runtime_closed"
	CodeRateLimited                = "rate_limited"
	CodePayloadTooLarge            = "payload_too_large"
)

// APIError 表示平台返回的业务错误或非 2xx HTTP 错误。
type APIError struct {
	Code       int    `json:"code"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"httpStatus"`
}

func (e *APIError) Error() string {
	if e.Message != "" {
		if e.HTTPStatus > 0 && e.HTTPStatus != 200 {
			return fmt.Sprintf("pocketuni: HTTP %d (code=%d): %s", e.HTTPStatus, e.Code, e.Message)
		}
		return fmt.Sprintf("pocketuni: code=%d: %s", e.Code, e.Message)
	}
	if e.HTTPStatus > 0 {
		return fmt.Sprintf("pocketuni: HTTP %d", e.HTTPStatus)
	}
	return fmt.Sprintf("pocketuni: code=%d", e.Code)
}

// TransportError 表示底层网络传输或请求执行失败。
type TransportError struct {
	Method string
	Path   string
	Err    error
}

func (e *TransportError) Error() string {
	return fmt.Sprintf("pocketuni: 请求 %s %s 失败: %v", e.Method, e.Path, e.Err)
}

func (e *TransportError) Unwrap() error { return e.Err }

// ProtocolError 表示服务端返回了无法按协议解析的响应。
type ProtocolError struct {
	Code       int
	HTTPStatus int
	Message    string
	Err        error
}

func (e *ProtocolError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("pocketuni: 协议错误 (HTTP %d, code=%d): %s: %v", e.HTTPStatus, e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("pocketuni: 协议错误 (HTTP %d, code=%d): %s", e.HTTPStatus, e.Code, e.Message)
}

func (e *ProtocolError) Unwrap() error { return e.Err }

// AsAPIError 将错误转换为 APIError。
func AsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

// AsProtocolError 将错误转换为 ProtocolError。
func AsProtocolError(err error) (*ProtocolError, bool) {
	var protoErr *ProtocolError
	if errors.As(err, &protoErr) {
		return protoErr, true
	}
	return nil, false
}

// IsUnauthorized 判断错误是否为登录失效。
func IsUnauthorized(err error) bool {
	if errors.Is(err, ErrUnauthorized) {
		return true
	}
	apiErr, ok := AsAPIError(err)
	if !ok {
		return false
	}
	return apiErr.Code == 401 || strings.Contains(strings.ToLower(apiErr.Message), "please login")
}

// ErrUnauthorized 表示登录状态已失效。
var ErrUnauthorized = errors.New("pocketuni: 登录状态已失效")

// ErrInvalidArgument 表示调用方传入了无效或缺失的业务参数。
var ErrInvalidArgument = errors.New("pocketuni: 参数无效")

// MaterialsRequiredError 表示该活动报名前需要填写报名材料。
type MaterialsRequiredError struct {
	ActivityID int64               `json:"activityId"`
	Fields     []JoinMaterialField `json:"fields"`
}

func (e *MaterialsRequiredError) Error() string {
	return fmt.Sprintf("pocketuni: 活动 %d 需要填写 %d 项报名材料", e.ActivityID, len(e.Fields))
}

// MobileVerificationRequiredError 表示登录流程要求先完成手机号验证，并保留完整登录响应供上层引导。
type MobileVerificationRequiredError struct {
	Result *LoginResult `json:"result"`
}

func (e *MobileVerificationRequiredError) Error() string {
	if e != nil && e.Result != nil && e.Result.MobileLogin.Phone != "" {
		return fmt.Sprintf("pocketuni: 登录需要验证手机号（%s）", e.Result.MobileLogin.Phone)
	}
	return "pocketuni: 登录需要验证手机号"
}
