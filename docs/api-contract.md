# API 契约

面板所有 `/api/` 响应只有两种 JSON 形状，互不混用。定义在 `apierr.go`，由 `apierr_test.go`（错误）、`envelope_test.go`（成功）、`redaction_test.go`（脱敏）三组契约单测守住。

## 两种信封

| 形状 | 写入函数 | 用途 |
|---|---|---|
| `{"data": <载荷>}` | `writeData(w, status, payload)` | 一切成功响应，顶层只有 `data` 一个字段 |
| `{"error": "<中文消息>", "code": "<机器码>"}` | `writeErr` / `writeJSONErr` / `writeAPIError` | 一切失败响应，顶层只有 `error` 与 `code` |

- `error` 保持字符串：前端 `core.js` 的 `api()` / `authRequest()` 直接把它当提示文案。
- `code` 是稳定的机器码，新代码只按 `code` 分支，不要匹配 `error` 里的中文子串。
- handler 不允许直接调用 `writeJSON`（`envelope_test.go` 的 `TestNoBareSuccessWriteJSON` 会失败）。

## 不走信封的响应

| 响应 | 原因 |
|---|---|
| `204 No Content`（删用户、删计费规则、favicon） | 空体，前端 `api()` 得到 `null` |
| `text/plain` 的 OpenVPN / WireGuard 客户端配置 | 浏览器直接下载保存 |
| `application/x-pem-file` 的 `GET /api/ca` | 浏览器直接下载保存 |
| 面板 HTML 与 `/assets/` 静态资源 | 非 API |

## 状态码与机器码

没有显式 `code` 的错误按状态码推导默认值：

| 状态码 | 默认 code |
|---|---|
| 400 | `bad_request` |
| 401 | `unauthenticated` |
| 403 | `forbidden` |
| 404 | `not_found` |
| 405 | `method_not_allowed`（同时带 `Allow` 头） |
| 409 | `conflict` |
| 429 | `rate_limited` |
| 500 | `internal` |
| 502 / 503 | `bad_gateway` / `unavailable` |

显式业务码按前缀分组（当前共 95 个）：

- `auth.*`：`unauthenticated` `csrf` `invalid_credentials` `locked` `session` `setup_pending` `password` `wrong_password` `bad_json` `save`
- `user.*`：`invalid_username` `invalid_password` `exists` `not_found` `empty_patch` `note` `l2tp_psk` `l2tp_psk_required` `pool` `pool_full` `bandwidth` `cycle` `quota` `price` `max_sessions` `billing_rule` `service_disabled` `services` `save` `apply_files` `openvpn_config` `wg_key`
- `billing.*`：`amount` `note` `insufficient_balance` `save`
- `billing_rule.*`：`exists` `in_use` `not_found` `invalid` `id` `save`
- `service.*`：`not_found` `invalid_action` `missing_action` `missing_enabled` `port` `pool` `lzo_unsupported` `advanced` `invalid` `apply` `autostart` `config` `restart` `rollback` `save` `wg_key`
- `settings.*`：`invalid_host` `dns` `invalid_port` `config` `restart` `save`
- `session.*`：`missing_id` `invalid_id` `missing_key` `not_found` `not_ppp` `unsupported_protocol` `terminate_failed` `bad_json`
- `setup.*`：`bad_json` `step_password` `step_services` `password` `services` `apply` `save` `done`
- `entry.*`：`bad_json` `generate` `invalid_path` `save`
- `update.*`：`check_failed` `no_release` `version_changed` `in_progress` `apply_failed` `env`
- 其它：`bad_json`（请求体不是合法 JSON） `ca.missing` `history.unavailable` `system.unavailable` `internal`

## 路由表

成功载荷一栏写的是 `data` 里的形状。

| 方法 | 路径 | 成功载荷 | 备注 |
|---|---|---|---|
| POST | `/api/auth/login` | `{user, csrf, setup_completed}` | 无需登录 |
| POST | `/api/auth/logout` | `{ok}` | |
| POST | `/api/auth/password` | `{ok}` | 需旧密码，踢出其它会话 |
| GET | `/api/version` | `{version}` | 无需登录 |
| GET | `/api/me` | `{user, csrf, setup_completed}` | |
| GET | `/api/status` | 运行状态快照 | 2 秒轮询，不含全局 PSK |
| GET | `/api/system` | 主机采样 | |
| GET | `/api/system/history?range=` | 历史点 | |
| GET | `/api/problems` | `{items}` | |
| GET | `/api/sessions` | `{sessions}` | |
| POST | `/api/sessions/close` | `{ok}` | |
| GET | `/api/events?limit=&category=` | `{events}` | |
| GET / PUT | `/api/settings` | 设置 | 不含 `l2tp_psk` |
| GET | `/api/settings/l2tp-psk` | `{l2tp_psk}` | 按需读取，写审计事件 |
| GET / POST | `/api/users` | `{users}` / `{user}` | 脱敏 DTO |
| DELETE | `/api/users/{name}` | 204 空体 | |
| PATCH | `/api/users/{name}` | `{user}` | |
| POST | `/api/users/{name}/recharge` | `{user}` | |
| POST | `/api/users/{name}/reset-wireguard` | `{user}` | |
| GET | `/api/users/{name}/credentials` | `{username, password, l2tp_psk, l2tp_psk_source}` | 按需读取，写审计事件 |
| GET | `/api/users/{name}/authinfo` | `{items}` | 写审计事件 |
| GET | `/api/users/{name}/ikuai-openvpn` | 爱快填写向导 | 写审计事件 |
| GET | `/api/users/{name}/openvpn` | `text/plain` 的 `.ovpn` | 不走信封，写审计事件 |
| GET | `/api/users/{name}/wireguard` | `text/plain` 的 `.conf` | 不走信封，写审计事件 |
| GET | `/api/usage` | `{timezone, now, ledger_trusted, items}` | |
| GET / POST | `/api/billing/rules` | `{rules}` / `{rule, assigned_count}` | |
| GET / PUT / PATCH / DELETE | `/api/billing/rules/{id}` | `{rule}` / `{rule, updated_users}` / 204 | |
| POST | `/api/services/{openvpn,l2tp,wireguard}` | `{ok, …}` | 动作在请求体 `action` 里 |
| GET / PUT | `/api/services/{name}/advanced` | 高级配置 | |
| POST | `/api/services/wireguard/rotate-key` | `{ok, wg_server_public_key}` | |
| GET | `/api/setup` | 向导状态 | |
| POST | `/api/setup/password` | `{ok}` | |
| POST | `/api/setup/services` | `{ok, enabled_services}` | |
| POST | `/api/setup/complete` | `{ok}` | |
| GET / PUT | `/api/security/entry` | 入口门禁 | |
| GET | `/api/ca` | `application/x-pem-file` | 不走信封 |

## 前端约定

`web/assets/js/core.js` 的 `unwrapData()` 是唯一解包点，`api()`、`authRequest()`、`boot()`（`/api/me`）、`loadVersion()`（`/api/version`）与更新后的版本探测都经过它；其余几十个读取点继续按原来的形状取值（`users` / `sessions` / `status` …）。没有 `data` 字段的响应（204、`dev/ui-fixture.js` 造的假数据）原样返回。

因此后端与前端必须同版本发布：旧页面缓存配新后端会读到 `undefined`。自更新流程在版本号变化后整页刷新，静态资源是 `Cache-Control: no-cache`，面板重启也会清空登录会话。
