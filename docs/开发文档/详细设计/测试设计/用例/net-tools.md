# net-tools 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | net-tools |
| 关联设计 | 详细设计/net-tools/README.md |
| 更新日期 | 2026-12-31 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-NET-001 | REQ-001 | `manifest.json` 为 `com.ffos.net-tools`、`schemaVersion: 2`、`permissions: ["root"]` | 1. `ffos-app validate .`（若可用）2. `make pack` 3. `tar -tzf` 检查成员 | 校验通过；包只含白名单（manifest/icon/ui/bin/server/可选 app-key/bin/ss/bin/ethtool/lib/） | `make test` 中打包/清单检查 |
| TC-NET-002 | REQ-001 | 服务已构建 | 1. `FFOS_APP_SOCKET=<tmp>/app.sock` 启动 2. 检查 socket 权限 3. `curl --unix-socket` 请求 `api/health` | 监听 Unix socket 权限 0600，返回 200 JSON；仅标准库依赖 | 集成/手工 |
| TC-NET-003 | REQ-001 | 本机有 `ip` 命令 | 1. `GET api/interfaces` | 200，返回网口列表（状态/MTU/MAC/地址/flags/rate/双工/驱动/carrierChanges/收发统计/虚拟类型），默认出口标记正确 | `server/*_test.go` + 本机 curl |
| TC-NET-004 | REQ-001 | 本机有 `ip neigh` 或 `arp` | 1. `GET api/arp` 2. 模拟 `ip neigh` 失败 | 返回 entries（ip/mac/dev/state/时间戳/计数/router/来源）；回退 `arp -n` 时 source 为 `arp -n` | 单元测试（含回退）+ 本机 curl |
| TC-NET-005 | REQ-001 | 本机有 `ip` | 1. `GET api/routes` | 返回 IPv4/IPv6 路由条目（族/目标/网关/网口/类型/协议/scope/metric/prefsrc/flags）、`rules`（ip rule）、`extraTables`（非 local/main） | 单元测试 + 本机 curl |
| TC-NET-006 | REQ-001 | root 权限 | 1. `GET api/firewall` 2. 非 root 运行 | root 下返回链/策略/规则/动作/中文 description（INPUT/FORWARD/OUTPUT 与自定义链、否定条件、ACCEPT/DROP/REJECT/LOG/JUMP）；非 root 返回 PERMISSION_DENIED 提示 | 单元测试（解析与 describeRule）+ 本机 root curl |
| TC-NET-007 | REQ-001 | root 权限，随包或系统有 `ss` | 1. `GET api/ports` | 返回 TCP/UDP 全部状态条目（proto/state/recvq/sendq/local/peer/process/uid/cgroup/timer/tcpInfo/skmem）；解析 skmem 各字段与 tcpInfo；无 root 降级不崩溃 | 单元测试 + 本机 root curl |
| TC-NET-008 | REQ-001 | 诊断白名单 | 1. 请求非法 tool/注入目标/越界端口/不存在网口 | 返回 400 `INVALID_REQUEST`，不执行命令 | `server/diagnose_test.go` 参数校验用例 |
| TC-NET-009 | REQ-001 | 本机有 `ping` | 1. `GET api/diagnose?tool=ping&target=192.168.50.1&iface=enp2s0` | 返回 ok/summary/raw；argv 包含 `-I enp2s0`（网口有效时） | 单元测试（argv 构造）+ 本机 curl |
| TC-NET-010 | REQ-001 | 本机有 `arping`/`mtr` | 1. 分别请求 `arping`/`mtr` 带网口 | argv 含 `-I <iface>`；输出解析为通/不通与摘要 | 单元测试 + 本机 curl |
| TC-NET-011 | REQ-001 | 无 `traceroute` 或用桩 | 1. 请求 `traceroute` | 工具缺失时返回 `TOOL_MISSING` 与说明，不 500、不崩溃 | 单元测试 |
| TC-NET-012 | REQ-001 | 本机可连本地端口 | 1. `GET api/diagnose?tool=tcping&target=127.0.0.1&port=<监听端口>` 2. 指定不存在端口 | 可连接返回 ok=true 与耗时；不可连接/超时返回 ok=false 与原因；指定网口时绑定源地址 | 单元测试 + 本机 curl |
| TC-NET-013 | REQ-001 | `nc`/`dig`/`curl` 存在或桩 | 1. 分别请求三个工具 | 参数正确传递（`-s` 源地址、`-b` 源地址、`--interface`）；缺失时 `TOOL_MISSING` | 单元测试 |
| TC-NET-014 | REQ-001 | 工具执行超时（桩睡眠脚本） | 1. 请求诊断 2. 等待超时 | 进程被杀，返回 `TIMEOUT` 与已输出内容，不残留子进程 | `server/diagnose_test.go` 超时用例 |
| TC-NET-015 | REQ-001 | 随包 `bin/ss`、`bin/ethtool` 存在/缺失 | 1. 检查运行时定位 2. 检查 `LD_LIBRARY_PATH` 传递 3. 缺失时回退系统 PATH 4. 两者皆缺 | 优先随包相对路径；缺失回退；皆缺返回降级提示 | `server/runtime_test.go` |
| TC-NET-016 | REQ-001 | 前端页面 | 1. Node 桩执行 7 页签渲染 2. 检查检索/筛选/诊断下拉/详情面板 3. 检查刷新按钮与切页签清理网口详情 4. 检查 `alert/confirm/prompt` 与命令行参数展示 | 7 页签渲染正常；检索与筛选生效；诊断下拉切换工具显示作用与动态表单；各数据页签有「刷新」按钮且会重新请求对应接口（overview/interfaces/arp/routes/firewall/ports）；切到非网口页签时网口详情面板被清理；无 alert/confirm/prompt；界面无命令行参数 | `ui/` 自检脚本 + 手工浏览器 |
| TC-NET-017 | REQ-001 | 文档与符号表 | 1. `python3 tools/doc_kit/doc_lint.py` 2. `python3 tools/doc_kit/doc_symbols.py` 3. `make test` | 0 error/0 warning；符号全 PASS；测试通过 | 命令 |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果。
