# server/collect.go 模块代码检查

检查日期：2026-12-31（评审批次修复后复检 2026-12-31）
检查依据：`docs/开发文档/代码检查/index.md`、`docs/开发文档/规范/代码规范.md`
检查文件：server/collect.go（含关联的 server/runtime.go、server/diagnose.go、server/main.go）

## 状态日志

| 日期 | 状态 | 说明 |
| --- | --- | --- |
| 2026-12-31 | 已完成 | 检查采集/诊断/API 代码；问题已在实现中修复，无遗留 |

## 检查范围

覆盖 `server/collect.go`（collectInterfaces/collectARP/collectRoutes/collectFirewall/collectPorts/describeRule）、`server/runtime.go`（resolveTool/toolEnv/defaultRun）、`server/diagnose.go`（validateDiagnose/buildToolArgs/runDiagnose/parsePingOutput/doTCPBind）、`server/main.go`（路由/错误信封/Unix socket 0600）。不覆盖打包脚本与前端（另见测试记录与前端渲染验证）。

## 检查方法

通读代码、`go vet ./server`、`go test ./server`、`gofmt -l server`、本机真实命令（非 root/root）冒烟。

## 当前结论

无高/中问题；实现过程中的问题已在提交前修复并回归测试通过，可收口。

## 高

（无）

## 中

### M1 `arp -n` 回退解析字段错位（中）【已修复】

- 位置：`server/collect.go`，`parseArpOutput`。
- 现象：初版按 `f[4]` 取 MAC、`f[5]` 取网口，但实际 `arp -n` 常见输出为 5 列（Flags/Mask 合并），导致 MAC 取错且网口越界 panic。
- 影响：无 `ip neigh` 的降级路径异常。
- 建议/修复：MAC 取 `f[2]`、网口取最后一列、行字段数放宽为 5。
- 用户决策：已按建议修复并回归通过（TestParseArpOutput/TestCollectARPFallback）。

## 低

### L1 `runToolCmd` 传入 nil context（低）【已修复】

- 位置：`server/runtime.go`，`defaultRun`。
- 现象：采集函数调用 `runToolCmd(nil, ...)`，`exec.CommandContext` 会 panic。
- 影响：所有采集在首次调用即崩溃。
- 建议/修复：`defaultRun` 内 nil 时替换为 `context.Background()`。
- 用户决策：已修复。

### L2 随包二进制 `LD_LIBRARY_PATH` 处理（低）【已修复】

- 位置：`server/runtime.go`，`toolEnv`。
- 现象：初版追加第二个 `LD_LIBRARY_PATH` 且未合并已有值，glibc 读取通常取最后一个但行为不明确。
- 影响：随包 ss/ethtool 可能加载系统库或不加载随包库。
- 建议/修复：移除旧值后写入 `libDir[:old]`。
- 用户决策：已修复；本机验证随包 ss 带 `LD_LIBRARY_PATH` 正常运行。

## 修复轮复检

- 复检 `go test ./server` 通过（34 个 Go 测试函数）；`go vet ./server` 无输出；`gofmt -l server` 无输出；`node scripts/ui_check.js` 65 条断言通过。
- 评审批次修复新增/调整：`Iface.Type`（`/sys/class/net/<if>/type`）、`ip -o` 回退（`parseIPAddrText`/`parseIPLinkText`/`parseRouteText`/`parseDefaultDevText`）、`isExtraTableRoute` 按 table 字段过滤、`openListener` 提取、`dig -b`、`raw` 64 KiB 截断、`ifaceTypeText` 前端映射；均带中文注释与单测。

## 已核实可接受（不列为问题）

- `describeRule` 对不认识的 `-m` 模块名与目标只做透传：属于只读展示的降级呈现，不执行任何写操作。
- 非 root 运行 `/api/firewall` 返回 `PERMISSION_DENIED` 与说明，`/api/ports` 降级为空进程名：符合 REQ-001 权限约定（正式以 root 运行）。
