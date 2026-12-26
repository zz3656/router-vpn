// Package api 提供面板 HTTP API 的响应契约、错误信封、代理地址解析与通用中间件。
//
// 它只依赖标准库与 internal/domain；根包 handler 通过
// api.WriteData / api.WriteErr 等统一出口写响应，不再各自拼信封。
package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
)

// API 响应契约
//
// /api/ 的 JSON 响应只有两种形状，互不混用：
//
//	成功：{"data": <载荷>}                            —— 一律走 WriteData
//	失败：{"error": "<给运维看的中文消息>", "code": "<稳定的机器码>"} —— 一律走 WriteErr
//
// 成功信封让前端只需要一个解包点（core.js 的 api()/authRequest()），几十个读取
// 点不必知道每个接口是裸对象还是 {"users": …} 这类包装；漏包一层或多包一层都能
// 在契约单测里被发现，而不是等到页面上出现 undefined。不参与信封的响应：204 空
// 体、text/plain 的 OpenVPN / WireGuard 配置、/api/ca 的 PEM、面板 HTML 与静态
// 资源。
//
// error 保持字符串：前端 core.js 的 api()/authRequest() 直接把它当提示文案，
// 改造不破坏现有界面。code 是给程序分支用的，新代码只按 code 判断，不要再
// 匹配 error 里的中文子串（那是 Phase 2 之前状态码被猜错的根源）。
//
// code 有两个来源：*Error 自带（业务函数已经知道失败原因），或者由状态码
// 推导默认值（临时的、状态码已知的错误）。

// Error 是 API 面向的操作唯一需要返回的错误类型。状态码、机器码和中文
// 消息在产生错误的函数里就定了，handler 只负责 WriteErr，不再靠匹配消息里
// 的关键字猜状态码（漏一个关键字就会把 400 报成 500）。
type Error struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Unwrap() error { return e.Cause }

// NewError 构造带状态码、机器码与中文消息的 API 错误。
func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// BadRequest / NotFound / Conflict / Forbidden 覆盖业务校验里会出现的全部
// 状态码。message 是普通字符串而不是格式串：校验文案可能被拼接进任意内容，
// 按格式串解释会把文案里的百分号吃掉。
func BadRequest(code, message string) *Error {
	return NewError(http.StatusBadRequest, code, message)
}

func NotFound(code, message string) *Error {
	return NewError(http.StatusNotFound, code, message)
}

func Conflict(code, message string) *Error {
	return NewError(http.StatusConflict, code, message)
}

func Forbidden(code, message string) *Error {
	return NewError(http.StatusForbidden, code, message)
}

// Internal wraps an unexpected failure (save, exec, I/O) as 500. The client
// keeps seeing the underlying message, as before; the cause stays attached for
// the journal line WriteErr logs.
func Internal(code string, cause error) *Error {
	message := "内部错误"
	if cause != nil {
		message = cause.Error()
	}
	return &Error{Status: http.StatusInternalServerError, Code: code, Message: message, Cause: cause}
}

// DefaultCodeForStatus is the fallback code for errors that carry no explicit
// one. It keeps the envelope uniform without forcing every call site to name a
// code for a plain "method not allowed".
func DefaultCodeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthenticated"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return "conflict"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusBadGateway:
		return "bad_gateway"
	case http.StatusServiceUnavailable:
		return "unavailable"
	default:
		return "internal"
	}
}

// ErrorPayload is the wire shape of every API error.
type ErrorPayload struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// WriteErr writes err as the unified error envelope. An *Error carries its
// own status and code; anything else is an unexpected failure and becomes
// 500 + code "internal".
func WriteErr(w http.ResponseWriter, err error) {
	var ae *Error
	if !errors.As(err, &ae) {
		ae = Internal("internal", err)
	}
	code := ae.Code
	if code == "" {
		code = DefaultCodeForStatus(ae.Status)
	}
	if ae.Status >= 500 {
		log.Printf("api error: status=%d code=%s err=%v", ae.Status, code, err)
	}
	WriteJSON(w, ae.Status, ErrorPayload{Error: ae.Message, Code: code})
}

// WriteJSONErr writes an error whose status the caller already knows. The
// message is a plain string on purpose: error text may contain a percent sign
// and must not be treated as a format string.
func WriteJSONErr(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, ErrorPayload{Error: message, Code: DefaultCodeForStatus(status)})
}

// WriteAPIError writes an error with an explicit machine code, for the places
// that know exactly why they failed (login, CSRF, setup gate).
func WriteAPIError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, ErrorPayload{Error: message, Code: code})
}

// AsBadRequest marks a plain validation error as a 400 with the given code.
// Errors that already carry a status (an *Error) pass through untouched, so
// wrapping a call site never downgrades a more precise error.
func AsBadRequest(code string, err error) error {
	if err == nil {
		return nil
	}
	var ae *Error
	if errors.As(err, &ae) {
		return err
	}
	return BadRequest(code, err.Error())
}

// AsInternal marks a plain failure (save, exec, I/O, restart) as a 500 while
// keeping the cause for the journal.
func AsInternal(code string, err error) error {
	if err == nil {
		return nil
	}
	var ae *Error
	if errors.As(err, &ae) {
		return err
	}
	return Internal(code, err)
}

// WriteMethodNotAllowed answers with 405 and an Allow header listing what the
// route does accept.
func WriteMethodNotAllowed(w http.ResponseWriter, allowed ...string) {
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
	}
	WriteJSONErr(w, http.StatusMethodNotAllowed, "method not allowed")
}

// WriteNotFound answers an API route that has no such resource. Non-API routes
// (the panel index, static assets, the hidden entry gate) keep the plain
// http.NotFound so they do not advertise themselves as an API.
func WriteNotFound(w http.ResponseWriter, message string) {
	WriteJSONErr(w, http.StatusNotFound, message)
}

// DecodeJSONBody reads a JSON request body (1 MiB cap) into dst. Malformed
// input is a 400 with code bad_json; the raw decoder message is not echoed
// back to the client.
func DecodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(dst); err != nil {
		return BadRequest("bad_json", "请求格式错误")
	}
	return nil
}
