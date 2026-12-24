# 首次安装 · 安全入口 · 首次进入向导 · 概览状态 改造方案（待确认）

> 用户口述需求（大白话）：
> 1. 安装脚本第一次装完后，默认建好 `admin` 管理员，**密码随机**；项目端口 + **安全入口**（只有端口后面带上安全入口才能访问）；部署命令跑完在终端里把账号密码、入口地址显示出来。
> 2. 用户第一次进项目 → 弹「项目向导」：
>    - 第 1 步：修改管理员密码 + 安全入口开关（默认开启）
>    - 第 2 步：选择启用的服务
>    - 第 3 步：添加计费规则
>    - 第 4 步：添加测试用户
>    - 完成后跳转到「项目概览」
> 3. 项目不再弹「哪些服务没有开启」的提示；概览页原来写「全部协议运行中」的地方改成「运行中」+ 后面跟用户勾选启用的协议。

---

## 一、现状盘点（代码核实）

| 项 | 现状 | 位置 |
| --- | --- | --- |
| 管理员账号 | `initInstall()` 已生成 `admin` + `randomToken(12)` 随机密码写进 `state.json` | `provision.go:83-90` |
| 初始凭据打印 | `router-vpn init` 打印 `Panel / Admin / Password / L2TP PSK / WG public`；`install-vps-remote.sh` tee 到 `/root/router-vpn-init.txt` 并显示；但**末尾「安装完成」摘要只给文件路径，不显示密码/入口** | `provision.go:131-137`、`scripts/install-vps-remote.sh:150-220` |
| 面板访问 | `handleIndex` 只认 `/`、`/index.html`、`/assets/*`，登录在页面内（`#login-form` → `POST /api/auth/login`）；**无任何访问门禁**，任何人打开端口能看到登录页 | `main.go:381,491`、`auth.go`、`web/assets/js/main.js:292` |
| 前端 API 调用 | 全部写死 `/api/...` 绝对路径（`core.js:93,155,166` 等） | `web/assets/js/*.js` |
| 首次进入 | 无任何首次/引导机制；登录后直接是常规界面 | — |
| 服务启停 | 每个服务是 systemd unit；`Enabled`=是否开机自启（`serviceHealth` → `systemctl is-enabled`）；首次安装三个都 enable --now | `main.go:621-627`、`install-vps-remote.sh:160-170` |
| 「未开启」提示 | `problems.go` 的 `buildProblems` 对 `!svc.Active` 的协议生成 `service.stopped`（warn），面板全局横幅提示「X 未运行」 | `problems.go:26-60`、`views.js:8` |
| 概览状态行 | `const verdict = healthy ? '全部协议运行中' : failed ? '部分协议异常，请检查' : '还有 N 个协议未运行'`；下方 pills 列 3 个协议 | `web/assets/js/views.js:1-17` |
| 计费规则 / 用户创建 | 已有完整接口与 3 步规则向导、用户弹窗（可直接复用） | `billing_rules.go`、`views.js` |

结论：**随机 admin 密码已有**；需要新增的是「安全入口门禁」「首装终端摘要」「首次进入向导」「启用服务选择 + 概览/问题提示按启用范围算」。

---

## 二、安全入口（访问门禁）

### 2.1 数据

`State` 新增（`omitempty`，老 state 不迁移也能用）：

```go
EntryEnabled bool   `json:"entry_enabled,omitempty"` // 安全入口总开关；新装默认 true
EntryPath    string `json:"entry_path,omitempty"`    // 入口 token；新装 init 时生成
SetupDone    bool   `json:"setup_done,omitempty"`    // 首次进入向导是否已完成
EnabledServices map[string]bool `json:"enabled_services,omitempty"` // openvpn/l2tp/wireguard → 用户是否启用
```

- `EntryPath` 生成：12 位 `a-z0-9`（去掉易混 `0/o/1/l/i`），`randomToken` 变体；可自定义，校验 `^[a-z0-9]{6,32}$`，禁止 `api/assets/index.html/favicon.ico`。
- 老安装升级：`EntryPath=="" && !EntryEnabled` → 门禁关闭（行为不变）；`SetupDone` 视为 true（不打扰已有安装，含测试 VPS）；`EnabledServices` 为空时按当前 `systemctl is-enabled` 现状推断（或全 true）。

### 2.2 判定与放行（推荐做法：入口 URL 通过后可记住）

请求进来先过门禁（包在 mux 外层，早于静态资源与 API）：

1. `EntryEnabled == false` → 直接放行（现状）。
2. 路径是 `/ENTRY`（或 `/ENTRY/`，允许结尾斜杠）→ 写入长期 cookie `rv_entry=<EntryPath>`（HttpOnly、SameSite=Lax、1 年、HTTPS 时 Secure）→ `302` 到 `/`。
3. 其它任何路径（`/`、`/assets/*`、`/api/*`）：
   - cookie `rv_entry == EntryPath` → 放行（**前端零改动**，所有写死的 `/api/...` 照常）；
   - 或已有有效管理员会话（已登录）→ 放行（登录态下换 URL 不会把自己挡外面）；
   - 否则 → `404` 空页（与普通 404 无差别，不提示、不跳转，不暴露存在入口）。
4. 访问日志把 URL 里的入口段替换成 `<entry>`，避免入口写进 journal / 事件日志。

优点：页面内所有 `/api`、静态资源路径都不用改；入口 URL 每次都能用，记住了也能直接开 `/`。缺点：cookie 泄漏≈入口泄漏（入口本身是访问门槛，不是登录凭据；登录仍要密码 + 会话）。

### 2.3 设置入口

- 设置页新增一块「安全入口」：开关、入口路径（显示/复制/自定义/重新生成）。修改或重新生成后旧 cookie 立即失效（cookie 值=当前 token，直接比对）。
- 向导第 1 步也放这个开关 + 入口地址展示（留空=保持当前随机值）。
- 关闭开关：根路径恢复公开可达（回到今天的形态）；`EntryPath` 保留，随时可再开。

---

## 三、首次安装终端输出

`init` 输出保留现有内容并加一行入口（`EntryEnabled` 时）：

```
RouterVPN initialized
Panel:      http://<IP>:<PORT>/<entry>
Admin:      admin
Password:   <随机12位>
L2TP PSK:   ...
WG public:  ...
```

`install-vps-remote.sh` 末尾「RouterVPN 安装完成」摘要改为（首次安装）：

```
RouterVPN 安装完成
  面板地址:     http://<HOST>:<PORT>/<entry>   ← 安全访问地址（带安全入口，必须带才能访问）
  普通地址:     http://<HOST>:<PORT>/          ← 不带入口会 404，属正常
  管理员:       admin
  初始密码:     <随机密码>（首次登录后向导会要求修改）
  凭据文件:     /root/router-vpn-init.txt（0600）
  提醒: 云厂商安全组需放行 TCP <PORT> 及所需 UDP VPN 端口
```

- 首次安装**必须**在终端最后单独醒目输出「安全访问地址」这一行（`http://<HOST>:<PORT>/<entry>`），同时在 `init` 输出与 `/root/router-vpn-init.txt` 里也有；升级模式则从 state 读 `entry_path` 拼出安全访问地址打印（入口关闭时打印 `安全入口: 已关闭（直接访问 http://HOST:PORT/）`）。
- 安装脚本最后一步用 `curl` 自检：带入口 → 200，不带入口 → 404（入口开启时），自检结果也打印出来。

升级模式（已存在 state）不打印密码，只提示「已保留原管理员密码 / 安全入口不变，入口见 state 或设置页」。`install-vps.sh` 本来就把远端输出透传到本地终端，不用改。

---

## 四、首次进入向导（4 步）

### 4.1 判定与强制

- `POST /api/auth/login` 成功后返回 / `/api/me` 增加 `setup_completed`；为 false 时前端切到 `#/setup`（独立于常规页面，隐藏侧边栏/导航、不显示 toast/帮助气泡），常规页面不可进入。
- 后端：`SetupDone=false` 时，除 `/api/me`、`/api/auth/*`、`/api/setup/*` 和登录必需的只读查询外，其余改动接口返回 `409`「请先完成初始设置」→ 保证不能绕过前端直接调 API。
- 完成接口 `POST /api/setup/complete` → 校验第 1、2 步已有结果 → `SetupDone=true`、写事件 `admin`/`首次设置向导已完成` → 返回 ok → 前端 `location.hash = '#/overview'`（项目概览）。

### 4.2 各步内容

| 步 | 内容 | 校验 / 行为 | 可跳过 |
| --- | --- | --- | --- |
| 1. 管理员密码与安全入口 | 新密码 + 确认；「启用安全入口」开关（默认开）；显示入口地址（可自定义/重新生成）；提示修改后需用新密码 | 密码规则沿用现有 `handleAdminPassword` 强度校验；与初始随机密码相同是否允许？**建议：必须改**（新密码≠初始密码） | 否（必做） |
| 2. 启用的服务 | 三个复选框：OpenVPN / L2TP(IPsec) / WireGuard；默认全勾；每项显示端口与当前状态 | 取消勾选的服务 → `systemctl disable --now`（停服务 + 取消自启）；勾选 → `enable --now`；写入 `EnabledServices`；写事件 | 否；但允许「全部不勾」？**建议：至少留一个** |
| 3. 计费规则 | 内嵌简化版规则表单（名称/周期/流量配额/限速(沿用 Mbps-kbit/s 下拉)/单价），可连续加多条，列出已添加的 | 复用 `POST /api/billing/rules` 同一校验与落盘 | 可跳过 |
| 4. 测试用户 | 用户名 + 密码（+ 计费规则下拉，可选；协议自动=第 2 步启用的） | 复用 `POST /api/users`；创建后显示「已创建，凭据可在用户详情/一键复制查看」 | 可跳过 |
| 完成 | 汇总（改了密码？入口地址？启用哪些服务？规则 n 条、用户 n 个）→「完成并进入概览」 | `POST /api/setup/complete` | — |

- 允许「上一步」，已填内容保留在前端本次会话里，不重复提交；每一步自己的提交是独立接口（`PUT /api/setup/password`、`/api/setup/entry`、`/api/setup/services`、`/api/setup/rule`、`/api/setup/user`），失败不会把整体搞成半截状态；只有「完成」写入 `SetupDone`。
- 刷新/关闭再回来：`SetupDone=false` 会重新进入向导；已完成的步骤从服务端现状回显（密码已改过无法回显，显示「已修改」；安全入口开关/入口从 state 读；服务勾选从 `EnabledServices` 读；规则/用户数从现有数据读）。

### 4.3 界面

- 沿用现有 `<dialog>`/卡片风格（浅色主题、`#6366f1` 强调、`.btn-sm` 等组件），居中向导卡片：顶部步骤条「1 密码与入口 → 2 服务 → 3 计费规则 → 4 测试用户」，右上可关闭？**不再提供关闭**（未完成不能进主界面）。ESC 等同「上一步」行为需确认（建议 ESC 不关闭、只在上一步可用时退一步）。
- 不新增第三方依赖、不写新的 CSS 框架；字段复用现有表单样式。

---

## 五、概览与「未开启服务」提示

### 5.1 不再提示未启用服务

- `buildProblems`：只有 `EnabledServices[key] == true` 且服务未运行/失败时才出 `service.stopped` / `service.failed`；用户主动停用的协议不再出现在全局横幅/问题列表。
- 前端问题提示只展示服务端返回的 problems（已有逻辑），不再额外拼接「还有 N 个协议未运行」类文案。
- 向导之前（`EnabledServices` 为空）按 systemd 现状推断，不改旧行为。

### 5.2 概览状态文案

`views.js:8` 的 verdict 改为：

- 健康（启用的协议全部运行）：`运行中 · OpenVPN、WireGuard`（「运行中」+ ` · ` + 启用协议名，按 OpenVPN / L2TP / WireGuard 固定顺序）
- 有启用协议异常：`部分服务异常：L2TP`（或 `未运行：L2TP`，沿用现有失败/未运行区分）
- 下面协议 pills：**只列启用协议**（未启用的协议在「服务」页仍可见、可随时开启）。

### 5.3 服务页

- 每个服务卡片仍列出（3 个都在），未启用的显示状态「未启用」（现在显示 stopped）；开机自启开关/启动按钮照旧，启用后同步 `EnabledServices`。

---

## 六、代码改动面（预估）

| 文件 | 改动 |
| --- | --- |
| `main.go` | `State` 新字段；注册 `/api/setup/*` 路由、`/api/me` 加 `setup_completed`、`/api/status` 加 `entry_enabled/entry_path?`（仅已登录）、`enabled_services`；`handleIndex` 外部门禁或 HTTP handler 包装；`handleServices` 启停同时更新 `EnabledServices` |
| `provision.go` | `initInstall` 生成 `EntryPath`、`EntryEnabled=true`、`EnabledServices` 全 true、`SetupDone=false`；输出加 Panel 带入口 |
| 新 `entry.go` | 入口 token 生成/校验、cookie 设置、门禁中间件、日志脱敏、`/api/settings/entry`（GET/PUT：enabled、path、regenerate） |
| 新 `setup.go` | 向导 5 个端点 + `complete`；服务启用应用（systemctl enable/disable --now，复用现有 `setServiceAutostart` 之类）；密码、入口、规则、用户复用现有逻辑 |
| `auth.go` | 登录/`/api/me` 返回补充字段；门禁放行有效 session |
| `problems.go` | 按 `EnabledServices` 过滤 service 类 problem；单测 |
| `scripts/install-vps-remote.sh` | 末尾摘要打印入口 URL + admin + 初始密码（首次安装）；升级模式打印入口地址（从 state 读） |
| `web/assets/js/views.js` | 概览 verdict/pills；设置页「安全入口」块；服务页未启用状态 |
| `web/assets/js/main.js` + 新 `setup.js`（或并入 views） | 登录后判断 setup → 强制 `#/setup`；4 步向导界面与提交；完成后跳 `#/overview` |
| `web/assets/css/*.css` | 向导步骤条/卡片少量样式（复用变量） |
| `*_test.go` | 入口门禁（开/关、cookie、入口路径、404、session 放行、日志脱敏）、init 生成字段、setup 端点状态机、problems 过滤、概览文案函数（若抽成 JS 纯函数则 node 自测） |
| `docs/` + skill | 更新本方案状态、部署文档、`routervpn-panel-maintenance` 技能 |

---

## 七、待确认（请逐条回）

a. **入口记忆方式**：访问 `/入口` 后写长期 cookie（同浏览器以后直接开 `/` 也行；推荐）——还是每次都必须在 URL 带完整 `/入口/...`？  
b. **入口长度/字符**：默认 12 位 `a-z0-9`（去 0/o/1/l/i 混淆字符）、允许 6–32 位自定义，可以吗？  
c. **向导第 1 步强制改密码**：必须改成与初始密码不同的新密码（推荐），还是允许直接下一步用随机密码？  
d. **向导第 2 步**：默认三个服务全勾（推荐）？是否允许「全部不勾」？（建议至少留一个）  
e. **向导第 3、4 步**：允许跳过（推荐）对吧？  
f. **概览**：协议 pills 也只显示已启用的协议（推荐），还是 pills 仍列 3 个、只改「运行中 + 启用协议名」那行文案？  
g. **老安装（含测试 VPS）**：升级后 `SetupDone` 视为已完成、安全入口默认**关闭**（不改变现有访问）；新装才默认开启。这样对吗？

确认后我按顺序做：后端数据/入口门禁 → 安装脚本输出 → setup 端点 + 单测 → 前端概览/设置/服务页 → 向导 UI → 部署测试 VPS 实测（浏览器走一遍新装向导模拟 + 入口 404/放行）→ 更新文档与技能。

---

## 八、实施记录（已完成，测试 VPS + 全新 VM 实测）

- **数据模型**（`main.go`）：`State` 新增 `entry_enabled / entry_path / setup_done / initial_password / enabled_services`，Schema 升到 **10**；`normalizeState` 对老 state：`setup_done=true`、`entry_enabled=false`（行为不变）、`enabled_services` 留空=全部视为已启用。
- **入口门禁**（新 `entry.go`）：`withEntryGate` 包在最外层（`withAccessLog(withEntryGate(withSecurityHeaders(mux)))`）。`EntryEnabled && EntryPath != ""` 时：访问 `/entry`（或 `/entry/`）→ 写 HttpOnly `rv_entry` cookie（365 天）+ 302 到 `/`；带正确 cookie 或有效管理员 session 放行；否则 404。`GET/PUT /api/security/entry`（校验 `^[a-z0-9]{6,32}$`、保留字 api/assets/index.html/favicon.ico；PUT 会按结果给当前浏览器写/清 cookie，事件写「安全入口已开启/已关闭」）。
- **接口**（新 `setup.go`）：`GET /api/setup`（setup_completed / initial_password / entry_* / enabled_services / rules_count / users_count / entry_url）、`POST /api/setup/password`（新≠初，清 `initial_password`）、`POST /api/setup/services`（至少一个；逐协议 `setServiceAutostart` + `setService`，写 `enabled_services` 与事件）、`POST /api/setup/complete`（要求已改密码 + 至少一个启用服务 → `setup_done=true`）。`withSession` 在 `setupPending()`（`Schema>=10 && !SetupDone`）时对非白名单改动返回 409；白名单：GET/HEAD、`/api/auth/*`、`/api/setup*`、`/api/security/entry`、`/api/billing/rules*`、`/api/users*`。
- **启用的服务**：`serviceView.UserEnabled`（`/api/status.services.*.user_enabled`）、`/api/status.enabled_services`、`/api/status.entry_enabled/entry_path`；服务页 start/stop 同步 `enabled_services`（`setUserEnabledFlag`）；`problems.go` 只对启用协议报 `service.stopped/failed`（`problemInput.EnabledServices`，nil=全部启用）。
- **安装**：`initInstall` 写 schema 10 + entry（12 位随机）+ `SetupDone=false` + `InitialPassword=true` + 三个服务启用；输出加 `Entry:` 行。`scripts/install-vps-remote.sh` 末尾摘要改为：**安全访问地址**（带入口）、普通地址（说明 404 属正常）、管理员/初始密码/凭据文件，并在入口开启时用 curl 自检带入口=302 / 不带入口=404 并打印结果；升级模式打印 state 中的入口（关闭时提示未启用）。
- **前端**：`index.html` 加 `#setup-view`（`setup-card`）+ `setup.js`；`core.js` 登录/boot 看 `setup_completed===false` 进向导；`stateLabel` 对 `user_enabled===false` 显示「未启用」；`views.js` 概览 verdict 改「运行中 · OpenVPN、WireGuard」（只列启用协议，pills 同）、异常时「部分服务异常：X」/「未运行：X」；设置页新增「安全入口」区块（开关/入口/随机生成/显示复制 URL/保存）；`setup.js` 四步向导（步骤条、上一步、跳过第 3/4 步、最后完成跳 `#/overview`）。
- **实测（测试 VPS 66.245.217.150）**：迁移后 schema=10 / setup_done=true / entry 关闭；临时把 state 改成「未设置」演示向导 → 浏览器走完 4 步（改密码、保存入口 `testentry123`、启用三服务、加「向导测试规则」、加用户 `wiztest`）→ 完成跳概览显示「运行中 · OpenVPN、L2TP / IPsec、WireGuard」，问题横幅隐藏；`/testentry123` → 302+cookie，`/` 无 cookie → 404；服务页停止 L2TP 后概览变「运行中 · OpenVPN、WireGuard」、pills 仅 2 个、无未运行横幅，服务页 L2TP 显示「未启用」，再启动恢复；设置页安全入口区块显示入口 URL。测完已还原 state 备份（原管理员密码/用户/规则不变，入口关闭）。
- **全新安装实测（multipass `routervpn-client`，Ubuntu 24.04 arm64，二进制 arm64）**：`install-vps-remote.sh --host 192.168.172.53 --binary /tmp/router-vpn --panel-port 18081` 全新执行，终端输出含 `Entry:` 与末尾「安全访问地址 / 普通地址 / 管理员账号 / 初始密码 / 凭据文件」，自检打印「安全入口自检: 通过（带入口 302，不带入口 404）」；六个 systemd 单元全 active。测试后已卸载该机上的 router-vpn 并还原 VM 的 WireGuard 客户端配置（VM 恢复连回测试 VPS）。
- **单测**：`setup_test.go`（入口生成/校验、门禁 404/302/cookie/session/关闭、setup 密码/完成/状态接口、允许路径表、problems 过滤）；`main_test.go` Schema 期望升 10 并断言老状态迁移 setup_done=true/entry=false。`go test ./...` 仅剩已知环境性失败 `TestBillingRuleCRUDSyncAndApplyToNewUser`（本机无 `wg`）。
- 未做/说明：修改入口路径或重新生成后旧 cookie 立即失效（直接比对值）；`rv_entry` cookie 泄漏≈知道入口（入口只是门槛，登录仍要密码）。
