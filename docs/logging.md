# RouterVPN 日志说明

RouterVPN 的控制面板事件日志、服务日志和 API 访问日志共同组成排障记录。

## 事件日志（面板“日志”页 / `events.json`）

- 持久化路径：默认 `/var/lib/router-vpn/events.json`；预览环境由 `ROUTER_VPN_EVENTS` 指定。
- 保留条数：最近 1000 条（`maxEventLog`）。
- 每条事件字段：
  - `time`：RFC3339 时间
  - `level`：`info` / `warn` / `error`
  - `category`：`system` / `auth` / `client` / `user` / `service` / `billing` / `settings`
  - `message`：面向操作员的简述
  - `details`：结构化键值详情，例如 `protocol=l2tp user=test tunnel=10.77.0.2 interface=ppp0 remote=172.16.254.252 since=... rx=... tx=...`
- API：`GET /api/events?limit=500`，支持 `category` 与 `level` 过滤（只返回匹配事件，`limit` 上限 1000）。
- 前端：可按级别、分类筛选，搜索范围包含消息与 `details`。

### 记录范围

- 认证：管理员登录/退出/改密、两步验证绑定密钥生成/开启/关闭及登录两步验证失败，记录来源 IP；不记录两步验证密钥与验证码本身；
- 用户：创建/修改/删除、会话强制清理、账号上限策略；
- 客户端：OpenVPN/L2TP 上下线、单账号超限自动断开较旧会话、重复会话清理；详情包含协议、用户、隧道地址、接口、远端地址、建立时间、收发字节；
- 服务：协议服务启停及失败原因；
- 计费：充值/扣费/套餐与余额变化；
- 设置：公网地址、DNS 等全局设置变化；
- 系统：面板启动/停止等。

## 服务日志（systemd journal）

事件会同步写入服务标准输出，例如：

```
2026/12/22 21:38:52 event[info][client]: L2TP 客户端上线：alice（10.77.0.2，ppp0，172.16.254.252） | protocol=l2tp user=alice tunnel=10.77.0.2 interface=ppp0 remote=172.16.254.252 ...
```

查看：

```sh
journalctl -u router-vpn.service -n 200 --no-pager
journalctl -u router-vpn.service -f
```

## API 访问日志

管理端非 GET 的 `/api/*` 请求以及任何 5xx 响应会写入一条紧凑审计行，避免轮询 GET 刷屏：

```
access[api]: status=200 method=POST path=/api/users remote=172.16.254.252 dur=12ms
```

包含状态码、方法、路径、来源 IP、耗时；POST 请求本身不含密码/密钥。

## 当前未包含的内容

- 协议守护进程（OpenVPN/strongSwan/xl2tpd/WireGuard）的原生日志仍由各自 systemd 单元管理，通过 `journalctl -u router-vpn-openvpn.service` 等命令查看；控制面板日志不会自动导入这些底层日志。
- 事件日志为内存 + JSON 文件保存，未做按天滚动；达到 1000 条后丢弃最旧记录。
