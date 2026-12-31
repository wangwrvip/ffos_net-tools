# REQ-001：ffos net-tools 网络工具应用（com.ffos.net-tools）

| 属性 | 值 |
| --- | --- |
| 需求编号 | REQ-001 |
| 状态 | 进行中 |
| 涉及模块 | 服务（`server/`）、前端（`ui/`）、随包工具（`bin/` 下 `ss`、`ethtool` 及依赖库）、打包脚本（`scripts/`） |
| 关联任务 | TASK-001 |

## 背景

ffos 应用模板目前只有示例骨架（`com.example.app` 改成 `com.ffos.net-tools` /「网络工具」）。运维/开发现场排查板子网络问题时，需要一个在浏览器里就能看的**只读网络查看与诊断**工具：看网口状态是否连通、ARP 邻居表、路由表、iptables 防火墙规则、TCP/UDP 端口监听与连接、缓冲区与 cgroup，并能做 ping / ARP / MTR / traceroute / 端口探测 / DNS / HTTP 等连通性诊断。

用户在 brainstorming 阶段确认的边界：

- **只做查看和诊断**，修改网络配置留到以后；
- **防火墙先看 iptables**（`iptables -S`），不做 `nft` 合并展示；
- 目标板默认只有 `ip`、`arp`、`iptables`、`ping`，没有 `ss`/`ethtool`，因此选**方案 B：随包带 `ss`、`ethtool` 等二进制**（amd64/arm64 两套，依赖按 NEEDED 闭包复制、排除系统基础库）；
- 需要 root 权限：`manifest.json` 为 `schemaVersion: 2` + `permissions: ["root"]`；
- 界面形态与交互细节参考原型 demo（一次性产物，已删除，不作为设计依据）；原型只读展示的数据来自本机 `ip`/`arp`/`iptables`/`ping`/`ss`/`ethtool`/`/sys/class/net`。

## 目标

做成 ffos 服务应用 `com.ffos.net-tools`（显示名「网络工具」），提供 7 个页签页面，全部只读、通过 Go 服务采集本机网络状态：

1. **概览**：默认出口网口/默认网关、网口 UP 数、ARP/路由/防火墙链/端口计数、网口概览表、网络概况表。
2. **诊断**：诊断工具下拉选择（9 个工具）——显示工具作用与网口支持能力，按工具动态呈现输入表单，运行后给出「通/不通 + 摘要 + 原始输出」：
   - `ping`（可指定网口/源地址）、`arping`（`-I`）、`mtr`（`-I`）、`tracepath`、`traceroute`（`-i`，板端无则提示）、
   - TCP 端口探测（Go 标准库 `net.Dial` 直连，可绑定网口源地址）、`nc`（`-s` 源地址）、`dig`（`-b` 源地址，由所选网口 IPv4 解析得到）、`curl`（`--interface`）。
3. **网口**：列表展示状态、链路/carrier、MTU、速率、双工、自协商、驱动（`ethtool -i`）、MAC、IP 地址、收/发流量、错误/丢弃；点网口名看详情面板（ifindex、operstate、carrier、链路、网口类型 `/sys/class/net/<if>/type`（ARPHRD 类型号，如 1→以太网）、速率/双工/自协商/端口类型 `portType`（ethtool `Port:`）/驱动、MAC/IP/flags、链路变化次数 `carrier_changes`、收发字节/包/错误/丢弃、冲突、虚拟设备 bond/bridge/vlan/wireless）。
4. **ARP**：`ip -j -s neigh` 采集（回退 `arp -n`），带 used/confirmed/updated/probes/refcnt/router/来源；状态分布、状态说明表（REACHABLE/STALE/DELAY/PROBE/INCOMPLETE/FAILED/PERMANENT/NOARP/NONE 中文含义）、状态着色、检索与状态筛选。
5. **路由**：概要统计卡（默认网关/出口/条目数/规则数/其他表条目数/linkdown 数）、字段说明表、路由表（族、目标、网关、网口、类型、协议来源、scope、metric、prefsrc、flags）、策略路由规则（`ip rule`）、其他路由表条目（`ip route show table all` 非 local/main）。
6. **防火墙**：`iptables -S` 解析（root）；概要统计、动作分布、链/动作下拉筛选；每条规则有**中文功能说明**（链上下文、匹配条件、目标动作的自然语言翻译），链标题标注用途与策略；字段说明表。
7. **端口/连接**：`ss -tunapieom --cgroup` 采集全部 TCP/UDP 监听与连接；概要统计、状态说明表、缓冲区说明（Recv-Q/Send-Q、skmem 接收/发送缓冲与丢弃）、列表列（协议、状态、Recv-Q、Send-Q、接收缓冲、发送缓冲、丢弃、本地地址、对端地址、进程信息、CGroup 截断悬停完整），支持按端口/地址/进程名/PID/协议/状态/中文含义检索。

所有列表页签支持检索框；ARP/路由/防火墙/端口支持下拉筛选；界面在窄屏下表格可横向滚动、长文本换行。

## 范围

- 包含：
  - 工程标识（`manifest.json` `schemaVersion: 2` + `permissions: ["root"]`、`go.mod`、`Makefile`、`ui/app.js`；`app-key.json` 已由平台方签发，不入库/被 gitignore，打包时存在则打入包根）；
  - 随包工具：`scripts/fetch-tools.sh` 从 Ubuntu noble 源下载解包 `ss`（iproute2）与 `ethtool` 的 amd64/arm64 二进制与依赖库（排除 libc/libm/libstdc++/libgcc_s/libresolv 等系统基础库）到 `third_party/tools/`，`Makefile` 增加 fetch/build-linux-{amd64,arm64}/pack-linux-{amd64,arm64} 目标，`scripts/pack-app.sh` 扩展运行时白名单（`bin/{ss,ethtool}`、`lib/`）；
  - Go 服务 `server/`：网络状态采集（网口/ARP/路由/防火墙/端口/概览）、诊断执行（9 工具、白名单校验、超时与输出截断、网口参数处理）、随包工具定位（相对路径 `bin/`、`LD_LIBRARY_PATH` 等）、HTTP API 与静态前端、错误信封；监听 `FFOS_APP_SOCKET` 或 `127.0.0.1:$FFOS_APP_PORT`（默认 18090），socket 权限 0600；
  - 原生静态前端 `ui/`：7 页签（概览/诊断/网口/ARP/路由/防火墙/端口/连接），检索与筛选、详情面板、中文说明、各数据页签「刷新」按钮与切页签清理网口详情、Host Bridge `v:1`、资源与 API 相对路径；不出现命令行参数展示；`alert/confirm/prompt` 禁用；
  - 测试：Go 单元测试（`server/{collect,diagnose,main,runtime}_test.go`：解析、采集回退、诊断白名单/超时/截断/网口参数、API 端点的 200/400/500、监听权限），前端自检脚本 `scripts/ui_check.js`（零依赖 Node DOM 桩，`make test` 有 node 时调用），本地以本机真实命令/桩脚本冒烟；
  - 文档：REQ、概要设计更新、模块详细设计 `详细设计/net-tools/README.md`、测试用例 `详细设计/测试设计/用例/net-tools.md`、计划 `任务列表/plans/TASK-001.md`、任务导航、符号规则表、进度记忆、测试记录。
- 不包含：
  - 修改网络配置（改 IP/路由/防火墙规则/开关网口/启停服务）；
  - `nft`、`ip6tables` 合并展示（第一期只 iptables -S）；
  - 抓包/流量分析（另有 `ffos_tshark` 应用）；
  - 不随包带 `tracepath`/`traceroute`/`dig`/`nc`/`curl`（板端有则可用，缺失时界面给出明确提示；`ping`/`arp`/`ip`/`iptables` 为板端默认）；
  - `app-key.json` 的签发（已由平台方按其 `root` 权限签发，不入库；不重新签发，平台私钥不得入库）；
  - 本次任务不做真实 ffos 上板安装验证（留待上板测试，记录到测试记录）。

## 验收标准

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | `manifest.json` 为 `com.ffos.net-tools` /「网络工具」、`schemaVersion: 2`、`permissions: ["root"]`、`service.command ["bin/server"]`；`make pack` 只含白名单（manifest/icon/ui/bin/server/存在时的 app-key/随包 `bin/ss`、`bin/ethtool`、`lib/`）；`app-key.json` 已由平台方签发（不入库，打包时存在则打入包根） | `ffos-app validate .`（本机无 CLI 未实测）、`make pack`、`tar -tzf` |
| AC-2 | 服务监听 `FFOS_APP_SOCKET`（0600）或 `127.0.0.1:$FFOS_APP_PORT`（默认 18090）；数据写 `FFOS_APP_DATA_DIR`、配置写 `FFOS_APP_CONFIG_DIR`；只依赖标准库 | 集成/手工测试 + `go.mod` 检查 |
| AC-3 | 网口接口返回 `ip -j addr` 解析的网口（状态/MTU/MAC/地址/flags/默认出口）并补充 `/sys/class/net` 与 `ethtool` 的速率、双工、自协商、驱动、链路变化、收发统计；`ip` 不可用时返回明确错误 | 单元测试 + 本机 curl |
| AC-4 | ARP 接口优先 `ip -j -s neigh`、回退 `arp -n`，返回状态、时间戳/计数、router、来源；页面有状态分布与 9 种状态中文说明 | 单元测试（含回退路径）+ 本机 curl |
| AC-5 | 路由接口返回 IPv4/IPv6 路由（dst/gateway/dev/type/proto/scope/metric/prefsrc/flags）、策略规则 `ip rule`、其他路由表条目；页面有字段说明与 linkdown 提示 | 单元测试 + 本机 curl |
| AC-6 | 防火墙接口以 root 执行 `iptables -S`（非 root 或无权限返回明确错误与提示），解析链/策略/规则/动作；每条规则生成中文功能说明（含 INPUT/FORWARD/OUTPUT/自定义链、协议/端口/地址/网口/否定条件、目标动作） | 单元测试（解析与 describeRule 样例）+ 本机 root curl |
| AC-7 | 端口接口以 `ss -tunapieom --cgroup` 采集全部 TCP/UDP 监听与连接，返回 Recv-Q/Send-Q、skmem 缓冲/丢弃、本地/对端地址、进程、cgroup；无 root 时降级（进程/uid 可能缺失）不崩溃 | 单元测试（解析）+ 本机 root curl |
| AC-8 | 诊断接口按工具白名单执行：`ping`（可 `-I` 网口）、`arping`（`-I`）、`mtr`（`-I`）、`tracepath`、`traceroute`（`-i`）、TCP 端口直连（可绑定网口源地址）、`nc`（`-s` 源地址）、`dig`（`-b` 源地址，由网口解析）、`curl`（`--interface`）；目标/端口参数校验，禁止注入额外参数；超时返回 `error=超时` 与已输出内容，raw 超过 64 KiB 截断并保留首尾与标记；工具缺失返回 `ok=false` + `error="工具未安装：<name>"`（HTTP 200）而不报 500 | 单元测试（命令构造/白名单/超时/截断/缺失）+ 本机 curl |
| AC-9 | 随包 `ss`/`ethtool` 优先使用相对路径 `bin/`（带 `LD_LIBRARY_PATH`），缺失时回退系统命令，均缺失时相关接口给出降级提示；`fetch-tools.sh` 可生成 amd64/arm64 两套运行时 | 单元测试 + `scripts/fetch-tools.sh` 执行检查 |
| AC-10 | 前端 7 页签可用：相对路径 API、Host Bridge `v:1`、各页签检索/筛选、网口详情（含网口类型）、诊断下拉与动态表单（dig 含网口下拉）、防火墙中文说明、端口 CGroup 截断悬停、表格横向滚动；无 `alert/confirm/prompt` | `scripts/ui_check.js`（`make test` 调用）+ 本机浏览器手工检查 |
| AC-11 | 文档（REQ、概要设计、模块设计、测试用例、计划、任务导航、符号规则表、测试记录）齐全；`doc_lint.py` 0 error/0 warning、`doc_symbols.py` 全部 PASS | 命令 |

## 变更记录

| 日期 | 变更内容 | 原因 |
| --- | --- | --- |
| 2026-12-31 | 新建 REQ-001 | 用户确认按原型 demo 与讨论上下文实现 net-tools 应用 |
| 2026-12-31 | 评审修正：app-key 口径（已签发/不入库）、网口类型 `type`、dig `-b` 源地址、raw 截断、测试资产与 UI 自检、原型路径 | 文档评审批次修复（P1-2/P2-1/P2-8/P2-10/P2-11/P3-5） |
