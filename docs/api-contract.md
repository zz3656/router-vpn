# API 契约

面板所有 `/api/` 响应只有两种 JSON 形状，互不混用。定义在 `internal/api`（信封与错误见 `internal/api/errors.go`、`response.go`），由 `apierr_test.go`（错误）、`envelope_test.go`（成功）、`redaction_test.go`（脱敏）三组契约单测守住。

## 两种信封

| 形状 | 写入函数 | 用途 |
|---|---|---|
| `{"data": <载荷>}` | `api.WriteData(w, status, payload)` | 一切成功响应，顶层只有 `data` 一个字段 |
| `{"error": "<中文消息>", "code": "<机器码>"}` | `api.WriteErr` / `api.WriteJSONErr` / `api.WriteAPIError` | 一切失败响应，顶层只有 `error` 与 `code` |

- `error` 保持字符串：前端 `core.js` 的 `api()` / `authRequest()` 直接把它当提示文案，并把 `code` 挂到错误对象的 `.code` 上（如登录两步验证按 `auth.totp_required` / `auth.invalid_totp` 分支）。
- `code` 是稳定的机器码，新代码只按 `code` 分支，不要匹配 `error` 里的中文子串。
- handler 不允许直接调用 `api.WriteJSON`（`envelope_test.go` 的 `TestNoBareSuccessWriteJSON` 会失败）。

## 不走信封的响应

| 响应 | 原因 |
|---|---|
| `204 No Content`（删用户、删计费规则、favicon） | 空体，前端 `api()` 得到 `null` |
| `text/plain` 的 OpenVPN / WireGuard 客户端配置 | 浏览器直接下载保存 |
| `application/x-pem-file` 的 `GET /api/ca` | 浏览器直接下载保存 |
| `application/zip` 的 `GET /api/backup/export` | 浏览器直接下载保存（`Content-Disposition: attachment`，`Cache-Control: no-store`） |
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

显式业务码按前缀分组（当前共 117 个）：

- `auth.*`：`unauthenticated` `csrf` `invalid_credentials` `locked` `session` `setup_pending` `password` `wrong_password` `invalid_username` `same_username` `bad_json` `save` `totp_required` `invalid_totp` `totp_already_enabled` `totp_setup_expired` `totp_setup_failed` `totp_not_enabled` `totp_generate` `totp_save` `invalid_token` `login_token`
- `user.*`：`invalid_username` `invalid_password` `exists` `not_found` `empty_patch` `note` `l2tp_psk` `l2tp_psk_required` `pool` `pool_full` `bandwidth` `cycle` `quota` `price` `max_sessions` `billing_rule` `service_disabled` `services` `save` `apply_files` `openvpn_config` `wg_key`
- `billing.*`：`amount` `note` `insufficient_balance` `save`
- `billing_rule.*`：`exists` `in_use` `not_found` `invalid` `id` `save`
- `service.*`：`not_found` `invalid_action` `missing_action` `missing_enabled` `port` `pool` `lzo_unsupported` `advanced` `invalid` `apply` `autostart` `config` `restart` `rollback` `save` `wg_key`
- `settings.*`：`invalid_host` `dns` `invalid_port` `config` `restart` `rollback` `save`
- `session.*`：`missing_id` `invalid_id` `missing_key` `not_found` `not_ppp` `unsupported_protocol` `terminate_failed` `bad_json`
- `setup.*`：`bad_json` `step_password` `step_services` `password` `services` `apply` `save` `done`
- `entry.*`：`bad_json` `generate` `invalid_path` `save`
- `update.*`：`bad_json` `check_failed` `no_release` `version_changed` `in_progress` `apply_failed` `env`
- `backup.*`：`export_failed` `bad_upload` `missing_file` `invalid_archive` `too_large` `in_progress` `restart_required` `apply_failed`
- 其它：`bad_json`（请求体不是合法 JSON） `ca.missing` `history.unavailable` `system.unavailable` `internal`

## 变更预览（`dry_run`）与计划

会改系统配置的三个写接口都接受请求体字段 `dry_run: true`：只做校验并返回「计划」，**不落盘 state、不重写 `/etc` 配置、不重启任何单元、不写事件**。真正执行走的是同一份计划，所以预览里说会断线的操作，执行时一定断线，反之亦然。`POST /api/services/{name}` 的**每个** `action`（`start` / `stop` / `restart` / `port` / `pool` / `lzo` / `autostart`）都遵守这条：带 `dry_run` 就绝不执行。

| 接口 | 预览响应（`data` 内） |
|---|---|
| `PUT /api/services/{name}/advanced` | `{ok, dry_run, changed, plan}` |
| `PUT /api/settings` | `{ok, dry_run, plan}` |
| `POST /api/services/{name}` | `{ok, dry_run, plan}` |

非预览响应里，`PUT …/advanced` 与 `PUT /api/settings` 同样带 `plan`（前者另带 `values`，后者另带 `panel_port` 与 `restarting`）。`POST /api/services/{name}` 只有 `start` / `stop` / `restart` 的真实响应带 `plan`；`port` / `pool` / `lzo` / `autostart` 的真实响应仍是原来的 `{ok, …}`，要影响面请先发一次 `dry_run`。

计划形状（`internal/sysops`）：

```json
{
  "files": ["/opt/router-vpn/nat.sh", "/etc/router-vpn/openvpn/server.conf"],
  "steps": [
    {"unit": "router-vpn-nat.service", "action": "restart", "best_effort": true, "note": "重载 NAT 与防火墙规则"},
    {"unit": "router-vpn-openvpn.service", "action": "restart", "drops_sessions": true, "note": "OpenVPN 客户端会断开并自动重连"}
  ],
  "notes": ["面板将在新端口 28472 上重启，当前页面会断开"]
}
```

- `files`：会被重写的受管配置（原子写；任一份写失败，整次保存连同 state 一起回滚）。
- `steps[].action`：`reload`（在线同步，不断线）/ `restart` / `start` / `stop` / `enable` / `disable`。
- `steps[].drops_sessions`：这一步会不会断开现有客户端——**判断「会不会断线」只看这个字段**，前端 `pure.js` 的 `planSummary()` 是唯一的文案来源。
- `steps[].best_effort`：失败只记日志、不回滚（NAT 重载）。
- `notes`：不对应任何单元、但用户需要知道的影响（面板换端口等）。

失败与回滚：写配置失败 → `service.config`；重启失败 → `service.restart`；重启后 10 秒内单元没起来 → 409 `service.rollback`（state 与配置都已退回原值）。开机自启开关失败 → `service.autostart`（不回滚已经生效的配置）。`PUT /api/settings` 把这四个码映射成 `settings.*`（含 `settings.rollback`）。

## 路由表

成功载荷一栏写的是 `data` 里的形状。

| 方法 | 路径 | 成功载荷 | 备注 |
|---|---|---|---|
| POST | `/api/auth/login` | `{user, csrf, setup_completed}` | 无需登录；请求体可选 `totp_code`。管理员开启两步验证后缺码返回 401 `auth.totp_required`（不计失败），错码/过期/重放返回 401 `auth.invalid_totp`（计入登录限速） |
| POST | `/api/auth/login-token` | `{token, expires_at, ttl_seconds}` | 需登录 + CSRF + 当前管理员密码；生成 5 分钟内有效且仅可使用一次的管理员登录令牌（重复生成覆盖旧令牌），内存中只保存 SHA-256 摘要，不落盘、不写事件或 state；响应 `Cache-Control: no-store`；错误码 `auth.wrong_password`、`auth.login_token` |
| POST | `/api/auth/login-token/consume` | `{user, csrf, setup_completed}` | 无需登录但受安全入口门禁；请求体 `{token}`；成功创建 12 小时管理员会话并设置 cookie；令牌一次有效，登出/改密/改名/切换 2FA/导入备份后作废；失败按 IP 独立限速（10 次/5 分钟），错误码 `auth.invalid_token`（401）、`auth.locked`（429 带 `Retry-After`）、`auth.session`（500 会话创建失败） |
| POST | `/api/auth/logout` | `{ok}` | |
| POST | `/api/auth/password` | `{ok}` | 需旧密码，踢出其它会话 |
| POST | `/api/auth/username` | `{ok, user}` | 请求体 `{username, password}`；校验当前密码，用户名需为 2-32 位字母、数字、下划线、点或短横线；当前会话继续有效，踢出其它会话；两步验证密钥不变 |
| POST | `/api/auth/totp/setup` | `{secret, otpauth_uri, account, issuer, period, digits}` | 需当前密码；生成仅内存的待绑定密钥（10 分钟、绑定当前会话、`Cache-Control: no-store`） |
| POST | `/api/auth/totp/enable` | `{ok, totp_enabled}` | 提交 6 位验证码完成绑定；同一待绑定密钥最多错 5 次；成功后踢出其它会话 |
| POST | `/api/auth/totp/disable` | `{ok, totp_enabled}` | 需当前密码 + 6 位验证码；成功后踢出其它会话 |
| GET | `/api/version` | `{version}` | 无需登录 |
| GET | `/api/update` | 更新状态（`current_version, latest_version, update_available, update_ignored, ignored_version, release_notes, checked_at, next_check_at, checking, applying, error`） | 读取当前状态；每晚 00:00 自动检查；`update_ignored=true` 表示当前最新版本已被忽略提示，新版本出现后自动重新提示 |
| POST | `/api/update/check` | 同上 | 立即检查 GitHub Releases |
| POST | `/api/update/ignore` | 同上 | 请求体 `{ignored: bool}`：忽略当前可更新版本（无新版本返回 400 `update.no_release`）或恢复提示；缺少/非法 `ignored` 返回 400 `update.bad_json` |
| POST | `/api/update/apply` | `{ok, restarting, version, message?}` | 下载并校验 Release 后替换二进制并重启面板；预览/非 root 环境返回 400 `update.env`，并发返回 409 `update.in_progress` |
| GET | `/api/me` | `{user, csrf, setup_completed}` | |
| GET | `/api/status` | 运行状态快照 | 2 秒轮询，不含全局 PSK；`totp_enabled` 表示管理员两步验证是否开启；`services.{openvpn,l2tp,wireguard}` 含 `pool_start/pool_end/pool_total/pool_used/pool_free/pool_percent/pool_scope`（`pool_scope`：WireGuard 为 `allocated` 已分配，OpenVPN/L2TP 为 `online` 在线占用） |
| GET | `/api/system` | 主机采样 | |
| GET | `/api/system/history?range=` | 历史点 | |
| GET | `/api/problems` | `{items}` | |
| GET | `/api/sessions` | `{sessions}` | |
| POST | `/api/sessions/close` | `{ok}` | |
| GET | `/api/events?limit=&category=` | `{events}` | |
| GET / PUT | `/api/settings` | 设置 | 不含 `l2tp_psk`；PUT 支持 `dry_run`，返回 `plan` |
| GET | `/api/settings/l2tp-psk` | `{l2tp_psk}` | 按需读取，写审计事件 |
| GET | `/api/backup/export` | `application/zip` 备份归档（含 `manifest.json` 与 `state.json` / `state.key` 等受管数据文件） | 不走信封；每次现打快照并校验，写审计事件；导入后重启前返回 409 `backup.restart_required` |
| POST | `/api/backup/import` | `{ok, restarting, files, written, removed, message}` | multipart 字段 `file`（zip 备份）与 `password`（当前管理员密码）；需登录 + CSRF；校验清单/校验和与 state 可解密、含凭据后原子替换（备份中缺少的受管文件会被删除，导入先自动预快照），随后冻结所有数据写盘并重启面板；错误码 `auth.wrong_password`、`backup.too_large`、`backup.bad_upload`、`backup.missing_file`、`backup.invalid_archive`、`backup.in_progress`、`backup.restart_required`、`backup.apply_failed` |
| GET / POST | `/api/users` | `{users}` / `{user}` | 脱敏 DTO |
| DELETE | `/api/users/{name}` | 204 空体 | |
| PATCH | `/api/users/{name}` | `{user}` | |
| POST | `/api/users/{name}/recharge` | `{user}` | |
| POST | `/api/users/{name}/reset-wireguard` | `{user}` | |
| POST | `/api/users/{name}/subscription` | `{sub_token, sub_path}` | 生成/轮换订阅令牌；令牌只在这次响应里出现 |
| DELETE | `/api/users/{name}/subscription` | 204 空体 | 吊销订阅令牌 |
| GET | `/api/users/{name}/credentials` | `{username, password, l2tp_psk, l2tp_psk_source}` | 按需读取，写审计事件 |
| GET | `/api/users/{name}/authinfo` | `{items}` | 写审计事件 |
| GET | `/api/users/{name}/ikuai-openvpn` | 爱快填写向导 | 写审计事件 |
| GET | `/api/users/{name}/openvpn` | `text/plain` 的 `.ovpn` | 不走信封，写审计事件 |
| GET | `/api/users/{name}/wireguard` | `text/plain` 的 `.conf` | 不走信封，写审计事件 |
| GET | `/api/users/{name}/wireguard-qr.svg` | `image/svg+xml` 的 WireGuard 配置二维码 | 不走信封；按服务端当前配置生成、写审计事件，响应不含明文密钥；`Cache-Control: no-store` |
| GET | `/api/usage` | `{timezone, now, ledger_trusted, items}` | |
| GET / POST | `/api/billing/rules` | `{rules}` / `{rule, assigned_count}` | |
| GET / PUT / PATCH / DELETE | `/api/billing/rules/{id}` | `{rule}` / `{rule, updated_users}` / 204 | |
| POST | `/api/services/{openvpn,l2tp,wireguard}` | `{ok, plan}` | 动作在请求体 `action` 里；支持 `dry_run` |
| GET / PUT | `/api/services/{name}/advanced` | 高级配置 | PUT 支持 `dry_run`，返回 `changed` 与 `plan` |
| POST | `/api/services/openvpn/fix-cert-only` | `{ok, changed, plan, values}` | 爱快向导一键改为仅客户端证书；服务端按当前高级配置计算，不接受路径/方法/请求体 |
| POST | `/api/services/wireguard/rotate-key` | `{ok, wg_server_public_key}` | 新密钥起不来时回滚并返回 409 `service.rollback` |
| GET | `/api/setup` | 向导状态 | |
| POST | `/api/setup/password` | `{ok}` | |
| POST | `/api/setup/services` | `{ok, enabled_services}` | |
| POST | `/api/setup/complete` | `{ok}` | |
| GET / PUT | `/api/security/entry` | 入口门禁 | |
| GET | `/api/ca` | `application/x-pem-file` | 不走信封 |
| GET | `/s/{token}` | 订阅内容 JSON（`username, generated_at, openvpn, wireguard, l2tp, errors`） | **公开端点**：不走会话/CSRF 信封、不受安全入口门禁限制；令牌无效/被吊销/用户停用一律 404，无效令牌按 IP 限速 |
| GET | `/metrics` | Prometheus 文本（v0.0.4） | **公开端点**：需 `Authorization: Bearer <ROUTER_VPN_METRICS_TOKEN>`；未配置令牌时 404、令牌错误 401，不走信封也不受安全入口门禁限制 |

`GET /api/users/{name}/ikuai-openvpn` 的 `compat.fix` 只含按钮文案 `label`；一键修复必须调用固定端点 `POST /api/services/openvpn/fix-cert-only`，客户端不根据响应内容拼写任意写请求。

## 前端约定

`web/assets/js/core.js` 的 `unwrapData()` 是唯一解包点，`api()`、`authRequest()`、`boot()`（`/api/me`）、`loadVersion()`（`/api/version`）与更新后的版本探测都经过它；其余几十个读取点继续按原来的形状取值（`users` / `sessions` / `status` …）。没有 `data` 字段的响应（204、`dev/ui-fixture.js` 造的假数据）原样返回。

因此后端与前端必须同版本发布：旧页面缓存配新后端会读到 `undefined`。自更新流程在版本号变化后整页刷新，静态资源是 `Cache-Control: no-cache`，面板重启也会清空登录会话。
