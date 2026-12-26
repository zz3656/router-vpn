package main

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
//	成功：{"data": <载荷>}                            —— 一律走 writeData
//	失败：{"error": "<给运维看的中文消息>", "code": "<稳定的机器码>"} —— 一律走 writeErr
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
// code 有两个来源：*apiError 自带（业务函数已经知道失败原因），或者由状态码
// 推导默认值（临时的、状态码已知的错误）。

// dataPayload 是所有成功 JSON 响应的统一信封。
type dataPayload struct {
	Data any `json:"data"`
}

// writeData 写成功响应：把 payload 包进 {"data": …}。handler 不再直接用
// writeJSON 写成功响应（envelope_test.go 会守住这一点）。
func writeData(w http.ResponseWriter, status int, payload any) {
	writeJSON(w, status, dataPayload{Data: payload})
}

// apiError 是 API 面向的操作唯一需要返回的错误类型。状态码、机器码和中文
// 消息在产生错误的函数里就定了，handler 只负责 writeErr，不再靠匹配消息里
// 的关键字猜状态码（漏一个关键字就会把 400 报成 500）。
type apiError struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

func (e *apiError) Error() string { return e.Message }

func (e *apiError) Unwrap() error { return e.Cause }

func newAPIError(status int, code, message string) *apiError {
	return &apiError{Status: status, Code: code, Message: message}
}

// errBadRequest / errNotFound / errConflict / errForbidden 覆盖业务校验里
// 会出现的全部状态码。message 是普通字符串而不是格式串：校验文案可能被
// 拼接进任意内容，按格式串解释会把里的百分号吃掉。
func errBadRequest(code, message string) *apiError {
	return newAPIError(http.StatusBadRequest, code, message)
}

func errNotFound(code, message string) *apiError {
	return newAPIError(http.StatusNotFound, code, message)
}

func errConflict(code, message string) *apiError {
	return newAPIError(http.StatusConflict, code, message)
}

func errForbidden(code, message string) *apiError {
	return newAPIError(http.StatusForbidden, code, message)
}

// errInternal wraps an unexpected failure (save, exec, I/O) as 500. The client
// keeps seeing the underlying message, as before; the cause stays attached for
// the journal line writeErr logs.
func errInternal(code string, cause error) *apiError {
	message := "内部错误"
	if cause != nil {
		message = cause.Error()
	}
	return &apiError{Status: http.StatusInternalServerError, Code: code, Message: message, Cause: cause}
}

// defaultCodeForStatus is the fallback code for errors that carry no explicit
// one. It keeps the envelope uniform without forcing every call site to name a
// code for a plain "method not allowed".
func defaultCodeForStatus(status int) string {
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

// errorPayload is the wire shape of every API error.
type errorPayload struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// writeErr writes err as the unified error envelope. An *apiError carries its
// own status and code; anything else is an unexpected failure and becomes
// 500 + code "internal".
func writeErr(w http.ResponseWriter, err error) {
	var ae *apiError
	if !errors.As(err, &ae) {
		ae = errInternal("internal", err)
	}
	code := ae.Code
	if code == "" {
		code = defaultCodeForStatus(ae.Status)
	}
	if ae.Status >= 500 {
		log.Printf("api error: status=%d code=%s err=%v", ae.Status, code, err)
	}
	writeJSON(w, ae.Status, errorPayload{Error: ae.Message, Code: code})
}

// writeJSONErr writes an error whose status the caller already knows. The
// message is a plain string on purpose: error text may contain a percent sign
// and must not be treated as a format string.
func writeJSONErr(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorPayload{Error: message, Code: defaultCodeForStatus(status)})
}

// writeAPIError writes an error with an explicit machine code, for the places
// that know exactly why they failed (login, CSRF, setup gate).
func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorPayload{Error: message, Code: code})
}

// asBadRequest marks a plain validation error as a 400 with the given code.
// Errors that already carry a status (an *apiError) pass through untouched, so
// wrapping a call site never downgrades a more precise error.
func asBadRequest(code string, err error) error {
	if err == nil {
		return nil
	}
	var ae *apiError
	if errors.As(err, &ae) {
		return err
	}
	return errBadRequest(code, err.Error())
}

// asInternal marks a plain failure (save, exec, I/O, restart) as a 500 while
// keeping the cause for the journal.
func asInternal(code string, err error) error {
	if err == nil {
		return nil
	}
	var ae *apiError
	if errors.As(err, &ae) {
		return err
	}
	return errInternal(code, err)
}

// writeMethodNotAllowed answers with 405 and an Allow header listing what the
// route does accept.
func writeMethodNotAllowed(w http.ResponseWriter, allowed ...string) {
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
	}
	writeJSONErr(w, http.StatusMethodNotAllowed, "method not allowed")
}

// writeNotFound answers an API route that has no such resource. Non-API routes
// (the panel index, static assets, the hidden entry gate) keep the plain
// http.NotFound so they do not advertise themselves as an API.
func writeNotFound(w http.ResponseWriter, message string) {
	writeJSONErr(w, http.StatusNotFound, message)
}

// decodeJSONBody reads a JSON request body (1 MiB cap) into dst. Malformed
// input is a 400 with code bad_json; the raw decoder message is not echoed
// back to the client.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(dst); err != nil {
		return errBadRequest("bad_json", "请求格式错误")
	}
	return nil
}
