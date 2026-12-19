package pocketuni

import (
	"errors"
	"fmt"
	"strings"
)

// APIError 表示平台返回的业务错误或 HTTP 错误。
type APIError struct {
	Code       int
	Message    string
	HTTPStatus int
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

// AsAPIError 将错误转换为 APIError。
func AsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

// IsUnauthorized 判断错误是否为登录失效。
func IsUnauthorized(err error) bool {
	apiErr, ok := AsAPIError(err)
	if !ok {
		return false
	}
	return apiErr.Code == 401 || strings.Contains(strings.ToLower(apiErr.Message), "please login")
}

// ErrUnauthorized 表示登录状态已失效。
var ErrUnauthorized = errors.New("pocketuni: 登录状态已失效")

// MaterialsRequiredError 表示该活动报名前需要填写报名材料。
type MaterialsRequiredError struct {
	ActivityID int64
	Fields     []JoinMaterialField
}

func (e *MaterialsRequiredError) Error() string {
	return fmt.Sprintf("pocketuni: 活动 %d 需要填写 %d 项报名材料", e.ActivityID, len(e.Fields))
}
