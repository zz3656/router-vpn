// Package service 提供与 HTTP 无关的服务元数据、变更计划、systemd 状态解析与
// 爱快/客户端接入文案。它只依赖 domain / config / sysops，不读写文件、不启动服务；
// 真正的落盘、重启与事务回滚仍由根包的 App 编排。
package service
