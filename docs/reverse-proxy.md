# HTTPS 反向代理与内置 TLS

面板默认监听 HTTP。公网使用时推荐在面板前放 Caddy 或 Nginx 终止 TLS；也可以让面板自己直接用证书启动 HTTPS。两种方式二选一即可。

## 反向代理必须设置的信任项

面板通过连接来源地址判断 `X-Forwarded-Proto` / `X-Forwarded-For` 是否可信。**默认不信任任何代理转发头**，否则客户端可自行伪造这些头影响 HTTPS Cookie、HSTS 与登录限速/审计 IP。

同机代理需在 `router-vpn.service` 环境里声明可信代理地址（仅填实际代理的 IP 或 CIDR，不要填 `0.0.0.0/0`）：

```ini
# /etc/systemd/system/router-vpn.service.d/reverse-proxy.conf
[Service]
Environment=ROUTER_VPN_TRUSTED_PROXIES=127.0.0.1,::1
Environment=ROUTER_VPN_METRICS_TOKEN=请替换为随机长令牌
```

```sh
systemctl daemon-reload
systemctl restart router-vpn
```

重启面板不会断开现有 VPN 客户端。若代理不在本机（例如 Docker 网桥或另一台内网主机），把上面的地址改成代理的真实 IP/CIDR；如果面板直接暴露在没有可信代理的环境中，删除这一行即可（转发头会被忽略）。

## Caddy 示例（自动 HTTPS）

Caddy 会自动申请并续期证书，默认就会向后端传递 `X-Forwarded-For` 与 `X-Forwarded-Proto`：

```caddyfile
vpn.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8080
}
```

- 把 `127.0.0.1:8080` 换成面板实际端口。
- 如果 Prometheus 只在本机抓取指标，可在站点块里加 `@metrics path /metrics` 与 `respond @metrics 404`，避免 `/metrics` 暴露到公网。
- 订阅链接路径 `/s/<token>` 是给 VPN 客户端拉配置用的，不要拦截。

## Nginx 示例（手动证书 / Certbot）

```nginx
server {
    listen 80;
    server_name vpn.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl http2;
    server_name vpn.example.com;

    ssl_certificate     /etc/letsencrypt/live/vpn.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/vpn.example.com/privkey.pem;

    # 面板请求体很小，限制上传体积即可。
    client_max_body_size 2m;

    # 仅本机抓取时屏蔽指标端点；需要远程抓取时删掉这个 location。
    location = /metrics {
        return 404;
    }

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 60s;
    }
}
```

检查并重载：`nginx -t && systemctl reload nginx`。不要为面板页面配置反向代理缓存；静态资源已由面板自己输出 ETag。

## 使用面板内置 TLS

给面板配置成对出现的证书与私钥即可直接监听 HTTPS，不再需要信任代理头：

```ini
# /etc/systemd/system/router-vpn.service.d/tls.conf
[Service]
Environment=ROUTER_VPN_TLS_CERT=/etc/ssl/router-vpn/fullchain.pem
Environment=ROUTER_VPN_TLS_KEY=/etc/ssl/router-vpn/privkey.pem
```

两个变量必须同时设置，只设一个时面板会拒绝启动；证书文件必须让运行面板的用户可读。修改后同样执行 `systemctl daemon-reload && systemctl restart router-vpn`。

## 暴露面与验证

- 云安全组/UFW 只公网放行 `443`（反向代理方案）或面板的 HTTPS 端口（内置 TLS 方案）；面板 HTTP 端口仅允许本机或代理地址访问，不要把明文端口直接暴露公网。
- VPN 端口（IPsec `500/4500` 与 OpenVPN/L2TP/WireGuard 实际端口）仍按原点安装文档放行，不经过 HTTP 反向代理。
- 反向代理或内置 TLS 生效后访问面板，浏览器地址应为 `https://`；登录 Cookie 会自动带 `Secure`，HTTPS 响应包含 HSTS。若审计日志里所有来源 IP 都显示为代理地址，检查 `ROUTER_VPN_TRUSTED_PROXIES` 是否包含代理 IP，以及代理是否传递了 `X-Forwarded-For`。
- 安全入口、两步验证、登录限速照常生效；反向代理不需要也不应该绕过安全入口路径。
