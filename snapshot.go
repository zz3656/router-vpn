package main

import "router-vpn/internal/domain"

// snapshot 在 a.mu 下取一份深拷贝快照：可以在锁外随便读、随便渲染配置。
// 注意别在已经持有 a.mu 时调用（会自锁）。
func (a *App) snapshot() domain.State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.State.Clone()
}
