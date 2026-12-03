// Package apierr defines the framework's standard API error type and helpers
// without importing HTTP framework, configuration, or logging packages.
package apierr

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

var (
	ErrorNotImplemented = NewError(
		http.StatusInternalServerError,
		"NotImplemented",
		"API 未实现",
	) // API NotImplemented.
	ErrorAccessDenied = NewError(
		http.StatusForbidden,
		"AccessDenied",
		"拒绝访问",
	) // Access denied.
	ErrorInappropriateJSON = NewError(
		http.StatusBadRequest,
		"InappropriateJSON",
		"json 格式错误",
	) // The JSON you provided was well-formed and valid, but not appropriate for this operation.
	ErrorInternalError = NewError(
		http.StatusInternalServerError,
		"InternalError",
		"服务器内部错误，请稍后重试！",
	) // We encountered an internal error. Please try again.
	ErrorInvalidHTTPRequest = NewError(
		http.StatusBadRequest,
		"InvalidHTTPRequest",
		"HTTP 请求参数错误",
	) // There was an error in the body of your HTTP request.
	ErrorInvalidURI = NewError(
		http.StatusBadRequest,
		"InvalidURI",
		"无效 URI",
	) // Could not parse the specified URI.
	ErrorMalformedJSON = NewError(
		http.StatusBadRequest,
		"MalformedJSON",
		"无效 json",
	) // The JSON you provided was not well-formed.
	ErrorInvalidVersion = NewError(
		http.StatusNotFound,
		"InvalidVersion",
		"无效 API 版本",
	) // The API version specified was invalid.
	ErrorOptInRequired = NewError(
		http.StatusForbidden,
		"OptInRequired",
		"需要订阅服务",
	) // A subscription for the service is required.
	ErrorRequestExpired = NewError(
		http.StatusBadRequest,
		"RequestExpired",
		"请求已过期",
	) // Request has expired.
	ErrorIdempotentParameterMismatch = NewError(
		http.StatusConflict,
		"IdempotentParameterMismatch",
		"幂等参数不匹配",
	) // The request uses the same client token as a previous, but non-identical request.
	ErrorSignatureDoesNotMatch = NewError(
		http.StatusBadRequest,
		"SignatureDoesNotMatch",
		"签名不匹配",
	) // The request signature we calculated does not match the signature you provided. Check your Secret Access Key and signing method. Consult the service documentation for details.
	ErrorResourceNotFound = NewError(
		http.StatusNotFound,
		"ResourceNotFound",
		"资源不存在",
	) // The resource was not found.
	ErrorResourceIsExists = NewError(http.StatusConflict, "ResourceIsExists", "资源已存在")
	ErrorIncorrectString  = NewError(http.StatusBadRequest, "IncorrectString", "字符串值不正确")
	ErrorAPINotFound      = NewError(
		http.StatusNotFound,
		"APINotFound",
		"API 不存在",
	) // The API was not found.
)

var _ error = (*Error)(nil)

// Error 公共错误结构
type Error struct {
	// Code 错误码
	Code string `json:"code"`

	// Message 详细错误信息
	Message string `json:"message,omitempty"`

	// RequestID 请求id，接收到请求的时候由中间件自动注入
	RequestID string `json:"requestId"`

	// StatusCode 状态码，推荐6位数字
	StatusCode int `json:"statusCode"`

	// Status HTTP状态码，JSON中忽略
	Status int `json:"-"`

	cause error
}

func (e *Error) Error() string {
	// 只返回错误信息，不返回错误码和请求ID
	return e.Message
}

// Unwrap preserves the original error when adding framework error context.
func (e *Error) Unwrap() error { return e.cause }

func (e *Error) SetStatusCode(appCode int) {
	if e.StatusCode != 0 {
		return
	}
	e.StatusCode = e.Status
	if appCode != 0 {
		code, err := strconv.Atoi(fmt.Sprintf("%d%d", appCode, e.Status))
		if err == nil {
			e.StatusCode = code
		}
	}
}

func NewError(status int, code string, message string) error {
	return &Error{
		Status:  status,
		Code:    code,
		Message: message,
	}
}

func NewEmptyParameter(parameterName string) error {
	return &Error{
		Status:  http.StatusBadRequest,
		Code:    "InvalidParameter",
		Message: "Parameter " + parameterName + " is empty",
	}
}

func NewInvalidParameter(message string) error {
	return &Error{
		Status:  http.StatusBadRequest,
		Code:    "InvalidParameter",
		Message: message,
	}
}

func NewResourceIsExists(message string) error {
	return &Error{
		Status:  http.StatusConflict,
		Code:    "ResourceIsExists",
		Message: message,
	}
}

func New(err error) *Error { return Normalize(err, false) }

// Normalize converts err into a public Error, hiding internal details unless debug is true.
func Normalize(err error, debug bool) *Error {
	if err == nil {
		return nil
	}

	var e *Error
	if errors.As(err, &e) && e != nil {
		message := e.Message
		if e.Status == 0 || e.Status == http.StatusInternalServerError ||
			(e.Status > http.StatusInternalServerError &&
				(e.cause != nil || err != e || e.Code == "InternalError")) {
			message = ErrorInternalError.Error()
			if debug {
				message = err.Error()
			}
		}
		return &Error{
			Status:     e.Status,
			Code:       e.Code,
			Message:    message,
			RequestID:  e.RequestID,
			StatusCode: e.StatusCode,
			cause:      err,
		}
	}
	message := ErrorInternalError.Error()
	if debug {
		message = err.Error()
	}
	return &Error{Status: http.StatusInternalServerError, Code: "InternalError", Message: message, cause: err}
}

// IsStatusCode check error's http status code equal to targetCode
func IsStatusCode(err error, targetCode int) bool {
	var e *Error
	return errors.As(err, &e) && e != nil && e.Status == targetCode
}

func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e != nil && e.Code == code
}

// Wrap returns a new error with wrap message
func Wrap(err error, message string) error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) && e != nil {
		return &Error{
			Code:       e.Code,
			Message:    message + " " + err.Error(),
			RequestID:  e.RequestID,
			StatusCode: e.StatusCode,
			Status:     e.Status,
			cause:      err,
		}
	}
	return fmt.Errorf("%s: %w", message, err)
}

// WithMessage returns a new error with new message
func WithMessage(err error, message string) error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) && e != nil {
		return &Error{
			Code:       e.Code,
			Message:    message,
			RequestID:  e.RequestID,
			StatusCode: e.StatusCode,
			Status:     e.Status,
			cause:      err,
		}
	}
	return fmt.Errorf("%s: %w", message, err)
}
