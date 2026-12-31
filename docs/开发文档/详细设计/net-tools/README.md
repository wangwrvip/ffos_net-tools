# net-tools 网络工具应用模块详细设计

更新日期：2026-12-31

## 模块概述

本模块是 `com.ffos.net-tools`（显示名「网络工具」）只读网络查看与诊断应用的主体：Go 标准库 HTTP 服务（`server/`）+ 原生静态前端（`ui/`）+ 随包分发的 `ss`/`ethtool` 运行时（`bin/` 与 `lib/`）。用户在 ffos 桌面打开 `/apps/com.ffos.net-tools/`，通过 7 个页签查看本机网络状态并做连通性诊断。原型（早期静态快照与原型服务）为一次性产物，已删除，不作为设计依据；实现与文档以当前仓库为准。

## 职责与边界

- 负责：网口、ARP/邻居、路由与策略规则、iptables 规则（含中文功能说明）、TCP/UDP 端口连接与缓冲区/cgroup 的只读采集；诊断工具执行（白名单、参数校验、超时/截断、网口指定与源地址绑定）；随包工具定位与回退；HTTP API、错误信封、静态前端。
- 不负责：修改任何网络配置（IP/路由/防火墙/网口开关）；nft/ip6tables 合并展示；抓包与流量分析；平台密钥签发；真实 ffos 上板安装验证。

## 接口定义

接口路径均相对应用根，经 ffos 网关挂在 `/apps/com.ffos.net-tools/` 下（前端使用相对路径 `api/...`）。错误统一为 `{"error":{"code":"...","message":"..."}}`，HTTP 状态码与 `code` 配对。

```text
GET /api/health
  参数：无
  返回：200 {"ok":true,"euid":int,"tools":{"ss":bool,"ethtool":bool,"ping":bool,"arping":bool,"mtr":bool,
                 "tracepath":bool,"traceroute":bool,"nc":bool,"dig":bool,"curl":bool,"ip":bool,"arp":bool,
                 "iptables":bool},"time":"RFC3339 时间字符串"}
        tools 共 13 项外部命令（随包 bin/ 或系统 PATH 任一可用即 true）；time 为服务端当前时间（RFC3339）。
  错误码：无

GET /api/overview
  参数：无
  返回：200 顶层为独立字段（无 counts 对象）：
        {"defaultDev":string,"defaultGateway":string,"interfaces":[Iface...],
         "arp":{"source":string,"total":int,"reachable":int},
         "routes":{"total":int,"rules":int},
         "firewall":{"source":string,"chains":int,"rules":int} 或 {"error":string},
         "ports":{"source":string,"total":int,"listen":int,"estab":int,"unconn":int}}
        arp/routes/ports 采集失败时对应字段缺省；firewall 采集失败时写 {"error":失败原因} 且不阻断其余字段。
        defaultGateway 取 IPv4 default 路由的 gateway（读取失败为空串）。
  错误码：UPSTREAM_ERROR（网口采集失败；500）

GET /api/interfaces
  参数：无
  返回：200 {"defaultDev":string,"interfaces":[Iface...]}
  Iface：name/ifindex/state/flags/mtu/mac/type/addresses/speedMbps/duplex/autoneg/portType/driver/link/carrier/
         carrierChanges/rxBytes/rxPackets/rxErrors/rxDropped/txBytes/txPackets/txErrors/txDropped/collisions/
         virtual(bond/bridge/vlan/wireless)/isDefault
        type 来自 /sys/class/net/<if>/type（Linux ARPHRD 类型号，如 1=以太网、772=回环），与 portType
        （ethtool 的 Port 字段，如 MII/Twisted Pair）含义不同。
  错误码：UPSTREAM_ERROR（ip -j addr 与 ip -o 回退均失败；500）

GET /api/arp
  参数：无
  返回：200 {"source":"ip neigh"|"arp -n","entries":[ArpEntry...]}
  ArpEntry：ip/mac/dev/state/source/used/confirmed/updated/probes/refcnt/router
  错误码：UPSTREAM_ERROR（ip neigh 与 arp -n 均不可用；500）

GET /api/routes
  参数：无
  返回：200 {"entries":[RouteEntry...],"rules":[string...],"extraTables":[string...]}
  RouteEntry：family/dst/gateway/dev/type/proto/scope/metric/prefsrc/flags/used/expires/mtu/table
        table 来自 `ip -j -s -d route`（ip -j 不可用时回退 `ip -o -s -d route` 文本解析），main 表条目标记为
        "main"；extraTables 为 `ip route show table all` 中表名不是 local/main 的条目。
  错误码：UPSTREAM_ERROR（路由条目与规则均为空时；500）

GET /api/firewall
  参数：无
  返回：200 {"source":"iptables -S","chains":[{"name":string,"policy":string,"builtin":bool,"rules":[FirewallRule...]}]}
  FirewallRule：chain/rule/action/proto/dport/sport/src/dst/inIface/outIface/description（中文功能说明）
  错误码：PERMISSION_DENIED（执行 iptables -S 失败时统一返回此码，message 追加「读取 iptables 规则需要 root 权限」；500）

GET /api/ports
  参数：无
  返回：200 {"source":"ss -tunapieom --cgroup","entries":[PortEntry...]}
  PortEntry：proto/state/recvq/sendq/local/peer/process/uid/ino/sk/cgroup/timer/tcpInfo/skmem（{r,rb,t,tb,f,w,o,bl,d}）
        主命令失败时降级执行 `ss -tunapiem`（无进程/uid/cgroup 等扩展字段），成功时 source 仍标为完整命令。
  错误码：UPSTREAM_ERROR（两条 ss 命令均失败时；500）

GET /api/diagnose?tool=<id>&target=<ip|域名>&iface=<网口>&port=<端口>&dns=<DNS>&url=<URL>
  参数：tool 必填，取 ping|arping|mtr|tracepath|traceroute|tcping|nc|dig|curl；
        其余按工具 fields 校验：target 必须是合法 IP/域名（不含空格与 - 开头的注入字符），
        port 为 1..65535，iface 必须是已存在网口名（网口列表采集失败时仅做格式校验），dns 为合法 IP，
        url 为 http(s) URL。dig 的 fields 为 target/dns/iface。
  返回：200 {"tool":string,"ok":bool,"summary":string,"raw":string,"error":string,
              "latencyMs":string,"ping":{reachable,sent,received,loss,latencyMs,raw,error},"tcp":{reachable,latencyMs,error}}
        工具执行结果一律 HTTP 200，通过 ok=false + error/summary 文本表达失败：
        - 工具缺失：error="工具未安装：<name>"，summary="<name> 未安装，无法执行（…）"；
        - 超时：error="超时"，summary="执行超时（10s）"，raw 为超时前已输出的内容；
        - raw（含 ping.raw）超过 64 KiB 时截断为「头部 + \n...[输出过长，已截断]...\n + 尾部」，
          头部占保留预算 1/3、尾部占 2/3（保留统计行），按 UTF-8 字符边界切分；解析仍基于完整输出。
  错误码：INVALID_REQUEST（参数非法/工具非白名单/目标缺失/网口不存在；400）
```

## 数据结构

- `Iface`：网口展示结构，由 `ip -j addr`（失败时回退 `ip -o addr show` + `ip -o link show` 文本解析）+ `/sys/class/net/<if>/` + `ethtool` 合成；`type` 取 `/sys/class/net/<if>/type`，`portType` 取 ethtool 的 `Port:`（两者含义不同）；`isDefault` 标记默认路由出口。
- `ArpEntry`：`ip -j -s neigh` 解析，回退 `arp -n`（无时间戳时 used/confirmed/updated 为 null）。
- `RouteEntry`：`ip -j -s -d route`（及 `-6`）解析，失败回退 `ip -o -s -d [-6] route` 文本解析；`table` 默认 `main`（文本解析时按 `table` 字段取）；`rules` 来自 `ip rule`；`extraTables` 来自 `ip route show table all` 中表名不是 `local`/`main` 的表项（按 `table` 字段判断）。
- `FirewallRule`：由 `iptables -S` 解析并补 `describeRule` 中文说明；`!` 取反保留在原始规则与说明中。
- `PortEntry`：由 `ss -tunapieom --cgroup` 解析；`ino`/`sk` 为 `ino:`/`sk:` 字段；`skmem` 来自 `skmem:(r,rb,t,tb,f,w,o,bl,d)`；`tcpInfo` 为 `-i` 原始文本；`cgroup` 截断显示在 UI（保留首末段、悬停全文）。
- `ToolSpec`：诊断工具元数据（id/名称/中文用途/是否支持网口/动态表单字段/参数构造模板），服务端白名单来源；`fields` 取值 `target/iface/port/dns/url`，其中 `iface` 对 ping/arping/mtr/traceroute/curl 直接作为网口名传参，对 nc/dig/tcping 先经 `ifaceSourceAddr` 解析为网口 IPv4 源地址再绑定。
- 配置：无持久化配置；数据目录 `FFOS_APP_DATA_DIR`，配置目录 `FFOS_APP_CONFIG_DIR`（本期不写入业务配置）。

## 流程

1. 启动：定位随包 `bin/ss`、`bin/ethtool`（设置 `LD_LIBRARY_PATH` 指向 `lib/`），不可用时回退系统 `PATH`；`openListener` 监听 `FFOS_APP_SOCKET`（0600）或 `127.0.0.1:$FFOS_APP_PORT`（默认 18090）；`/` 提供 `ui/` 静态资源。**须在应用根目录（`bin/server`、`ui/`、`lib/` 所在目录）执行**，所有相对路径都按该工作目录解析。
2. 采集：`collectInterfaces`（ip addr + sysfs + ethtool）→ `collectARP`（ip neigh → arp -n 回退）→ `collectRoutes`（ip route v4/v6 + ip rule + table all）→ `collectFirewall`（以 root 运行直接执行 `iptables -S`，服务端不调用 sudo）→ `collectPorts`（`ss -tunapieom --cgroup`，失败降级 `ss -tunapiem`）。
3. 诊断：校验 tool 白名单 → 校验字段（target/port/iface/dns/url）→ 构造命令参数（禁止 shell 拼接，使用 `exec.CommandContext` 直传 argv；`nc -s`、`dig -b`、`tcping` 用 `ifaceSourceAddr` 解析网口源地址，解析不到时不附加该参数）→ 超时（默认 10s，包级变量，仅单测可覆盖，无环境变量/配置入口）→ 输出截断（raw 上限 64 KiB，保留头尾）→ 解析输出（ping 汇总行/TCP 连接结果等）→ 返回 ok/summary/raw。`tcping` 用 `net.Dial` 直连，若指定网口则绑定该网口地址作为源地址。
4. 失败恢复：工具缺失返回 HTTP 200 + `ok=false` + `error="工具未安装：<name>"` 与 summary 说明；权限不足时 `/api/firewall` 统一返回 500 `PERMISSION_DENIED` 并提示以 root 运行，`/api/ports` 先降级重试再失败返回 500 `UPSTREAM_ERROR`；超时按进程组终止子进程并返回 `error="超时"` 与部分输出（raw 含已输出内容）；请求方取消返回 `error="已取消"`；并发诊断超过上限（4）返回 429 `BUSY`。
5. 判定语义：curl 解析 `-w` 的 HTTP 状态码，仅 `-f` 退出码 0 且 2xx/3xx 判成功；mtr 看末跳非 `???` 且丢包 <100%；tracepath/traceroute 需输出 reached 或目标地址所在跳点；arping 解析 `Received N response(s)` / `packets received` 等响应数（N>0 才算通，`not ARPable` 给出明确说明）；nc 需退出码 0 且含成功文案；dig 用 `+noall +comments +answer` 区分 NOERROR（0 或 N 条结果）/ NXDOMAIN / SERVFAIL 等状态。

## 依赖

- 平台命令：目标板 `ip`、`arp`、`iptables`、`ping`（默认有）；`ss`、`ethtool` 随包提供（amd64/arm64，来自 Ubuntu noble 包，依赖闭包排除 libc/libm/libstdc++/libgcc_s/libresolv）；可选 `arping`、`mtr`、`tracepath`、`traceroute`、`nc`、`dig`、`curl`（缺失时界面提示未安装）。
- Go 标准库（`go.mod` 仅标准库）；`scripts/fetch-tools.sh` 需要 `apt-get`、`dpkg-deb`、`readelf` 与 Ubuntu archive keyring（默认 HTTPS 镜像 + 签名校验，`TOOLS_MIRROR`/`TOOLS_KEYRING` 可覆盖；不需要 python3）；`scripts/pack-app.sh` 需要 `python3`，静态应用与 `entry.type=iframe` 应用缺 `ui/index.html` 时拒绝打包。
- 依赖缺失时降级：随包二进制缺失回退系统 PATH；两者都缺时对应接口返回明确错误/降级提示，不崩溃。
- 本机 arm64 冒烟：`scripts/prepare-sysroot-arm64.sh` 用项目内临时 apt（默认 HTTPS + Ubuntu archive keyring 签名校验，`SYSROOT_MIRROR`/`SYSROOT_KEYRING` 可覆盖）下载 arm64 libc6/libgcc-s1/gcc-14-base 到 `.tmp/sysroot-arm64/rootfs/`，再在应用根目录执行 `qemu-aarch64-static -L .tmp/sysroot-arm64/rootfs -E LD_LIBRARY_PATH=build/linux-arm64/lib build/linux-arm64/bin/ss -h` 冒烟（仅用户态验证，不能替代上板）。

## 测试要点

- 解析测试：`ip -j addr`/`ip -j -s neigh`/`ip route`/`iptables -S`/`ss -tunapieom --cgroup` 的夹具解析；`describeRule` 各动作与否定条件；`skmem` 解析；ping 汇总行与延迟解析；`Iface.Type` 与 `ip -o` 回退解析。
- 回退测试：`ip neigh` 失败回退 `arp -n`；`ip -j` 失败回退 `ip -o`；随包 `ss`/`ethtool` 缺失回退系统命令；两者皆缺的错误提示。
- arm64 冒烟：`scripts/prepare-sysroot-arm64.sh` + `qemu-aarch64-static -L` 验证 `bin/server` 启动与 `bin/ss`/`bin/ethtool` 能加载运行。
- 诊断白名单与参数校验：非法 tool/注入字符/越界端口/不存在的网口被拒绝；接受 IPv6 字面量（含 `%网口` 作用域），端口为纯数字（拒绝 `+22`）；每个工具的 argv 构造；网口参数传递（ping -I、arping -I、mtr -I、traceroute -i、nc -s、dig -b、curl --interface、tcping 源地址绑定）；网口源地址解析失败时不附加 `-b`/`-s`；各工具 ok 判定语义（curl 状态码、mtr 末跳、tracepath/traceroute 到达、arping 响应数、nc 退出码+文案、dig 状态行）；超时、请求取消、并发上限 429、工具缺失、输出截断边界（`server/diagnose_test.go`、`server/main_test.go`）。
- 运行时：随包二进制定位与回退、`toolEnv` 的 `LD_LIBRARY_PATH` 合并、子进程组超时终止与 `WaitDelay` 兜底（`server/runtime_test.go`）。
- API 测试：健康检查、8 个接口的 200/400/500 错误信封（`server/main_test.go`，用 `runToolCmd` 桩输出，不依赖本机真实网络工具）；Unix socket 权限 0600 与回环 TCP 监听（`TestOpenListenerUnixSocket`/`TestOpenListenerTCPLoopback`）；相对路径静态资源。
- 前端自检：`scripts/ui_check.js`（零依赖 Node DOM 桩，`make test` 有 node 时调用，当前 92 条断言）运行 7 页签渲染、网口/端口/防火墙检索与筛选（含「筛选后无匹配规则」与「该链当前没有规则」区分）、诊断下拉动态表单、网口详情（含网口类型映射、`data-iface` 事件委托）、刷新按钮、切页签清理详情面板、`esc` 单引号转义与 `describeRule` 兜底；检查无 `alert/confirm/prompt`、无绝对 API 路径。真实浏览器点击为手工项。
- 刷新与页签行为：数据页签（概览/网口/ARP/路由/防火墙/端口）每次 `showTab` 重新拉取对应接口并渲染，工具栏另有「刷新」按钮（`refreshTab`）手动重拉；诊断页结果保持手动刷新（「开始诊断」）；切换页签时若离开网口页签会清理网口详情面板（`#iface-detail` 位于 section 外）；筛选/检索仅对内存缓存过滤不再请求。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-31 | 0.1.0 | 新建：按原型 demo 与讨论上下文定义模块设计 |
| 2026-12-31 | 0.1.0 | 对齐实现：dig iface/`-b` 源地址、raw 64 KiB 截断、Iface.type、ip -o 回退、overview/health/错误码/字段表按代码现状重写，补充测试资产与工作目录要求 |
| 2026-12-31 | 0.1.0 | 代码审核 P2/P3 修复：工具 ok 判定语义、IPv6 目标与端口校验、进程组超时、并发上限 429、脚本 HTTPS+签名校验与 iframe 前端入口校验；测试口径 45 Go 测试 / 92 前端断言 |
