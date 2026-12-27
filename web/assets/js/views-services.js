    // 协议卡片区（服务页主体）：首屏渲染与 2 秒局部刷新共用同一份模板。

import { servicePort, esc, ikuaiCompat, ikuaiCipherHint, ikuaiRouteHint, planSummary } from './pure.js';
import { S, serviceDefs, $, showToast, api, loadData, renderProblems } from './core.js';
import { serviceRow, poolInlineHtml } from './dashboard.js';
import { renderDrawer, showModalDialog, requestCloseDrawer, closeDrawer } from './drawer.js';
import { confirmDialog } from './dialogs.js';

    function serviceCardsHtml(services) {
      const defs = Object.keys(serviceDefs);
      const defaultPools = { openvpn: ['10.8.0.2', '10.8.0.253'], l2tp: ['10.77.0.2', '10.77.0.254'], wireguard: ['10.66.0.2', '10.66.0.254'] };
      const adv = (S.status && S.status.openvpn_advanced) || {};
      const ovpnProto = String(adv.proto || 'udp').toUpperCase();
      return defs.map((k) => {
          const svc = services[k] || {};
          const def = serviceDefs[k];
          const port = svc.port || servicePort(k, S.status);
          const poolStart = svc.pool_start || defaultPools[k][0];
          const poolEnd = svc.pool_end || defaultPools[k][1];
          const protoLabel = k === 'openvpn' ? `/${ovpnProto}` : '/UDP';
          const lzoText = k === 'openvpn' ? ` · LZO 兼容 ${(S.status && S.status.openvpn_lzo !== false) ? '开' : '关'}` : '';
          // 爱快兼容徽章：问题在服务列表就可见，而不是等用户配路由器时才发现。
          const ikCompat = k === 'openvpn' ? ikuaiCompat(adv, !(S.status && S.status.openvpn_lzo === false)) : null;
          const ikBadge = ikCompat ? `<span class="badge ikuai-${ikCompat.level}" title="${esc(ikCompat.title)}">${esc(ikCompat.badge)}</span>` : '';
          return `<div class="panel service-card">
            ${serviceRow({ key: k, ...svc }, false)}
            <div class="service-config-bar">
              <span class="service-config-text mono">端口 ${esc(String(port))}${protoLabel} · 地址池 ${esc(poolStart)}–${esc(poolEnd)}</span>
              ${ikBadge}
              <span class="subtle service-config-meta">开机自启 ${svc.enabled ? '开' : '关'}${lzoText}</span>
              ${poolInlineHtml(k, svc)}
              <button type="button" class="btn-sm ghost" data-service-advanced="${k}">高级配置</button>
            </div>
            <details class="svc-note-fold"><summary>${esc(def.name)} 说明</summary><div class="notice service-note"><strong>说明：</strong>${esc(def.note)}</div></details>
          </div>`;
        }).join('');
    }

    function renderServices() {
      const services = S.status ? S.status.services : {};
      return `<section class="section">
        <div class="section-head"><h2>协议服务</h2><span class="subtle">启停/重启立即生效；端口、地址池与协议高级参数在「高级配置」里保存后生效</span></div>
        <div class="stack" data-service-settings id="service-stack">${serviceCardsHtml(services)}</div>
        <div class="danger-zone">
          <div class="danger-zone-copy">
            <h3>危险操作</h3>
            <div class="subtle">重启全部 VPN 会中断所有服务上的在线会话，仅在异常时使用。</div>
          </div>
          <button type="button" class="danger" id="restart-all-vpn">重启全部 VPN</button>
        </div>
      </section>`;
    }

    // 服务页实时局部刷新（Phase 6c）：只重绘协议卡片区（按钮是事件委托，不丢监听），
    // 危险操作区、折叠说明与滚动位置都不动；卡片内容没变时连 innerHTML 都不碰。
    function syncServicesLive() {
      if (S.page !== 'services' || S.loading) return;
      const stack = $('#service-stack');
      if (stack) {
        const html = serviceCardsHtml(S.status ? S.status.services : {});
        if (stack.innerHTML !== html) stack.innerHTML = html;
      }
      renderProblems();
    }

    async function openServiceAdvanced(name) {
      try {
        const res = await api('/api/services/' + encodeURIComponent(name) + '/advanced');
        S.drawerReturnFocus = document.activeElement;
        S.serviceAdvanced = { service: name, values: (res && res.values) || {}, defaults: (res && res.defaults) || {} };
        S.drawer = { mode: 'service-advanced', service: name };
        S.drawerDirty = false;
        renderDrawer();
        showModalDialog();
      } catch (e) {
        showToast(e.message, 'error');
      }
    }

    function renderOpenVPNAdvancedFields(v) {
      v = v || {};
      const cipher = (v.data_ciphers || [])[0] || 'AES-256-GCM';
      // 与爱快一致的下拉选择（单选）：服务端 data-ciphers 只放这一种，客户端需选同一算法。
      // 爱快 V4 下拉实测有 AES-256-GCM 与 AES-128/192/256-CBC；其它算法爱快要在「附加配置」写 cipher X。
      const cipherGroups = [
        ['AEAD（推荐）', ['AES-256-GCM', 'AES-192-GCM', 'AES-128-GCM', 'CHACHA20-POLY1305']],
        ['CBC', ['AES-256-CBC', 'AES-192-CBC', 'AES-128-CBC', 'CAMELLIA-256-CBC', 'CAMELLIA-192-CBC', 'CAMELLIA-128-CBC']]
      ];
      const cipherOptions = cipherGroups.map(([group, list]) => `<optgroup label="${esc(group)}">${list.map((c) => `<option value="${c}"${c === cipher ? ' selected' : ''}>${c}${c === 'AES-256-GCM' ? '（默认）' : ''}</option>`).join('')}</optgroup>`).join('');
      const opt = (value, label, cur, dflt) => `<option value="${esc(value)}"${(cur || dflt) === value ? ' selected' : ''}>${esc(label)}</option>`;
      return `<div class="drawer-section">
        <h3>协议与认证</h3>
        <div class="field-row">
          <div class="field field-md"><label for="adv-proto">隧道协议</label><select id="adv-proto">
            ${opt('udp', 'UDP（默认）', v.proto, 'udp')}
            ${opt('tcp', 'TCP（客户端需选 TCP）', v.proto, 'udp')}
          </select></div>
          <div class="field field-md"><label for="adv-topology">拓扑</label><select id="adv-topology">
            ${opt('subnet', 'subnet（默认）', v.topology, 'subnet')}
            ${opt('net30', 'net30（老客户端兼容）', v.topology, 'subnet')}
          </select></div>
        </div>
        <div class="field-row">
          <div class="field field-md"><label for="adv-tls-mode">TLS 认证方式</label><select id="adv-tls-mode">
            ${opt('tls-auth', 'tls-auth（静态密钥，默认）', v.tls_mode, 'tls-auth')}
            ${opt('tls-crypt', 'tls-crypt（静态密钥，更强）', v.tls_mode, 'tls-auth')}
            ${opt('off', '关闭（不推荐）', v.tls_mode, 'tls-auth')}
          </select></div>
          <div class="field field-md"><label for="adv-verify">客户端证书校验</label><select id="adv-verify">
            ${opt('require', 'require（必须带客户端证书，默认）', v.verify_client_cert, 'require')}
            ${opt('none', 'none（仅账号密码，兼容爱快默认）', v.verify_client_cert, 'require')}
          </select></div>
        </div>
        <div class="field field-md"><label for="adv-auth-mode">客户端认证方式</label><select id="adv-auth-mode">
          ${opt('user-pass', '账号密码 + 证书（默认）', v.auth_mode, 'user-pass')}
          ${opt('cert-only', '仅客户端证书（爱快静态密钥防封需选）', v.auth_mode, 'user-pass')}
        </select></div>
        <div class="notice">爱快「静态密钥(tls-auth/tls-crypt)」模式不发送账号密码，须选「仅客户端证书」，服务端按证书 CN 识别用户，此时证书校验强制 require；「账号认证」(TLS 关闭) 才用账号密码。tls-crypt 加密整个控制通道，可规避家宽 DPI 按协议指纹封端口。</div>
        <div class="notice">客户端配置（下载的 .ovpn 与“一键复制认证信息”）会按这里同步生成；改了协议 / 加密 / TLS 方式 / 证书校验 / 认证方式后，旧客户端需重新下载配置。</div>
        <div class="ikuai-compat" id="adv-ikuai-preview" aria-live="polite"></div>
      </div>
      <div class="drawer-section">
        <h3>加密与 TLS</h3>
        <div class="field field-md"><label for="adv-cipher">加密算法</label><select id="adv-cipher">${cipherOptions}</select>
          <span class="field-hint">服务端只提供选中的这一种（data-ciphers），客户端必须选同一算法；爱快客户端在「加密算法」下拉里选同名算法。</span></div>
        <div class="field-row">
          <div class="field field-md"><label for="adv-auth-digest">认证摘要</label><select id="adv-auth-digest">
            ${opt('SHA256', 'SHA256（默认）', v.auth_digest, 'SHA256')}
            ${opt('SHA1', 'SHA1（仅老客户端兼容）', v.auth_digest, 'SHA256')}
          </select></div>
          <div class="field field-md"><label for="adv-tls-version">TLS 最低版本</label><select id="adv-tls-version">
            ${opt('1.2', '1.2（默认）', v.tls_version_min, '1.2')}
            ${opt('1.3', '1.3', v.tls_version_min, '1.2')}
          </select></div>
        </div>
        <div class="subtle">爱快 V4「加密算法」下拉里能直接选到 AES-256-GCM 与 AES-128/192/256-CBC（选它们时爱快无需附加配置）；选其它算法（AES-192-GCM、AES-128-GCM、CHACHA20-POLY1305、CAMELLIA-*）时，爱快要在「附加配置」写一行 cipher X。爱快下拉里的 BF-CBC / DES / RC2 / CAST5 / SEED 等老算法现代 OpenVPN 已不支持，不要选。</div>
      </div>
      <div class="drawer-section">
        <h3>MTU 与保活</h3>
        <div class="field-row">
          <div class="field field-sm"><label for="adv-mtu">tun MTU</label><input id="adv-mtu" type="number" min="1400" max="1500" step="1" value="${v.tun_mtu > 0 ? esc(String(v.tun_mtu)) : ''}"><span class="field-hint">1400–1500，留空 = 1500</span></div>
          <div class="field field-sm"><label for="adv-reneg">重协商间隔</label><input id="adv-reneg" type="number" min="0" max="86400" step="1" value="${esc(String(v.reneg_sec || 0))}"><span class="field-hint">秒，0 = 关闭</span></div>
        </div>
        <div class="field-row">
          <div class="field field-sm"><label for="adv-ping">keepalive ping</label><input id="adv-ping" type="number" min="1" max="120" step="1" value="${esc(String(v.keepalive_ping || 5))}"><span class="field-hint">秒</span></div>
          <div class="field field-sm"><label for="adv-timeout">keepalive 超时</label><input id="adv-timeout" type="number" min="15" max="3600" step="1" value="${esc(String(v.keepalive_timeout || 180))}"><span class="field-hint">秒</span></div>
        </div>
        <div class="field-row">
          <div class="field field-sm"><label for="adv-max-clients">最大客户端数</label><input id="adv-max-clients" type="number" min="0" max="4096" step="1" value="${esc(String(v.max_clients || 0))}"><span class="field-hint">0 = 不限</span></div>
          <div class="field"><label>连接限制</label>
            <div class="switch-group">
              <label class="switch"><input type="checkbox" id="adv-client-to-client" ${v.client_to_client ? 'checked' : ''}><span class="switch-track"></span><span>允许客户端互通</span></label>
              <label class="switch"><input type="checkbox" id="adv-single-login" ${v.disable_duplicate_cn ? 'checked' : ''}><span class="switch-track"></span><span>禁止同一账号多设备同时连接</span></label>
            </div>
          </div>
        </div>
        <div class="subtle">keepalive 默认 5 / 180 是按丢包链路调过的值，别随意改小；重协商默认 0（历史掉线根因，改大可能再次掉线）。</div>
      </div>
      <div class="drawer-section">
        <h3>推送</h3>
        <div class="field field-lg"><label for="adv-push-dns">推送 DNS</label><textarea id="adv-push-dns" rows="2" placeholder="223.5.5.5">${esc((v.push_dns || []).join('\n'))}</textarea><span class="field-hint">每行一条，留空 = 使用「设置」页的 DNS</span></div>
        <div class="field field-lg"><label for="adv-push-routes">推送路由</label><textarea id="adv-push-routes" rows="2" placeholder="192.168.10.0/24">${esc((v.push_routes || []).join('\n'))}</textarea><span class="field-hint">CIDR 每行一条，如 192.168.10.0/24</span></div>
        <div class="subtle">爱快客户端需勾上「服务器路由推送」才会接受推送路由。</div>
      </div>
      <div class="drawer-section">
        <h3>附加配置（高阶 · 白名单）</h3>
        <div class="field field-lg"><label for="adv-extra-config">OpenVPN 服务端额外指令</label><textarea id="adv-extra-config" rows="3" spellcheck="false" placeholder="tcp-queue-limit 64">${esc(v.extra_config || '')}</textarea><span class="field-hint">每行一条，留空 = 无</span></div>
        <div class="subtle">白名单：tcp-queue-limit、mtu-disc、mssfix、fragment、sndbuf、rcvbuf、txqueuelen、link-mtu、socket-flags、replay-window。脚本/插件/端口/认证类指令会被拒绝（已有字段或被面板校验管）。</div>
      </div>`;
    }

    function renderL2TPAdvancedFields(v) {
      v = v || {};
      const dns = v.dns || [];
      const ikeDefault = 'aes128-sha256-modp3072,aes256-sha256-modp3072,aes128-sha256-modp2048,aes256-sha256-modp2048,aes256-sha1-modp2048,aes128-sha1-modp2048,3des-sha1-modp1024!';
      const espDefault = 'aes256-sha256,aes128-sha256,aes256-sha1,aes128-sha1,3des-sha1!';
      return `<div class="drawer-section">
        <h3>L2TP / IPsec 参数</h3>
        <div class="field-row">
          <div class="field field-sm"><label for="adv-l2tp-mtu">MTU</label><input id="adv-l2tp-mtu" type="number" min="1000" max="1500" step="1" value="${esc(String(v.mtu || 1400))}"><span class="field-hint">1000–1500</span></div>
          <div class="field field-sm"><label for="adv-l2tp-mru">MRU</label><input id="adv-l2tp-mru" type="number" min="1000" max="1500" step="1" value="${esc(String(v.mru || 1400))}"><span class="field-hint">1000–1500</span></div>
        </div>
        <div class="field-row">
          <div class="field field-md"><label for="adv-l2tp-dns1">首选 DNS</label><input id="adv-l2tp-dns1" type="text" inputmode="decimal" autocomplete="off" placeholder="例如 114.114.114.114" value="${esc(dns[0] || '')}"><span class="field-hint">留空 = 使用「设置」页的 DNS</span></div>
          <div class="field field-md"><label for="adv-l2tp-dns2">备选 DNS</label><input id="adv-l2tp-dns2" type="text" inputmode="decimal" autocomplete="off" value="${esc(dns[1] || '')}"><span class="field-hint">可选</span></div>
        </div>
        <div class="field-row">
          <div class="field field-md"><label for="adv-l2tp-local-id">本地标识</label><input id="adv-l2tp-local-id" type="text" maxlength="64" placeholder="留空 = 不校验标识" value="${esc(v.local_id || '')}"><span class="field-hint">ipsec leftid，可选</span></div>
          <div class="field field-md"><label for="adv-l2tp-remote-id">对方标识</label><input id="adv-l2tp-remote-id" type="text" maxlength="64" placeholder="留空 = 客户端标识任意" value="${esc(v.remote_id || '')}"><span class="field-hint">ipsec rightid，可选</span></div>
        </div>
        <div class="subtle">爱快 L2TP 客户端里的「本地标识 / 对方标识」就是这两项：我们填「本地标识」= 客户端里的「对方标识」，我们填「对方标识」= 客户端里的「本地标识」。留空不加限制（保持现状）。</div>
      </div>
      <div class="drawer-section">
        <h3>认证与保活</h3>
        <div class="field"><label>PPP 认证方式</label>
          <div class="service-checks">
            <label class="service-check"><input type="checkbox" id="adv-l2tp-chap" ${v.disable_chap ? '' : 'checked'}><span>允许 CHAP</span></label>
            <label class="service-check"><input type="checkbox" id="adv-l2tp-mschapv2" ${v.disable_mschapv2 ? '' : 'checked'}><span>允许 MSCHAPv2</span></label>
          </div>
        </div>
        <div class="field-row">
          <div class="field field-sm"><label for="adv-l2tp-echo-iv">LCP echo 间隔</label><input id="adv-l2tp-echo-iv" type="number" min="1" max="120" step="1" value="${esc(String(v.lcp_echo_interval || 10))}"><span class="field-hint">秒</span></div>
          <div class="field field-sm"><label for="adv-l2tp-echo-fail">LCP echo 失败上限</label><input id="adv-l2tp-echo-fail" type="number" min="0" max="10" step="1" value="${esc(String(v.lcp_echo_failure || 0))}"><span class="field-hint">0 = 永不掉线</span></div>
        </div>
        <div class="subtle">默认 10 / 0（只发探测、永不因它踢客户端）是按爱快客户端调过的抗丢包值；不要改成大于 0 的失败上限，爱快不应答 LCP echo 会被误踢。</div>
      </div>
      <div class="drawer-section">
        <h3>IPsec 提议</h3>
        <div class="field field-lg"><label for="adv-l2tp-ike">IKE 提案</label><input id="adv-l2tp-ike" type="text" spellcheck="false" placeholder="${ikeDefault}" value="${esc(v.ike_suites || '')}"><span class="field-hint">ike=，算法用逗号分隔，! 表示强制</span></div>
        <div class="field field-lg"><label for="adv-l2tp-esp">ESP 提案</label><input id="adv-l2tp-esp" type="text" spellcheck="false" placeholder="${espDefault}" value="${esc(v.esp_suites || '')}"><span class="field-hint">esp=</span></div>
        <div class="subtle">留空 = 默认列表（含 3des 兜底）。严格策略可只填 aes256-sha256-modp3072! / aes256-sha256!，需要更老的客户端时再加 3des-sha1-modp1024。</div>
      </div>
      <div class="drawer-section">
        <h3>附加配置（高阶 · 白名单）</h3>
        <div class="field field-lg"><label for="adv-l2tp-extra">pppd 额外选项</label><textarea id="adv-l2tp-extra" rows="3" spellcheck="false" placeholder="asyncmap 0">${esc(v.extra_config || '')}</textarea><span class="field-hint">每行一条，留空 = 无</span></div>
        <div class="subtle">白名单：asyncmap、ipcp-accept-local、ipcp-accept-remote、usepeerdns、lcp-restart、lcp-max-terminate、lcp-max-configure、lcp-max-failure。plugin/connect/logfile 等一律拒绝。</div>
      </div>`;
    }

    function renderWireGuardAdvancedFields(v) {
      v = v || {};
      const ka = (v.keepalive === -1 ? 0 : (v.keepalive || 10));
      const mode = v.allowed_ips_mode || 'all';
      const opt = (value, label, cur) => `<option value="${esc(value)}"${cur === value ? ' selected' : ''}>${esc(label)}</option>`;
      return `<div class="drawer-section">
        <h3>WireGuard 参数</h3>
        <div class="field-row">
          <div class="field field-sm"><label for="adv-wg-mtu">接口与客户端 MTU</label><input id="adv-wg-mtu" type="number" min="1280" max="1500" step="1" value="${esc(String(v.mtu || 1420))}"><span class="field-hint">1280–1500，默认 1420</span></div>
          <div class="field field-sm"><label for="adv-wg-keepalive">客户端心跳 PersistentKeepalive</label><input id="adv-wg-keepalive" type="number" min="0" max="65535" step="1" value="${esc(String(ka))}"><span class="field-hint">秒，0 = 关闭，默认 10</span></div>
        </div>
        <div class="subtle">心跳只影响给客户端导出的配置（PersistentKeepalive）；默认 10 秒与爱快 V4 一致。</div>
      </div>
      <div class="drawer-section">
        <h3>客户端路由与密钥</h3>
        <div class="field field-md"><label for="adv-wg-mode">客户端允许目标网段</label><select id="adv-wg-mode">
          ${opt('all', '全部流量（0.0.0.0/0，全局代理）', mode)}
          ${opt('tunnel', '仅隧道网段（10.66.0.0/24，分流）', mode)}
          ${opt('custom', '自定义网段（下方逐行填写）', mode)}
        </select><span class="field-hint">写入客户端配置的 AllowedIPs。</span></div>
        <div class="field field-lg" id="adv-wg-allowed-wrap"><label for="adv-wg-allowed">自定义允许目标网段</label><textarea id="adv-wg-allowed" rows="2" placeholder="192.168.10.0/24">${esc((v.allowed_ips || []).join('\n'))}</textarea><span class="field-hint">CIDR 每行一条，仅“自定义”模式生效</span></div>
        <div class="field"><label class="switch"><input type="checkbox" id="adv-wg-psk" ${v.disable_psk ? '' : 'checked'}><span class="switch-track"></span><span>使用预共享密钥</span></label><span class="field-hint">PresharedKey，两端须一致。</span></div>
        <div class="subtle">关闭后服务端与客户端配置都不再带 PresharedKey，仅靠公私钥配对（兼容只用公钥的客户端）。</div>
      </div>
      <div class="drawer-section">
        <h3>服务端密钥</h3>
        <div class="danger-zone bare">
          <div class="danger-zone-copy">
            <div class="subtle">当前服务端公钥：<code>${esc((S.status && S.status.wg_server_public_key) || '—')}</code></div>
            <div class="subtle">生成新密钥对后会重启 WireGuard，所有客户端必须重新下载 / 重新导入配置。</div>
          </div>
          <button type="button" class="danger" id="adv-wg-rotate">重新生成服务端密钥</button>
        </div>
      </div>
      <div class="drawer-section">
        <h3>附加配置（高阶 · 白名单）</h3>
        <div class="field field-lg"><label for="adv-wg-extra">[Interface] 额外键值</label><textarea id="adv-wg-extra" rows="2" spellcheck="false" placeholder="FwMark = 0x1234">${esc(v.extra_config || '')}</textarea><span class="field-hint">每行一条 Key = Value，留空 = 无</span></div>
        <div class="subtle">白名单：FwMark、SaveConfig、Table。PreUp/PostUp/PreDown/PostDown 等能执行命令的键一律拒绝。</div>
      </div>`;
    }

    function renderServiceAdvancedDrawer() {
      const name = S.drawer.service;
      const def = serviceDefs[name] || { name: name };
      const svc = (S.status && S.status.services && S.status.services[name]) || {};
      const defaultPools = { openvpn: ['10.8.0.2', '10.8.0.253'], l2tp: ['10.77.0.2', '10.77.0.254'], wireguard: ['10.66.0.2', '10.66.0.254'] };
      const v = (S.serviceAdvanced && S.serviceAdvanced.values) || {};
      const port = svc.port || servicePort(name, S.status);
      const poolStart = svc.pool_start || defaultPools[name][0];
      const poolEnd = svc.pool_end || defaultPools[name][1];
      const lzoOn = S.status ? S.status.openvpn_lzo !== false : true;
      S.drawerDirty = false;
      $('#drawer-title').textContent = `${def.name} 高级配置`;
      $('#drawer-sub').textContent = '保存后重写配置并重启该服务，现有连接会短暂中断';
      $('#drawer-body').innerHTML = `<form id="service-advanced-form" class="stack">
        <div class="drawer-section">
          <h3>基础</h3>
          <div class="field-row">
            <div class="field field-sm"><label for="service-port-${name}">监听端口</label><div class="password-input-line"><input id="service-port-${name}" data-service-port-input="${name}" type="number" min="1" max="65535" step="1" value="${port}" inputmode="numeric"><button type="button" data-service-port-random="${name}" title="随机生成非常用端口">随机</button></div></div>
            <div class="field"><label>开机启动</label><label class="switch"><input type="checkbox" id="svc-adv-autostart" ${svc.enabled ? 'checked' : ''}><span class="switch-track"></span><span>开机自启该服务</span></label></div>
          </div>
          <div class="field-row">
            <div class="field field-sm"><label for="service-pool-start-${name}">地址池起始 IP</label><input id="service-pool-start-${name}" type="text" inputmode="decimal" autocomplete="off" value="${esc(poolStart)}"></div>
            <div class="field field-sm"><label for="service-pool-end-${name}">地址池结束 IP</label><input id="service-pool-end-${name}" type="text" inputmode="decimal" autocomplete="off" value="${esc(poolEnd)}"></div>
          </div>
          ${name === 'openvpn' ? `<div class="field"><label class="switch"><input type="checkbox" id="svc-adv-lzo" ${lzoOn ? 'checked' : ''}><span class="switch-track"></span><span>LZO 兼容</span></label><span class="field-hint">migrate：不实际压缩，同时兼容开/关 LZO 的客户端；关掉即 allow-compression no。</span></div>` : ''}
          <div class="subtle">端口、地址池、开机自启、LZO 兼容与协议参数一起保存：写配置 → 重放防火墙端口 → 重启该服务。</div>
        </div>
        ${name === 'openvpn' ? renderOpenVPNAdvancedFields(v) : ''}
        ${name === 'l2tp' ? renderL2TPAdvancedFields(v) : ''}
        ${name === 'wireguard' ? renderWireGuardAdvancedFields(v) : ''}
        <p class="form-error" id="service-advanced-error" role="alert"></p>
        <div class="form-actions">
          <button type="button" id="svc-adv-cancel">取消</button>
          <button type="button" id="svc-adv-reset">恢复默认</button>
          <button type="submit" class="primary">保存并重启</button>
        </div>
      </form>`;
      const form = $('#service-advanced-form');
      if (form) {
        form.addEventListener('submit', (ev) => { ev.preventDefault(); saveServiceAdvanced(name, form); });
        form.addEventListener('input', () => { S.drawerDirty = true; });
        form.addEventListener('change', () => { S.drawerDirty = true; });
      }
      const cancel = $('#svc-adv-cancel');
      if (cancel) cancel.addEventListener('click', requestCloseDrawer);
      const reset = $('#svc-adv-reset');
      if (reset) reset.addEventListener('click', () => { if (name === 'l2tp') applyL2TPAdvancedDefaults(); else if (name === 'wireguard') applyWireGuardAdvancedDefaults(); else applyOpenVPNAdvancedDefaults(); });
      const rotateBtn = $('#adv-wg-rotate');
      if (rotateBtn) rotateBtn.addEventListener('click', rotateWireGuardServerKey);
      if (name === 'openvpn') {
        ['adv-proto', 'adv-tls-mode', 'adv-verify', 'adv-auth-mode', 'adv-cipher', 'svc-adv-lzo'].forEach((id) => {
          const el = $('#' + id);
          if (el) el.addEventListener('change', updateIKuaiPreview);
        });
        updateIKuaiPreview();
      }
    }

    function applyOpenVPNAdvancedDefaults() {
      const d = (S.serviceAdvanced && S.serviceAdvanced.defaults) || {};
      const setVal = (id, val) => { const el = $('#' + id); if (el) el.value = val; };
      const setSel = (id, val, dflt) => { const el = $('#' + id); if (el) el.value = val || dflt; };
      setSel('adv-proto', d.proto, 'udp');
      setSel('adv-topology', d.topology, 'subnet');
      setSel('adv-tls-mode', d.tls_mode, 'tls-auth');
      setSel('adv-verify', d.verify_client_cert, 'require');
      setSel('adv-auth-mode', d.auth_mode, 'user-pass');
      setSel('adv-auth-digest', d.auth_digest, 'SHA256');
      setSel('adv-tls-version', d.tls_version_min, '1.2');
      setSel('adv-cipher', (d.data_ciphers || [])[0], 'AES-256-GCM');
      setVal('adv-mtu', d.tun_mtu > 0 ? d.tun_mtu : '');
      setVal('adv-reneg', d.reneg_sec || 0);
      setVal('adv-ping', d.keepalive_ping || 5);
      setVal('adv-timeout', d.keepalive_timeout || 180);
      setVal('adv-max-clients', d.max_clients || 0);
      const c2c = $('#adv-client-to-client'); if (c2c) c2c.checked = !!d.client_to_client;
      const sl = $('#adv-single-login'); if (sl) sl.checked = !!d.disable_duplicate_cn;
      const pd = $('#adv-push-dns'); if (pd) pd.value = '';
      const pr = $('#adv-push-routes'); if (pr) pr.value = '';
      const ex = $('#adv-extra-config'); if (ex) ex.value = (d.extra_config || '');
      S.drawerDirty = true;
      updateIKuaiPreview();
    }

    // 高级配置弹窗里的「爱快客户端将这样填写」预览：本地按当前下拉值计算，不发请求。
    function currentOpenVPNAdvancedFromForm() {
      const val = (id, dflt) => { const el = $('#' + id); return el && el.value ? el.value : dflt; };
      return {
        proto: val('adv-proto', 'udp'),
        tls_mode: val('adv-tls-mode', 'tls-auth'),
        verify_client_cert: val('adv-verify', 'require'),
        auth_mode: val('adv-auth-mode', 'user-pass'),
        data_ciphers: [val('adv-cipher', 'AES-256-GCM')]
      };
    }

    function updateIKuaiPreview() {
      const box = $('#adv-ikuai-preview');
      if (!box) return;
      const lzo = !!(($('#svc-adv-lzo') || {}).checked);
      const adv = currentOpenVPNAdvancedFromForm();
      const compat = ikuaiCompat(adv, lzo);
      const cipher = ikuaiCipherHint(adv);
      const route = ikuaiRouteHint();
      box.className = 'ikuai-compat ' + compat.level;
      box.innerHTML = `<strong>爱快客户端将这样填写 · ${esc(compat.title)}</strong>
        <dl class="ikuai-preview">
          <dt>认证方式</dt><dd>${esc(compat.method)}</dd>
          <dt>必填字段</dt><dd>${esc(compat.required_fields.join(' / '))}</dd>
          <dt>账号密码</dt><dd>${compat.needs_credentials ? '需要（用户名 / 密码）' : '不需要（服务端按证书 CN 识别用户）'}</dd>
          <dt>加密算法</dt><dd>${esc(cipher.dropdown)}<div class="subtle">${esc(cipher.note)}</div></dd>
          <dt>附加配置</dt><dd>${esc(cipher.extra_config)}</dd>
          <dt>路由推送</dt><dd>${esc(route.push_route)}；${esc(route.route)}</dd>
          <dt>LZO 压缩</dt><dd>${compat.lzo ? '保持默认开启' : '关闭'}</dd>
        </dl>
        <div class="subtle">${esc(compat.detail)}</div>`;
    }

    function applyL2TPAdvancedDefaults() {
      const d = (S.serviceAdvanced && S.serviceAdvanced.defaults) || {};
      const setVal = (id, val) => { const el = $('#' + id); if (el) el.value = val; };
      const setChk = (id, val) => { const el = $('#' + id); if (el) el.checked = !!val; };
      setVal('adv-l2tp-mtu', d.mtu || 1400);
      setVal('adv-l2tp-mru', d.mru || 1400);
      setVal('adv-l2tp-dns1', (d.dns && d.dns[0]) || '');
      setVal('adv-l2tp-dns2', (d.dns && d.dns[1]) || '');
      setVal('adv-l2tp-local-id', d.local_id || '');
      setVal('adv-l2tp-remote-id', d.remote_id || '');
      setVal('adv-l2tp-echo-iv', d.lcp_echo_interval || 10);
      setVal('adv-l2tp-echo-fail', d.lcp_echo_failure || 0);
      setVal('adv-l2tp-ike', d.ike_suites || '');
      setVal('adv-l2tp-esp', d.esp_suites || '');
      setChk('adv-l2tp-chap', !d.disable_chap);
      setChk('adv-l2tp-mschapv2', !d.disable_mschapv2);
      const ex = $('#adv-l2tp-extra'); if (ex) ex.value = (d.extra_config || '');
      S.drawerDirty = true;
    }

    function applyWireGuardAdvancedDefaults() {
      const d = (S.serviceAdvanced && S.serviceAdvanced.defaults) || {};
      const setVal = (id, val) => { const el = $('#' + id); if (el) el.value = val; };
      setVal('adv-wg-mtu', d.mtu || 1420);
      setVal('adv-wg-keepalive', d.keepalive === -1 ? 0 : (d.keepalive || 10));
      const mode = $('#adv-wg-mode'); if (mode) mode.value = d.allowed_ips_mode || 'all';
      const allowed = $('#adv-wg-allowed'); if (allowed) allowed.value = '';
      const psk = $('#adv-wg-psk'); if (psk) psk.checked = !d.disable_psk;
      const ex = $('#adv-wg-extra'); if (ex) ex.value = (d.extra_config || '');
      S.drawerDirty = true;
    }

    async function rotateWireGuardServerKey() {
      const ok = await confirmDialog('重新生成 WireGuard 服务端密钥？', '生成新密钥会重启 WireGuard，当前所有客户端都会断线，并且必须重新下载 / 重新导入配置才能再连上。', '重新生成');
      if (!ok) return;
      try {
        const res = await api('/api/services/wireguard/rotate-key', { method: 'POST', body: JSON.stringify({}) });
        closeDrawer();
        showToast('WireGuard 服务端密钥已重新生成，请通知所有客户端更新配置', 'success');
        try { await loadData(); } catch (_) {}
      } catch (e) {
        showToast(e.message, 'error');
      }
    }

    async function saveServiceAdvanced(name, form) {
      const err = $('#service-advanced-error');
      if (err) err.textContent = '';
      const fail = (msg) => { if (err) err.textContent = msg; else showToast(msg, 'error'); };
      const port = Number((($('#service-port-' + name) || {}).value || 0));
      if (!Number.isInteger(port) || port < 1 || port > 65535) return fail('端口需为 1-65535 之间的整数');
      const poolStart = String((($('#service-pool-start-' + name) || {}).value || '')).trim();
      const poolEnd = String((($('#service-pool-end-' + name) || {}).value || '')).trim();
      if (!poolStart || !poolEnd) return fail('地址池需要填写起始和结束 IP');
      const payload = { port, pool_start: poolStart, pool_end: poolEnd, autostart: !!($('#svc-adv-autostart') || {}).checked };
      if (name === 'l2tp') {
        const dnsVals = [($('#adv-l2tp-dns1') || {}).value || '', ($('#adv-l2tp-dns2') || {}).value || ''].map((x) => x.trim()).filter(Boolean);
        payload.advanced = {
          mtu: Number(($('#adv-l2tp-mtu') || {}).value || 0),
          mru: Number(($('#adv-l2tp-mru') || {}).value || 0),
          dns: dnsVals,
          local_id: String(($('#adv-l2tp-local-id') || {}).value || '').trim(),
          remote_id: String(($('#adv-l2tp-remote-id') || {}).value || '').trim(),
          ike_suites: String(($('#adv-l2tp-ike') || {}).value || '').trim(),
          esp_suites: String(($('#adv-l2tp-esp') || {}).value || '').trim(),
          disable_chap: !($('#adv-l2tp-chap') || {}).checked,
          disable_mschapv2: !($('#adv-l2tp-mschapv2') || {}).checked,
          lcp_echo_interval: Number(($('#adv-l2tp-echo-iv') || {}).value || 0),
          lcp_echo_failure: Number(($('#adv-l2tp-echo-fail') || {}).value || 0),
          extra_config: (($('#adv-l2tp-extra') || {}).value || '')
        };
        if (!($('#adv-l2tp-chap') || {}).checked && !($('#adv-l2tp-mschapv2') || {}).checked) return fail('CHAP 与 MSCHAPv2 至少允许一种认证方式');
      }
      if (name === 'wireguard') {
        const kaRaw = Number(($('#adv-wg-keepalive') || {}).value || 0);
        const allowedLines = (($('#adv-wg-allowed') || {}).value || '').split(/[\n,]/).map((x) => x.trim()).filter(Boolean);
        payload.advanced = {
          mtu: Number(($('#adv-wg-mtu') || {}).value || 0),
          keepalive: kaRaw === 0 ? -1 : kaRaw,
          allowed_ips_mode: ($('#adv-wg-mode') || {}).value || 'all',
          allowed_ips: allowedLines,
          disable_psk: !($('#adv-wg-psk') || {}).checked,
          extra_config: (($('#adv-wg-extra') || {}).value || '')
        };
      }
      if (name === 'openvpn') {
        payload.lzo = !!($('#svc-adv-lzo') || {}).checked;
        const ciphers = [($('#adv-cipher') || {}).value || 'AES-256-GCM'];
        const lines = (id) => ($('#' + id) ? $('#' + id).value : '').split(/[\n,]/).map((s) => s.trim()).filter(Boolean);
        payload.advanced = {
          proto: ($('#adv-proto') || {}).value || 'udp',
          topology: ($('#adv-topology') || {}).value || 'subnet',
          tls_mode: ($('#adv-tls-mode') || {}).value || 'tls-auth',
          verify_client_cert: ($('#adv-verify') || {}).value || 'require',
          auth_mode: ($('#adv-auth-mode') || {}).value || 'user-pass',
          auth_digest: ($('#adv-auth-digest') || {}).value || 'SHA256',
          tls_version_min: ($('#adv-tls-version') || {}).value || '1.2',
          data_ciphers: ciphers,
          disable_duplicate_cn: !!($('#adv-single-login') || {}).checked,
          tun_mtu: Number(($('#adv-mtu') || {}).value || 0),
          keepalive_ping: Number(($('#adv-ping') || {}).value || 0),
          keepalive_timeout: Number(($('#adv-timeout') || {}).value || 0),
          reneg_sec: Number(($('#adv-reneg') || {}).value || 0),
          max_clients: Number(($('#adv-max-clients') || {}).value || 0),
          client_to_client: !!($('#adv-client-to-client') || {}).checked,
          push_dns: lines('adv-push-dns'),
          push_routes: lines('adv-push-routes'),
          extra_config: (($('#adv-extra-config') || {}).value || '')
        };
      }
      if (payload.advanced && (payload.advanced.tls_mode === 'off' || payload.advanced.verify_client_cert === 'none' || payload.advanced.auth_digest === 'SHA1')) {
        const ok = await confirmDialog('保存降级安全设置？', '关闭 TLS 静态密钥、取消客户端证书校验或使用 SHA1 都会降低安全性，仍要保存吗？', '继续保存');
        if (!ok) return;
      }
      if (name === 'openvpn' && payload.advanced) {
        const compat = ikuaiCompat(payload.advanced, payload.lzo);
        if (compat.level === 'error') {
          const ok = await confirmDialog('当前组合爱快连不上，仍要保存？', compat.detail, '仍然保存');
          if (!ok) return;
        }
      }
      const btn = form.querySelector('button[type=submit]');
      if (btn) btn.disabled = true;
      try {
        const url = '/api/services/' + encodeURIComponent(name) + '/advanced';
        // 先预览（dry_run）：后端只算影响面，不落盘、不写配置、不重启任何服务；
        // 确认框里说的就是真正执行时会做的事。
        const preview = await api(url, { method: 'PUT', body: JSON.stringify({ ...payload, dry_run: true }) });
        const impact = planSummary(preview && preview.plan);
        if (impact.needsConfirm) {
          const ok = await confirmDialog('确认保存并应用？', impact.text, '保存并应用');
          if (!ok) return;
        }
        const res = await api(url, { method: 'PUT', body: JSON.stringify(payload) });
        closeDrawer();
        const applied = planSummary(res && res.plan);
        showToast(res && res.changed && res.changed.length
          ? (applied.drops ? '高级配置已保存，服务已重启' : '高级配置已保存（未重启服务）')
          : '没有需要保存的更改', 'success');
        try { await loadData(); } catch (_) {}
      } catch (e) {
        fail(e.message);
      } finally {
        if (btn) btn.disabled = false;
      }
    }



export {
  serviceCardsHtml,
  renderServices,
  syncServicesLive,
  openServiceAdvanced,
  renderOpenVPNAdvancedFields,
  renderL2TPAdvancedFields,
  renderWireGuardAdvancedFields,
  renderServiceAdvancedDrawer,
  applyOpenVPNAdvancedDefaults,
  currentOpenVPNAdvancedFromForm,
  updateIKuaiPreview,
  applyL2TPAdvancedDefaults,
  applyWireGuardAdvancedDefaults,
  rotateWireGuardServerKey,
  saveServiceAdvanced,
};
