package api

import (
	"encoding/json"
	"net/http"
)

// DataPayload 是所有成功 JSON 响应的统一信封。
type DataPayload struct {
	Data any `json:"data"`
}

// WriteData 写成功响应：把 payload 包进 {"data": …}。handler 不再直接用
// WriteJSON 写成功响应（envelope_test.go 会守住这一点）。
func WriteData(w http.ResponseWriter, status int, payload any) {
	WriteJSON(w, status, DataPayload{Data: payload})
}

// WriteJSON 写任意 JSON 响应。它只供本包的信封函数使用；根包 handler
// 应通过 WriteData / WriteErr / WriteAPIError 等走统一契约。
func WriteJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
