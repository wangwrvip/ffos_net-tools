# net-tools 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | net-tools |
| 关联设计 | 详细设计/net-tools/README.md |
| 更新日期 | 2026-12-31 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-NET-001 | REQ-001 | `manifest.json` 为 `com.ffos.net-tools`、`schemaVersion: 2`、`permissions: ["root"]` | 1. `ffos-app validate .`（CLI 不可用则跳过并记录）2. `make pack` 3. `tar -tzf` 检查成员 | 校验通过；包只含白名单（manifest/icon/ui/bin/server/存在时的 app-key/bin/ss/bin/ethtool/lib/） | 手工命令（`make pack` + `tar -tzf`）；无自动化单测 |
| TC-NET-002 | REQ-001 | 服务已构建 | 1. `FFOS_APP_SOCKET=<tmp>/app.sock` 启动 2. 检查 socket 权限 3. `curl --unix-socket` 请求 `api/health` | 监听 Unix socket 权限 0600，返回 200 JSON；未设置时只监听 `127.0.0.1:$FFOS_APP_PORT` | `server/main_test.go`：`TestOpenListenerUnixSocket`、`TestOpenListenerTCPLoopback` + 本机手工 |
| TC-NET-003 | REQ-001 | 本机有 `ip` 命令 | 1. `GET api/interfaces` 2. 模拟 `ip -j` 不可用 | 200，返回网口列表（状态/MTU/MAC/地址/flags/type/rate/双工/驱动/carrierChanges/收发统计/虚拟类型），默认出口标记正确；`ip -j` 失败回退 `ip -o` 文本解析 | `server/collect_test.go`：`TestParseIPAddrJSONAndEnrich`、`TestCollectInterfacesFallbackText`；`server/main_test.go`：`TestInterfacesAPI` + 本机 curl |
| TC-NET-004 | REQ-001 | 本机有 `ip neigh` 或 `arp` | 1. `GET api/arp` 2. 模拟 `ip neigh` 失败 | 返回 entries（ip/mac/dev/state/时间戳/计数/router/来源）；回退 `arp -n` 时 source 为 `arp -n` | `server/collect_test.go`：`TestParseNeighJSON`、`TestParseArpOutput`、`TestCollectARPFallback`；`server/main_test.go`：`TestARPAPI` + 本机 curl |
| TC-NET-005 | REQ-001 | 本机有 `ip` | 1. `GET api/routes` 2. 模拟 `ip -j` 不可用 | 返回 IPv4/IPv6 路由条目（族/目标/网关/网口/类型/协议/scope/metric/prefsrc/flags/table）、`rules`（ip rule）、`extraTables`（表名非 local/main）；`ip -j` 失败回退 `ip -o` 文本解析 | `server/collect_test.go`：`TestCollectRoutesFallbackText`、`TestIsExtraTableRoute`；`server/main_test.go`：`TestRoutesAPI` + 本机 curl |
| TC-NET-006 | REQ-001 | root 权限 | 1. `GET api/firewall` 2. 非 root 运行 | root 下返回链/策略/规则/动作/中文 description（INPUT/FORWARD/OUTPUT 与自定义链、否定条件、ACCEPT/DROP/REJECT/LOG/JUMP）；非 root 返回 500 `PERMISSION_DENIED` 提示 | `server/collect_test.go`：`TestParseIptablesSAndDescribeRule`；`server/main_test.go`：`TestFirewallAPI` + 本机 root curl |
| TC-NET-007 | REQ-001 | root 权限，随包或系统有 `ss` | 1. `GET api/ports` 2. 模拟主命令失败 | 返回 TCP/UDP 全部状态条目（proto/state/recvq/sendq/local/peer/process/uid/ino/sk/cgroup/timer/tcpInfo/skmem）；解析 skmem 各字段与 tcpInfo；主命令失败降级 `ss -tunapiem`，两者失败 500 `UPSTREAM_ERROR` | `server/collect_test.go`：`TestParseSSOutput`、`TestCollectPortsParses`；`server/main_test.go`：`TestPortsAPI` + 本机 root curl |
| TC-NET-008 | REQ-001 | 诊断白名单 | 1. 请求非法 tool/注入目标/越界端口/不存在网口/非法 iface（含 dig 带 iface）2. 合法 IPv6 目标与 `+22` 端口 | 非法请求返回 400 `INVALID_REQUEST`（错误信封 `error.code`），不执行命令；IPv6 字面量（含 `%网口`）通过，端口拒绝 `+22` 等非纯数字并归一化前导零 | `server/diagnose_test.go`：`TestDiagnoseInvalidRequest`、`TestValidateDiagnoseDigIface`、`TestValidateDiagnoseTargetIPv6AndPort` |
| TC-NET-009 | REQ-001 | 桩 `runToolCmd`（不依赖本机 ping） | 1. `GET api/diagnose?tool=ping&target=192.168.50.1&iface=enp2s0` | 200 返回 ok/summary/raw；argv 为 `-c 2 -W 1 -I enp2s0 192.168.50.1` | `server/diagnose_test.go`：`TestDiagnosePingArgv`、`TestBuildToolArgsIface` |
| TC-NET-010 | REQ-001 | 桩 `runToolCmd` | 1. 分别构造 `arping`/`mtr` 带网口 argv 2. 各工具输出判定（curl 状态码、mtr 末跳、tracepath/traceroute 到达、arping 响应数、nc 退出码+文案、dig 状态行） | argv 含 `-I <iface>`；输出按工具语义判通/不通与摘要（另见本机手工 curl） | `server/diagnose_test.go`：`TestBuildToolArgsIface`、`TestDiagnoseToolVerdicts` |
| TC-NET-011 | REQ-001 | 无 `traceroute`（PATH 指向空目录且无随包 bin/） | 1. 请求 `traceroute` | HTTP 200 + `ok=false` + `error="工具未安装：traceroute"` 与 summary 说明，不 500、不崩溃 | `server/diagnose_test.go`：`TestDiagnoseToolMissing`、`TestDiagnoseToolMissingRunDiagnose` |
| TC-NET-012 | REQ-001 | 本机可连本地端口 | 1. `GET api/diagnose?tool=tcping&target=127.0.0.1&port=<监听端口>` 2. 指定不存在端口 3. 指定网口 4. 请求取消 | 可连接返回 ok=true 与耗时；不可连接/超时/取消返回 ok=false 与原因；指定网口时绑定源地址 | `server/diagnose_test.go`：`TestBuildToolArgsIface`（tcping 不构建外部 argv）、`TestDoTCPBind`、`TestRunDiagnoseCanceledContext` + 本机手工 curl |
| TC-NET-013 | REQ-001 | 桩 `runToolCmd`（`ip -j addr` 返回含 IPv4 的 eth0） | 1. 分别构造 `nc`/`dig`/`curl` 带网口 argv 2. 模拟网口源地址解析失败 | 参数正确传递（`nc -s <IP>`、`dig -b <IP>`、`curl --interface <iface>`）；源地址解析失败时不附加 `-s`/`-b` 不报错；缺失时 `工具未安装：<name>` | `server/diagnose_test.go`：`TestBuildToolArgsIface`、`TestBuildToolArgsIfaceSourceFailure`、`TestIfaceSourceAddr`、`TestDigRunWithIface` |
| TC-NET-014 | REQ-001 | 桩 `runToolCmd` 在超时后返回部分输出 | 1. `diagnoseTimeout=100ms` 请求诊断 2. 等待超时 3. 遍历截断边界 limit 1..200 | 返回 `ok=false`、`error="超时"`、summary 含「执行超时」，`raw` 保留已输出内容；`truncateOutput` 在任意 limit 下不超过 limit 且为合法 UTF-8；另 `TestRunDiagnoseTruncatesOutput` 验证 raw 超 64 KiB 截断并保留尾部统计行 | `server/diagnose_test.go`：`TestDiagnoseTimeout`、`TestTruncateOutput`、`TestTruncateOutputBoundary`、`TestRunDiagnoseTruncatesOutput` |
| TC-NET-015 | REQ-001 | 随包 `bin/ss`、`bin/ethtool` 存在/缺失 | 1. 检查运行时定位 2. 检查 `LD_LIBRARY_PATH` 传递 3. 缺失时回退系统 PATH 4. 两者皆缺 5. 命令超时且孙进程持有管道 | 优先随包相对路径；`toolEnv` 对随包二进制追加 `LD_LIBRARY_PATH`（保留原值在后）；缺失回退；皆缺返回降级提示；超时按进程组终止且不阻塞到孙进程退出 | `server/runtime_test.go`：`TestResolveToolFallback`、`TestToolEnv`、`TestDefaultRunKillsProcessGroup` |
| TC-NET-016 | REQ-001 | 前端页面 | 1. `node scripts/ui_check.js` 执行 7 页签渲染 2. 检查网口/端口/防火墙检索与筛选、诊断下拉/动态表单（dig 含网口下拉）/网口详情（type 映射、`data-iface` 事件委托）3. 检查刷新按钮与切页签清理网口详情 4. 检查 `esc` 单引号转义与 `describeRule` 兜底 5. 检查 `alert/confirm/prompt` 与绝对 API 路径 6. 真实浏览器手工点击 | 7 页签渲染正常；检索与筛选生效（端口不匹配搜索显示 0 / N；防火墙区分「该链当前没有规则」与「筛选后无匹配规则」）；诊断下拉切换工具显示作用与动态表单；网口详情显示网口类型与端口类型；各数据页签有「刷新」按钮且会重新请求对应接口；切到非网口页签时网口详情面板被清理；单引号被转义且网口名不进内联 onclick；无 alert/confirm/prompt；请求均为相对路径 | `scripts/ui_check.js`（`make test` 有 node 时调用，92 条断言）+ 手工浏览器 |
| TC-NET-017 | REQ-001 | 文档与符号表 | 1. `python3 tools/doc_kit/doc_lint.py` 2. `python3 tools/doc_kit/doc_symbols.py` 3. `make test` | 0 error/0 warning；符号全 PASS；Go 测试与前端自检通过 | 命令（实测记录见测试记录） |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果。
