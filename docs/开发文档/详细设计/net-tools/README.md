# net-tools 网络工具应用模块详细设计

更新日期：2026-12-31

## 模块概述

本模块是 `com.ffos.net-tools`（显示名「网络工具」）只读网络查看与诊断应用的主体：Go 标准库 HTTP 服务（`server/`）+ 原生静态前端（`ui/`）+ 随包分发的 `ss`/`ethtool` 运行时（`bin/` 与 `lib/`）。用户在 ffos 桌面打开 `/apps/com.ffos.net-tools/`，通过 7 个页签查看本机网络状态并做连通性诊断。原型见 `.tmp/net-tools-demo/index.html`（只读快照，不入库）与 `/tmp/net-tools-demo/main.go`（本机原型接口参考，不入库）。

## 职责与边界

- 负责：网口、ARP/邻居、路由与策略规则、iptables 规则（含中文功能说明）、TCP/UDP 端口连接与缓冲区/cgroup 的只读采集；诊断工具执行（白名单、参数校验、超时/截断、网口指定）；随包工具定位与回退；HTTP API、错误信封、静态前端。
- 不负责：修改任何网络配置（IP/路由/防火墙/网口开关）；nft/ip6tables 合并展示；抓包与流量分析；平台密钥签发；真实 ffos 上板安装验证。

## 接口定义

接口路径均相对应用根，经 ffos 网关挂在 `/apps/com.ffos.net-tools/` 下（前端使用相对路径 `api/...`）。错误统一为 `{"error":{"code":"...","message":"..."}}`。

```text
GET /api/health
  参数：无
  返回：200 {"ok":true,"euid":int,"tools":{"ss":bool,"ethtool":bool,"ping":bool,"arping":bool,"mtr":bool,"tracepath":bool,"traceroute":bool,"nc":bool,"dig":bool,"curl":bool}}
  错误码：无

GET /api/overview
  参数：无
  返回：200 {"defaultDev":string,"defaultGateway":string,"interfaces":[Iface...],"counts":{"arp":int,"routes":int,"chains":int,"ports":int}}
  错误码：UPSTREAM_ERROR（ip 不可用等）

GET /api/interfaces
  参数：无
  返回：200 {"defaultDev":string,"interfaces":[Iface...]}
  Iface：name/ifindex/state/flags/mtu/mac/addresses/speedMbps/duplex/autoneg/driver/link/carrier/
         carrierChanges/rxBytes/rxPackets/rxErrors/rxDropped/txBytes/txPackets/txErrors/txDropped/collisions/
         virtual(bond/bridge/vlan/wireless)/isDefault
  错误码：UPSTREAM_ERROR

GET /api/arp
  参数：无
  返回：200 {"source":"ip neigh"|"arp -n","entries":[ArpEntry...]}
  ArpEntry：ip/mac/dev/state/source/used/confirmed/updated/probes/refcnt/router
  错误码：UPSTREAM_ERROR（两者均不可用）

GET /api/routes
  参数：无
  返回：200 {"entries":[RouteEntry...],"rules":[string...],"extraTables":[string...]}
  RouteEntry：family/dst/gateway/dev/type/proto/scope/metric/prefsrc/flags/used/expires/mtu
  错误码：UPSTREAM_ERROR

GET /api/firewall
  参数：无
  返回：200 {"source":"iptables -S","chains":[{"name":string,"policy":string,"builtin":bool,"rules":[FirewallRule...]}]}
  FirewallRule：chain/rule/action/proto/dport/sport/src/dst/inIface/outIface/description（中文功能说明）
  错误码：PERMISSION_DENIED（非 root 或 iptables 无权限）、UPSTREAM_ERROR

GET /api/ports
  参数：无
  返回：200 {"source":"ss -tunapieom --cgroup","entries":[PortEntry...]}
  PortEntry：proto/state/recvq/sendq/local/peer/process/uid/cgroup/timer/tcpInfo/skmem（{r,rb,t,tb,f,w,o,bl,d}）
  错误码：UPSTREAM_ERROR（ss 不可用）

GET /api/diagnose?tool=<id>&target=<ip|域名>&iface=<网口>&port=<端口>&dns=<DNS>&url=<URL>
  参数：tool 必填，取 ping|arping|mtr|tracepath|traceroute|tcping|nc|dig|curl；
        其余按工具需要校验：target 必须是合法 IP/域名（不含空格与 - 开头的注入字符），
        port 为 1..65535，iface 必须是已存在网口名，dns 为合法 IP，url 为 http(s) URL。
  返回：200 {"tool":string,"ok":bool,"summary":string,"raw":string,"error":string,
              "latencyMs":string,"ping":{reachable,sent,received,loss,latencyMs,raw},"tcp":{reachable,latencyMs,error}}
  错误码：INVALID_REQUEST（参数非法/工具非白名单/目标缺失）、TOOL_MISSING（工具未安装，ok=false 且说明原因）、TIMEOUT（超时，带说明）
```

## 数据结构

- `Iface`：网口展示结构，由 `ip -j addr` + `/sys/class/net/<if>/` + `ethtool` 合成；`isDefault` 标记默认路由出口。
- `ArpEntry`：`ip -j -s neigh` 解析，回退 `arp -n`（无时间戳时 used/confirmed/updated 为 null）。
- `RouteEntry`：`ip -j -s -d route`（及 `-6`）解析；`table` 固定 `main`；`rules` 来自 `ip rule`；`extraTables` 来自 `ip route show table all` 中非 `local`/`main` 的表项。
- `FirewallRule`：由 `iptables -S` 解析并补 `describeRule` 中文说明；`!` 取反保留在原始规则与说明中。
- `PortEntry`：由 `ss -tunapieom --cgroup` 解析；`skmem` 来自 `skmem:(r,rb,t,tb,f,w,o,bl,d)`；`tcpInfo` 为 `-i` 原始文本；`cgroup` 截断显示在 UI（保留首末段、悬停全文）。
- `ToolSpec`：诊断工具元数据（id/名称/中文用途/是否支持网口/动态表单字段/参数构造模板），服务端白名单来源。
- 配置：无持久化配置；数据目录 `FFOS_APP_DATA_DIR`，配置目录 `FFOS_APP_CONFIG_DIR`（本期不写入业务配置）。

## 流程

1. 启动：定位随包 `bin/ss`、`bin/ethtool`（设置 `LD_LIBRARY_PATH` 指向 `lib/`），不可用时回退系统 `PATH`；监听 `FFOS_APP_SOCKET`（0600）或 `127.0.0.1:$FFOS_APP_PORT`（默认 18090）；`/` 提供 `ui/` 静态资源。
2. 采集：`collectInterfaces`（ip addr + sysfs + ethtool）→ `collectARP`（ip neigh → arp -n 回退）→ `collectRoutes`（ip route v4/v6 + ip rule + table all）→ `collectFirewall`（正式以 root 运行直接执行 `iptables -S`；本机非 root 调试可用 `sudo -n` 提示，不依赖密码）→ `collectPorts`（`ss -tunapieom --cgroup`）。
3. 诊断：校验 tool 白名单 → 校验字段（target/port/iface/dns/url）→ 构造命令参数（禁止 shell 拼接，使用 `exec.CommandContext` 直传 argv）→ 超时（默认 10s，可配置）→ 解析输出（ping 汇总行/TCP 连接结果等）→ 返回 ok/summary/raw。`tcping` 用 `net.DialTimeout` 直连，若指定网口则绑定该网口地址作为源地址。
4. 失败恢复：命令缺失返回 `TOOL_MISSING` 说明；权限不足（iptables/ss）返回 `PERMISSION_DENIED` 并提示以 root 运行；超时杀进程并返回 `TIMEOUT` 与部分输出。

## 依赖

- 平台命令：目标板 `ip`、`arp`、`iptables`、`ping`（默认有）；`ss`、`ethtool` 随包提供（amd64/arm64，来自 Ubuntu noble 包，依赖闭包排除 libc/libm/libstdc++/libgcc_s/libresolv）；可选 `arping`、`mtr`、`tracepath`、`traceroute`、`nc`、`dig`、`curl`（缺失时界面提示未安装）。
- Go 标准库（`go.mod` 仅标准库）；`scripts/fetch-tools.sh` 需要 `python3` 与 `dpkg-deb`、`readelf`；`scripts/pack-app.sh` 需要 `python3`。
- 依赖缺失时降级：随包二进制缺失回退系统 PATH；两者都缺时对应接口返回明确错误/降级提示，不崩溃。
- 本机 arm64 冒烟：`scripts/prepare-sysroot-arm64.sh` 用项目内临时 apt 下载 arm64 libc6/libgcc-s1/gcc-14-base 到 `.tmp/sysroot-arm64/rootfs/`，再用 `qemu-aarch64-static -L .tmp/sysroot-arm64/rootfs -E LD_LIBRARY_PATH=build/linux-arm64/lib build/linux-arm64/bin/ss -h` 冒烟（仅用户态验证，不能替代上板）。

## 测试要点

- 解析测试：`ip -j addr`/`ip -j -s neigh`/`ip route`/`iptables -S`/`ss -tunapieom --cgroup` 的夹具解析；`describeRule` 各动作与否定条件；`skmem` 解析；ping 汇总行与延迟解析。
- 回退测试：`ip neigh` 失败回退 `arp -n`；随包 `ss`/`ethtool` 缺失回退系统命令；两者皆缺的错误提示。
- arm64 冒烟：`scripts/prepare-sysroot-arm64.sh` + `qemu-aarch64-static -L` 验证 `bin/server` 启动与 `bin/ss`/`bin/ethtool` 能加载运行。
- 诊断白名单与参数校验：非法 tool/注入字符/越界端口/不存在的网口被拒绝；每个工具的 argv 构造；网口参数传递（ping -I、arping -I、mtr -I、traceroute -i、nc -s、dig -b、curl --interface、tcping 源地址绑定）；超时与工具缺失。
- API 测试：7 个接口 + diagnose 的 200/400/错误信封；Unix socket 权限 0600；相对路径静态资源。
- 前端自检：Node 桩运行 7 页签渲染、检索/筛选、诊断下拉动态表单、详情面板；无 `alert/confirm/prompt`、无命令行参数展示。
- 刷新与页签行为：数据页签（概览/网口/ARP/路由/防火墙/端口）每次 `showTab` 重新拉取对应接口并渲染，工具栏另有「刷新」按钮（`refreshTab`）手动重拉；诊断页结果保持手动刷新（「开始诊断」）；切换页签时若离开网口页签会清理网口详情面板（`#iface-detail` 位于 section 外）；筛选/检索仅对内存缓存过滤不再请求。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-31 | 0.1.0 | 新建：按原型 demo 与讨论上下文定义模块设计 |
