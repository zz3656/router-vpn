# 流量累计与计费实施记录

日期：2026-12-22；对应 state schema 7（schema 6 预置计费规则并新增不限时间流量包周期；schema 7 新增自然季度套餐与包季预设）。

## 计费规则模板（schema 5/6/7）

- 预置规则（schema 6/7 迁移或全新安装且 `billing_rules` 为空时自动写入，schema 6→7 会补入季度预设；可在计费页编辑）：`100G 流量包`（`cycle_mode=none`，100 GiB，流量套餐不限时间、不限速、用完自动停用）、`500G 流量包`（同上，500 GiB）、`包月不限量（限速）`（`cycle_mode=month`，周期套餐·自然月，配额 0，上行 1024 kbit/s、下行 4096 kbit/s）、`包季不限量（限速）`（`cycle_mode=quarter`，周期套餐·自然季度，配额 0，上行 1024 kbit/s、下行 4096 kbit/s）。现有未套用规则的用户不受影响。
- `BillingRule` 字段：`id`、`name`（名称唯一，不区分大小写）、`description`、`quota_bytes`、`cycle_mode`（`none`/`week`/`month`/`quarter`/`year`，兼容旧 `custom`）、`cycle_days`、`upload_kbps`、`download_kbps`、`price_per_gb_cents`、`created_at`、`updated_at`。规则不包含自定义周期起始日（套用时按用户从当天起算）和余额。
- `cycle_mode=none`（流量套餐）：全部流量记入永久账本 `total`，没有周期起止也不按月清零；配额用尽自动停用，进入下月不会自动恢复；提高配额、改派更大流量包或取消规则后恢复。`snapshot` 对该模式不返回 `period_start`/`period_end`，界面显示“长期有效（不按周期清零）”。
- 周期套餐边界（默认时区 `Asia/Shanghai`）：`week:YYYY-Www` 为周一开始的 ISO 自然周（周一到下周一 00:00）；`month:YYYY-MM` 为自然月 1 日 00:00 到下月 1 日 00:00；`quarter:YYYY-Qn` 为自然季度（Q1: 1/1-4/1、Q2: 4/1-7/1、Q3: 7/1-10/1、Q4: 10/1-次年 1/1）；`year:YYYY` 为 1 月 1 日到下一年 1 月 1 日。规则/用户计费下拉使用 `<optgroup>` 分为“流量套餐（不限时间）”与“周期套餐（自然周/自然月/自然季度/自然年）”；旧自定义规则/用户仍显示“自定义 N 天（旧）”。
- `User.billing_rule_id` 记录当前套用的规则。添加用户时（`POST /api/users` 带 `billing_rule_id`）或用户 `PATCH /api/users/<name>` 带 `billing_rule_id` 时，把规则字段复制到用户；仅当规则 ID 变化或首次套用自定义规则时把 `cycle_anchor` 设为当天，重复保存同一规则不重开周期。`billing_rule_id: ""` 仅取消关联，保留当前数值作为自定义。
- 编辑规则（`PUT/PATCH /api/billing/rules/<id>`）会同步更新所有仍引用该规则的用户，保留用户已有的自定义周期起始日；返回 `updated_users` 并立即执行一次配额/余额检查（`enforceBilling`）。
- 删除规则（`DELETE /api/billing/rules/<id>`）在仍有用户套用时返回 409，提示先改派或取消套用；未使用时删除并写事件。
- API：`GET /api/billing/rules`（含 `assigned_count`）、`POST /api/billing/rules`、`GET/PUT/PATCH/DELETE /api/billing/rules/<id>`。全部走管理员会话与 CSRF。
- 前端：左侧导航新增“计费”页面（规则列表、新建/编辑/删除抽屉）；用户列表“添加用户”可选择规则并预览摘要；“用户 → 计费”可查看/切换规则或切换自定义，套用规则时字段锁定并显示规则摘要。规则页也显示套用用户数与用户名。
- 预览模式 `ROUTER_VPN_PREVIEW=1`（`dev/run-preview.sh` 默认设置）会跳过对 `/etc` 和 systemd 的写操作，但保留 state 保存，便于在预览里创建规则、套用用户和测试界面。生产环境不设置该变量，仍正常写入受管配置。

## 已确认需求

1. 周期可选自然月或自定义天数/起始日。
2. 周期内流量配额（双向 `rx + tx`）。
3. 每用户上行/下行带宽限制（kbit/s，0 = 不限速）。
4. 配额到达 80% 记警告，100% 自动停用；新周期自动恢复。
5. 现有未配置用户默认不限量、不限速、不扣费。
6. 在线连接同时显示实时速率、本次连接累计、账号本期累计。
7. 管理员手工充值/调整预付费余额；在线支付暂不实现。

## 数据与持久化

- `User` 新增字段：`quota_bytes`、`cycle_mode`（`month`/`custom`）、`cycle_days`、`cycle_anchor`（`YYYY-MM-DD`）、`upload_kbps`、`download_kbps`、`price_per_gb_cents`、`balance_cents`、`disabled_reason`（`quota`/`balance`）。
- 账本 `/var/lib/router-vpn/usage.json`，权限 0600，原子写入；按 `periodKey -> username -> usageRecord` 保存周期累计和 `cursors`（每会话上一次协议字节计数）。
  - 自然月周期键：`month:YYYY-MM`，时区默认 `Asia/Shanghai`，可用 `ROUTER_VPN_BILLING_TZ` 覆盖。
  - 自定义周期键：`custom:YYYY-MM-DD`，从 `cycle_anchor` 起每 `cycle_days` 天滚动。
- 会话采样仍由 `session_watch.go` 每 2 秒执行：以非负增量更新账本；首次见到会话时把其当前累计计数计入本期账本（而非只建立基线），旧账本若本期累计低于在线会话的本次连接累计则自动补齐差额；计数器回退或重连时重建基线，不产生负流量。WireGuard 游标只按用户和隧道 IP，避免对端端口变化导致计数重置。因此“本期累计”始终不小于任一在线会话的“本次连接累计”。
- 状态文件仍为 `/var/lib/router-vpn/state.json`（0600），schema 升到 4；旧用户新字段为零值，即保持不限量。

## 结算与执行

- 成本按 `本期总字节（rx+tx） × 单价(分/GiB)` 向上取整到分；只把增量从 `balance_cents` 扣减，避免每 2 秒重复取整多扣费。界面标注 GB，实际按 `1024³` 字节（GiB）计算。
- 配额：达到 80% 写一次警告事件，达到 100% 写事件并停用账号；停用走与手动停用相同的会话清理路径（断开 OpenVPN/L2TP 并重写认证配置）。新周期累计为 0 时自动恢复因 `quota` 停用的账号。
- 余额：`price_per_gb_cents > 0` 时才扣费；余额 ≤ 0 且产生费用/已因余额停用时自动停用。管理员充值后余额 > 0 会自动恢复因 `balance` 停用的账号。
- 手工充值/调整接口：`POST /api/users/<name>/recharge`，`amount_cents` 可正可负（负数需备注），不能扣成负余额；返回更新后的用户对象并写事件日志。当前没有在线支付入口。

## 带宽限制（tc）

- 由面板生成 `/opt/router-vpn/bandwidth.sh` 并执行；仅在受限在线会话/规则集合变化时重写，避免每 2 秒重置 qdisc。
- 目标接口：OpenVPN `tun0`、WireGuard `wg0`、L2TP `pppN`。
- 下行（服务端 -> 客户端）：HTB 根 qdisc + 按隧道目的 IP 分类限速。
- 上行（客户端 -> 服务端）：ingress qdisc + 按隧道源 IP 的 police 限制（超限丢包）。
- 依赖系统已安装 `tc`（iproute2）；规则只作用于当前在线隧道 IP，重连/换 IP 后由监控下一轮重新下发。带宽限制按每条活动隧道分别生效，不跨协议做聚合限速。

## API 与界面

- `GET /api/usage`：返回所有用户当前周期累计、配额百分比、余额、单价、周期设置等。
- `PATCH /api/users/<name>`：在原 `enabled`/`password` 之外支持所有计费字段；校验范围并在完成后写事件日志。
- `GET /api/sessions`：每个会话增加 `period_rx_bytes`、`period_tx_bytes`、`period_total_bytes`、`quota_bytes`、`period_key`；原 `bytes_rx`/`bytes_tx` 仍是本次连接累计。
- 用户详情新增“流量与计费”表单（周期、配额 GB、上/下行 kbit/s、单价、余额、充值）；用户列表新增“本期流量”列；连接页每行同时显示实时、本次连接累计、本期累计/配额。

## 验证结果

- `gofmt -l *.go`、`go vet ./...`、`go test -count=1 ./...` 通过；前端脚本 `node --check` 通过。
- 单元测试覆盖自然月/自定义周期、成本取整、账本落盘与重载、WireGuard 端点漫游不重置、配额自动停用与次月恢复、余额自动停用与充值恢复、充值校验、带宽规则/脚本生成。
- 本机部署后实测：创建临时 `billtest`、PATCH 计费字段/自定义 7 天、非法参数 400、充值 50 元、`/api/usage` 字段一致，随后删除。
- 本机在线 `ppp0` 上临时给 `test` 设 512/2048 kbit/s：`tc` 显示 HTB `1:10 rate 2048Kbit`、上/下行过滤器与 `police rate 512Kbit`，清零后 qdisc 清理恢复。
- 本机实时配额测试：`test` 当前周期流量 168 B 时把配额设为 200 B，产生流量后总累计 252 B，`/api/usage` 显示 `enabled=false`、`disabled_reason=quota`，事件记录“流量配额已用尽，自动停用”；恢复配额 0 并启用后账号恢复。
- VPS `66.245.217.150` 部署同一二进制（SHA256 见 `docs/vps-deployment.md`）：六个服务 active，`usage.json` 0600，`/api/usage` 显示现有 `xunmeng` 不限量并开始累计；创建/配置/充值/删除临时 `billtest` 全流程通过。`veth` 上验证了 HTB/ingress police 命令语法。

## 已知限制

- 采样周期 2 秒，会话最后 <2 秒的流量可能丢失；账本由本地面板进程写入，`usage.json` 被删除或损坏会丢失历史累计。
- 当前不包含在线支付/发票/自动套餐续费；自定义周期按起始日每 N 天滚动，不支持按月第几个工作日等复杂日历。
- 计费时区默认 `Asia/Shanghai`，VPS 系统时区为 UTC 不影响自然月边界。
