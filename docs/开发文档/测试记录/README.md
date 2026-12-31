# 测试记录

本目录记录测试过程与结果，按「过程、用例、问题、结论」分开保存，便于回溯与复现。

## 记录文件表

| 文件 | 说明 |
| --- | --- |
| [测试日志](测试日志.md) | 按时间顺序记录每次测试的操作与观察（核心记录）。 |
| [用例执行记录](用例执行记录.md) | 按用例编号记录执行矩阵与结论。 |
| [缺陷与异常](缺陷与异常.md) | 记录发现的问题：现象、复现、日志、定位与状态。 |
| [测试报告](测试报告.md) | 阶段性或总体测试报告与结论。 |

## 总体进展

| 阶段 | 范围 | 状态 | 备注 |
| --- | --- | --- | --- |
| TASK-001 本机实现与验证 | M1～M5 随包工具、采集/诊断/API、7 页签前端、测试与文档 | 本机通过（15/17 用例通过、2 部分通过） | 真实 ffos 上板安装、真实浏览器点击待后续收口 |
| TASK-001 交叉构建与 arm64 冒烟 | amd64/arm64 随包工具、`pack-linux-arm64`、sysroot 脚本、qemu 冒烟 | 通过（用户态冒烟） | 不能替代上板 |
| 文档评审批次修复 | P1 2 项 + P2 12 项 + P3 12 项（含 dig `-b`、输出截断、网口类型、ip -o 回退、测试补齐与文档对齐） | 通过（34 Go 测试函数 + 65 前端断言） | 见测试日志 2026-12-31 11:40 起记录 |
| 代码审核 P2/P3 修复 | P2 8 项 + P3 12 项 + 2 条备注（诊断判定、IPv6/端口校验、进程组超时、并发上限、脚本 HTTPS+签名校验、iframe 入口校验、前端检索/筛选/转义、文档口径） | 通过（45 Go 测试函数 + 92 前端断言） | 见测试日志 2026-12-31 阶段三记录 |

## 环境信息

- 主机：Linux x86_64（Linux 6.8.0-90-generic），Go 1.25.1（模块 `go 1.22`，`CGO_ENABLED=0`），Node v22.23.2，Python 3，`qemu-aarch64-static`。
- 构建：本机 `make test` / `make build` / `make pack`；交叉 `make pack-linux-{amd64,arm64}`（产物在 `build/linux-<arch>/`、`dist/`，均不入库）。
- 运行条件：本机以普通用户运行 `./bin/server`（非 root）做冒烟；root 场景需在板端/提权环境验证；无外网 DNS 时 `dig`/`curl` 超时属环境预期。
- 依赖：随包 `third_party/tools/v1/linux-{amd64,arm64}/` 来自 Ubuntu noble 的 `iproute2`/`ethtool`（`scripts/fetch-tools.sh` 获取）；web 前端自检只需 Node，无第三方 npm 包。

## 测试入口

- 统一入口：`make test` → `CGO_ENABLED=0 go test ./server`（45 个 Go 测试函数）+ 有 `node` 时 `node scripts/ui_check.js`（92 条断言）。
- 分层命令：`CGO_ENABLED=0 go test -v ./server`；`go vet ./...`；`gofmt -l server`；`node --check ui/app.js`；`python3 tools/doc_kit/doc_lint.py`；`python3 tools/doc_kit/doc_symbols.py`。
- 冒烟/打包：`make build`、`make pack`、`make pack-linux-arm64`、`scripts/prepare-sysroot-arm64.sh` + `qemu-aarch64-static`。
- 执行结果与日志：记录在 `测试日志.md`、`用例执行记录.md`、`测试报告.md`；证据目录 `证据/`（当前为空，未入库二进制产物）。
