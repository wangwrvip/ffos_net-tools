# TASK-001：ffos net-tools 网络工具应用（com.ffos.net-tools）

更新日期：2026-12-31
状态：进行中

## 目标

按 brainstorming 确认的范围与原型 demo，把 `com.ffos.net-tools` 从模板骨架实现为只读网络查看与诊断应用：7 页签（概览/诊断/网口/ARP/路由/防火墙/端口/连接），板载 `ip`/`arp`/`iptables`/`ping` + 随包 `ss`/`ethtool`，root 权限（`schemaVersion: 2` + `permissions: ["root"]`）。

## 已确认决策

| 日期 | 决策 | 依据 |
| --- | --- | --- |
| 2026-12-31 | 只做查看和诊断，改配置以后再说 | 用户原话 |
| 2026-12-31 | 防火墙先看 iptables（`iptables -S`） | 用户原话 |
| 2026-12-31 | 目标板只有 ip/arp/iptables/ping；选方案 B：随包带 ss/ethtool 二进制（amd64/arm64） | 用户原话与选择 |
| 2026-12-31 | 需要 root 权限（schemaVersion 2 + permissions ["root"]） | 用户原话 |
| 2026-12-31 | 界面以原型 demo 为准：只读查看、各页签中文说明、检索/筛选、诊断下拉动态表单、不展示命令行 | 上下文讨论 |
| 2026-12-31 | 端口按 `ss -tunapieom --cgroup` 采集，列表只保留 CGroup（去掉 UID/计时器/TCP 信息列）；端口只按搜索框按进程搜索（不做进程下拉） | 上下文讨论 |
| 2026-12-31 | 任务档位：full（REQ + 设计 + 用例 + 审核 + 计划） | 用户选择 |

## 范围

- 包含：manifest（schemaVersion 2 + root）、go.mod/Makefile/ui/app.js 标识（已落地）；`scripts/fetch-tools.sh` 获取随包 ss/ethtool（amd64/arm64）与依赖闭包；`scripts/pack-app.sh` 扩展白名单（bin/ss、bin/ethtool、lib/）；Go 服务（采集、诊断、运行时定位、API、静态服务）；原生前端 7 页签（移植 demo 结构）；Go 单测与前端自检；文档（REQ、设计、用例、审核、计划、导航、符号表、测试记录）。
- 不包含：修改配置类操作、nft/ip6tables、随包 arping/mtr/tracepath/traceroute/nc/dig/curl、app-key 签发、真实 ffos 上板验证。

## 实施步骤

### M1 工程标识与随包工具骨架

- `manifest.json`：`schemaVersion: 2`、`permissions: ["root"]`、description/name 保持已落地；`Makefile` 增加 `fetch-tools`、`build-linux-amd64/arm64`、`pack-linux-amd64/arm64` 目标，`build` 复制随包 `bin/ss`、`bin/ethtool` 与 `lib/`。
- `scripts/fetch-tools.sh <amd64|arm64>`：用项目内临时 apt 目录下载 Ubuntu noble 的 `iproute2`（提供 `ss`）与 `ethtool`，`dpkg-deb` 解包，`readelf` NEEDED 闭包复制非系统基础库到 `third_party/tools/v<版本>/linux-<arch>/{bin,lib}`；`scripts/pack-app.sh` 白名单增加 `bin/ss`、`bin/ethtool`、`lib/`（缺失时按现有逻辑处理）；`scripts/pack-arch.sh` 跨架构打包（参考 tshark）。
- 验收：TC-NET-001/002/015。

### M2 采集层（server）

- `server/runtime.go`：随包工具定位（相对路径 `bin/ss`、`bin/ethtool`，带 `LD_LIBRARY_PATH=lib`），回退系统 PATH；`/api/health` 工具可用性。
- `server/collect.go`：`collectInterfaces`（`ip -j addr` + `/sys/class/net` + `ethtool` 速率/双工/自协商/驱动/链路变化/统计）、`collectARP`（`ip -j -s neigh` → `arp -n` 回退）、`collectRoutes`（`ip -j -s -d route` v4/v6、`ip rule`、`ip route show table all` 非 local/main）、`collectFirewall`（`iptables -S` 解析链/策略/规则/动作 + `describeRule` 中文说明）、`collectPorts`（`ss -tunapieom --cgroup` 解析 recvq/sendq/skmem/uid/cgroup/timer/tcpInfo/process）。
- 验收：TC-NET-003～007。

### M3 诊断（server）

- `server/diagnose.go`：工具白名单 `ToolSpec`（ping/arping/mtr/tracepath/traceroute/tcping/nc/dig/curl）与中文元数据；参数校验（target/port/iface/dns/url，防注入）；`exec.CommandContext` argv 构造（网口：ping -I、arping -I、mtr -I、traceroute -i、nc -s 源地址、dig -b 源地址、curl --interface；tcping 绑定网口源地址）；超时与输出截断；ping 汇总解析；`TOOL_MISSING`/`TIMEOUT`。
- 验收：TC-NET-008～014。

### M4 HTTP API 与静态前端

- `server/main.go`/`server/api.go`：路由 `/api/{health,overview,interfaces,arp,routes,firewall,ports,diagnose}`、错误信封、静态 `ui/`、Unix socket 0600 / `127.0.0.1:$FFOS_APP_PORT`（默认 18090）、数据/配置目录环境变量。
- `ui/index.html`、`ui/app.js`：移植 `.tmp/net-tools-demo/index.html` 的 7 页签与全部交互（检索/筛选、网口详情、ARP/路由/防火墙/端口说明表、防火墙中文说明、诊断下拉+动态表单+结果、CGroup 截断悬停、表格横向滚动），API 改为相对路径 `api/...`；Host Bridge `v:1`；无 alert/confirm/prompt。
- 验收：TC-NET-016。

### M5 测试、文档与收尾

- Go 单测（`server/*_test.go`）、`ui/` 自检（Node 桩脚本，如无 node 依赖可用 Go 跑静态检查）、测试记录回填、代码审核文档 `代码检查/src/server/...`；`doc_lint.py`/`doc_symbols.py` 通过；任务导航、进度记忆、符号规则表同步。
- 验收：TC-NET-017。

## 风险与对策

| 风险 | 对策 |
| --- | --- |
| 交叉架构 ss/ethtool 依赖 glibc 版本高于板端 | `fetch-tools.sh` 记录 NEEDED 闭包与最高 GLIBC 版本要求；排除系统基础库；上板前本地 qemu-user 冒烟；核对失败时按板端实际 libc 换用匹配构建 |
| 板端 iproute2/iptables 输出格式差异 | 采集优先 `ip -j` JSON，失败回退 `ip -o`/文本；parse 用宽松规则并单测夹具覆盖 |
| 诊断命令注入/路径穿越 | tool 白名单 + 参数校验（IP/域名/端口/网口名列存在性）+ `exec.CommandContext` 直传 argv，不走 shell |
| 非 root 运行/权限不足 | iptables/ss 权限不足返回 `PERMISSION_DENIED` 与提示；以 root 为正式运行方式（manifest 申请 root） |
| 随包二进制缺失 | 回退系统 PATH；两者皆缺时接口降级提示不崩溃；`pack` 仍拒绝占位 `bin/server` |
| 长列表/长文本撑破页面 | 表格容器横向滚动，长文本换行，CGroup 截断悬停（demo 已验证） |
