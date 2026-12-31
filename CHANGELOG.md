# 更新说明

按版本倒序记录日期、版本号与变更要点。

## 0.1.0（2026-12-31）

- 初始化 ffos 独立应用工程（Go 标准库服务 + 原生静态前端 + 离线打包脚本），应用标识落地为 `com.ffos.net-tools` /「网络工具」。
- 接入 doc-kit 文档套件并完成项目约定初始化。
- 实现只读网络查看与诊断应用（7 页签）：网口（ip/sysfs/ethtool）、ARP/邻居表、路由与策略规则、iptables 防火墙（含中文功能说明）、TCP/UDP 端口连接与缓冲区/CGroup、9 种诊断工具（ping/arping/mtr/tracepath/traceroute/tcp 端口探测/nc/dig/curl）。
- 随包分发 `ss`/`ethtool` 运行时（amd64/arm64），`manifest.json` 升级 `schemaVersion: 2` + `permissions: ["root"]`。
- 诊断 `dig` 支持按网口绑定源地址（`-b`）；诊断输出超过 64 KiB 截断并保留首尾；网口详情增加网口类型（`/sys/class/net/<if>/type`）；`ip -j` 不可用时回退 `ip -o` 文本解析。
