package app

// app.go：App 结构体（锁纪律、缓存代次）、状态文件路径与 loadApp。

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"router-vpn/internal/session"
	"router-vpn/internal/update"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"router-vpn/internal/domain"
	"router-vpn/internal/problems"
	"router-vpn/internal/system"
	"router-vpn/internal/throttle"
	"router-vpn/internal/usage"
)

// statePath and panelListen default to the systemd deployment paths; the
// environment overrides exist so a development instance can run as an
// unprivileged user without touching /var/lib/router-vpn or port 8080.
var (
	statePath   = envOrDefault("ROUTER_VPN_STATE", dataDir+"/state.json")
	historyPath = envOrDefault("ROUTER_VPN_HISTORY", filepath.Join(filepath.Dir(statePath), "history.json"))
	panelListen = envOrDefault("ROUTER_VPN_LISTEN", "")
	eventsPath  = envOrDefault("ROUTER_VPN_EVENTS", filepath.Dir(statePath)+"/events.json")
	// loginLockPath 持久化登录限速与账号锁定状态（Phase 4d）：面板重启不会清空锁定。
	loginLockPath = envOrDefault("ROUTER_VPN_LOGIN_LOCK", filepath.Join(filepath.Dir(statePath), "login-lock.json"))
	// authThrottle 是数据面 OpenVPN auth-file 的跨进程认证限速（/run 小文件 + flock）。
	authThrottle = throttle.NewAuthThrottle(envOrDefault("ROUTER_VPN_AUTH_THROTTLE", "/run/router-vpn-auth-throttle.json"))
)

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

type App struct {
	// mu 保护 State / sessions / events。临界区里只做内存读写与落盘 state.json，
	// 不允许出现写 /etc、systemctl、生成证书密钥、等待单元 active 这类系统副作用
	// （Phase 3b）。
	mu sync.Mutex
	// applyMu 串行化系统副作用：改受管配置、执行重启计划、生成服务端密钥、踢会话
	// 都要先拿它。锁顺序固定为 applyMu → a.mu（拿住 a.mu 后绝不能再拿 applyMu）。
	applyMu  sync.Mutex
	State    domain.State
	sessions map[string]*adminSession
	events   []domain.Event
	system   *system.Sampler

	// 管理员 TOTP 绑定中的临时密钥（仅内存，重启或 10 分钟超时作废）；由 a.mu 保护。
	totpPendingSecret string
	totpPendingToken  string
	totpPendingAt     time.Time
	totpPendingFails  int

	// 管理员单次登录令牌（仅内存，只存 SHA-256 十六进制摘要；一次有效、5 分钟过期）。
	// 由 a.mu 保护；重启、使用、改密、改名、修改 2FA、登出或恢复备份后失效。
	loginTokenHash string
	loginTokenExp  time.Time

	limiter     *throttle.Limiter
	limiterOnce sync.Once

	rates     *session.RateCache
	ratesOnce sync.Once

	usage          *usage.Manager
	bandwidthMu    sync.Mutex
	bandwidthSig   string
	skipApplyFiles bool // tests only: avoid writing system VPN configs
	// applyFilesHook 仅测试用：替换受管配置写入器（openvpn / l2tp / wireguard /
	// nat），用来注入「写配置失败」并验证 state 与配置一起回滚。
	applyFilesHook func(kind string, st domain.State) error
	// applyUserFilesHook 供单测注入用户配置写入（跳过真正的 /etc 写入与重启）。
	applyUserFilesHook func(st domain.State) error

	updateMu sync.Mutex
	update   update.Status

	// 导入备份后的冻结状态：backupMu 串行化导入；frozen 置位后后台循环与
	// 持久化写点全部跳过/拒绝，防止把刚恢复的文件覆盖回旧数据，直到面板重启。
	backupMu sync.Mutex
	frozen   atomic.Bool

	// Short-lived caches for the 2-second status poll (systemctl show costs
	// ~40ms per call). Generations are bumped on mutations so actions show up
	// immediately; TTL bounds staleness otherwise.
	serviceCacheMu    sync.Mutex
	serviceCacheAt    time.Time
	serviceCacheGen   uint64
	serviceCacheSeen  uint64
	serviceCacheViews map[string]serviceView

	problemsCacheMu   sync.Mutex
	problemsCacheAt   time.Time
	problemsCacheGen  uint64
	problemsCacheSeen uint64
	problemsCache     []problems.Problem

	// collectSessions 的短命快照（1s）：同一轮询 tick 内 /api/sessions、
	// /api/problems、/metrics 共用一次采集（wg show / ip / journalctl 不再重复起
	// 子进程）。断开/重启类动作调 invalidateSessionCache 立即失效。
	sessionCacheMu sync.Mutex
	sessionCache   []session.VPNSession
	sessionCacheAt time.Time

	// events.json 合并写盘（1s）：连接/断开会短时间触发大量事件，逐条持 a.mu
	// 整写最多 1000 条并 fsync 会拖住所有请求。eventsFileMu 串行化文件写，
	// 锁顺序固定 eventsFileMu → a.mu；下面三个字段由 a.mu 保护。
	eventsFileMu    sync.Mutex
	eventsDirty     bool
	eventsTimer     *time.Timer
	eventsFlushPath string
}

// invalidateCaches bumps the cache generations so the next read recomputes
// fresh service state / problems after admin mutations.
func (a *App) invalidateCaches() {
	atomic.AddUint64(&a.serviceCacheGen, 1)
	atomic.AddUint64(&a.problemsCacheGen, 1)
	a.invalidateSessionCache()
}

func (a *App) invalidateSessionCache() {
	a.sessionCacheMu.Lock()
	a.sessionCache = nil
	a.sessionCacheMu.Unlock()
}
func loadApp() (*App, error) {
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return nil, err
	}
	data, encrypted, err := decryptStateBytes(raw)
	if err != nil {
		return nil, err
	}
	var st domain.State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	if st.AdminUser == "" || (st.AdminPassword == "" && st.AdminPasswordHash == "") {
		return nil, errors.New("state is missing panel credentials")
	}
	changed := normalizeState(&st)
	a := &App{State: st, sessions: make(map[string]*adminSession), events: loadEventsFile(eventsPath)}
	// OpenVPN 密钥/证书只在启用 OpenVPN（或曾启用）后才存在；未启用前不在启动时生成
	if serviceProvisioned(st, "openvpn") {
		if err := a.applyOpenVPNUserFiles(st); err != nil {
			log.Printf("openvpn user cert bootstrap warning: %v", err)
		}
		st = a.State // 补齐的个人证书要带进后面的迁移写盘
	}
	if changed {
		if err := a.saveLocked(); err != nil {
			log.Printf("state migration save warning: %v", err)
		}
		if serviceProvisioned(st, "openvpn") {
			certChanged, werr := writeOpenVPNServerConfig(st)
			if werr != nil {
				log.Printf("state migration OpenVPN config warning: %v", werr)
			} else if certChanged && isActive("router-vpn-openvpn.service") {
				if rerr := restartUnit("router-vpn-openvpn.service"); rerr != nil {
					log.Printf("state migration OpenVPN restart warning: %v", rerr)
				}
			}
		}
		if serviceProvisioned(st, "l2tp") {
			if err := writeL2TPConfigs(st); err != nil {
				log.Printf("state migration L2TP config warning: %v", err)
			}
		}
		if serviceProvisioned(st, "wireguard") {
			if err := writeWireGuardConfig(st); err != nil {
				log.Printf("state migration WireGuard config warning: %v", err)
			}
		}
	}
	if !encrypted {
		// 旧版明文 state：启动时顺手迁移成加密存储（不涉及配置改写）。
		if err := a.saveLocked(); err != nil {
			log.Printf("state encrypt save warning: %v", err)
		}
	}
	sanitizeBackupFiles()
	return a, nil
}
