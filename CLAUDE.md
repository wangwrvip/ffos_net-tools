<!-- doc-kit:claude begin -->
@AGENTS.md

> 上面一行把 `AGENTS.md` 的规则引进本文件；这个块由 doc-kit 维护，安装后不再改动。下面是这个项目自己的补充内容。
<!-- doc-kit:claude end -->

# ffos_net-tools

本文件只放这个项目的补充内容。通用规则在 `AGENTS.md`，不要在这里重复。

## 构建与测试速查

- `make test`：`CGO_ENABLED=0 go test ./server`，本机有 `node` 时再跑 `node scripts/ui_check.js`（前端零依赖 DOM 桩自检；无 node 时跳过并提示）；当前 45 个 Go 测试函数 + 92 条前端自检断言
- `make build`：`CGO_ENABLED=0 go build -trimpath -o bin/server ./server`，并复制随包 `ss`/`ethtool` 到 `bin/`、依赖库到 `lib/`（缺 `third_party/tools/...` 时先 `make fetch-tools`）
- `make fetch-tools`：下载并解包随包 ss/ethtool（amd64/arm64）到 `third_party/tools/v1/linux-{amd64,arm64}/`（需要 `apt-get`、`dpkg-deb`、`readelf`、Ubuntu archive keyring 与网络；默认 HTTPS 镜像并启用 apt 签名校验，`TOOLS_MIRROR`/`TOOLS_KEYRING` 可覆盖）
- `make pack`：先 `make build`，再 `scripts/pack-app.sh . dist/com.ffos.net-tools.opkg`（需要 `python3`；自定义白名单含 `bin/ss`、`bin/ethtool`、`lib/`，与 `ffos-app pack` 不等价；未构建的占位 server 或缺少随包工具时拒绝打包）
- `make clean`：删除 `bin/`、`dist/`、`lib/`、`third_party/`、`.tmp/`
- 文档自检：`python3 tools/doc_kit/doc_lint.py`；符号校验：`python3 tools/doc_kit/doc_symbols.py`
- 跨架构：`make build-linux-{amd64,arm64}` / `make pack-linux-{amd64,arm64}`（构建目录 `build/linux-<arch>/`，不覆盖本机 `bin/`）；`scripts/prepare-sysroot-arm64.sh` 准备 qemu 冒烟用 arm64 sysroot（`.tmp/sysroot-arm64/`）
- 新任务编码前先走 `superpowers:brainstorming`

## 架构速览

`com.ffos.net-tools`（显示名「网络工具」）：只读网络查看与诊断应用（Go 标准库后端 + 原生静态前端 + 随包 `ss`/`ethtool`），TASK-001 已实现。

- 应用标识：`manifest.json` 的 `id` 为 `com.ffos.net-tools`、`name` 为 `网络工具`、`version` 为 `0.1.0`、`schemaVersion: 2`、`permissions: ["root"]`（`entry.type: iframe`，`service.command: ["bin/server"]`，`upstream.kind: unix`）；`go.mod` 模块 `example.com/ffos-net-tools`（仅标准库）；`Makefile` 的 `APP_ID` 为 `com.ffos.net-tools`。`app-key.json` 已由平台方签发（gitignore，不入库），打包时存在则打入包根。
- `server/main.go`：`defaultPort`（18090）、`apiError`/`writeJSON`、`toolStatus`（13 个外部命令可用性）、`newHandler`（路由 `/api/health`、`/api/overview`、`/api/interfaces`、`/api/arp`、`/api/routes`、`/api/firewall`、`/api/ports`、`/api/diagnose`，其余从 `ui/` 提供静态资源）、`openListener`（优先 `FFOS_APP_SOCKET` Unix socket 权限 0600，否则 `127.0.0.1:$FFOS_APP_PORT` / `defaultPort`）、`main`。
- `server/collect.go`：采集层——`collectInterfaces`（`ip -j addr`，失败回退 `ip -o addr/link`；补 `/sys/class/net` 与 `ethtool`；`Iface.Type` 取 `/sys/class/net/<if>/type`，与 `PortType` 区分）、`collectARP`（`ip -j -s neigh` 回退 `arp -n`）、`collectRoutes`（`ip -j -s -d route` 失败回退 `ip -o`；`ip rule`、`extraTables` 按 table 字段过滤）、`collectFirewall`（`iptables -S` + `describeRule` 中文说明）、`collectPorts`（`ss -tunapieom --cgroup`，失败降级 `ss -tunapiem`）。
- `server/diagnose.go`：9 工具白名单 `diagnoseTools`、参数校验 `validateDiagnose`（网口存在性/格式、DNS 为 IP、URL 为 http(s)）、`buildToolArgs`（`exec.CommandContext` 直传 argv；`nc -s`/`dig -b`/`tcping` 用 `ifaceSourceAddr` 解析网口 IPv4 源地址）、`runDiagnose`（超时 `diagnoseTimeout` 默认 10s，仅单测可覆盖；`raw` 上限 `maxDiagnoseRawBytes` 64 KiB，`truncateOutput` 保留头尾；工具缺失/超时返回 HTTP 200 + `ok=false` + `error`/`summary` 文本）。
- `server/runtime.go`：随包 `bin/ss`、`bin/ethtool` 定位（`resolveTool` 优先 `./bin/<name>`，否则回退系统 PATH）与 `toolEnv`（随包二进制追加 `LD_LIBRARY_PATH=./lib`）、`runToolCmd`（可注入桩的 `runnerFunc`）。
- `ui/index.html`、`ui/app.js`：7 页签只读界面（概览/诊断/网口/ARP/路由/防火墙/端口-连接），API 相对路径 `api/...`，Host Bridge `v: 1`；数据页签切页/点「刷新」重拉接口，切离网口页清理详情面板，检索/筛选仅前端过滤，诊断结果手动执行；`TOOLS` 元数据与后端白名单一致。
- `scripts/pack-app.sh`：解析 `manifest.json`，只打包运行时白名单（`manifest.json`、`app-key.json` 存在时、`ui/`、`icon.svg`、`bin/server`、`bin/ss`、`bin/ethtool`、`lib/`），要求随包工具存在且可执行，拒绝占位脚本；静态应用与 `entry.type=iframe`（含服务型 iframe）应用缺少 `ui/index.html` 时拒绝打包。
- 文档入口：`docs/开发文档/index.md`（概要设计、REQ-001、详细设计、测试设计/用例、计划、代码检查与测试记录均已落地）。

## 最容易违反的硬约束

- 服务只监听 `FFOS_APP_SOCKET` 或 `127.0.0.1:$FFOS_APP_PORT`，禁止绑定公网地址；socket 权限 0600。
- 页面与接口位于 `/apps/<id>/` 子路径；前端资源与 API 请求必须使用相对路径（如 `./app.js`、`api/interfaces`），不能以 `/` 开头。
- 服务必须在应用根目录（`bin/server`、`ui/`、`lib/` 所在目录）执行，`ui/`、`bin/`、`lib/` 都按相对工作目录解析。
- 应用数据写入 `FFOS_APP_DATA_DIR`，配置写入 `FFOS_APP_CONFIG_DIR`，不要写入程序目录。
- 只依赖 ffos 公开应用契约，不引用 ffos 内部 Go 包；`go.mod` 仅标准库（第三方依赖须经用户确认并记录）。
- `bin/server` 未构建（仍是占位脚本）或缺 `ui/index.html`（静态应用或 `entry.type=iframe` 应用）、随包 `bin/ss`、`bin/ethtool`、`lib/` 时 `make pack` 会拒绝打包；`pack-app.sh` 依赖 `python3`；`make pack` 是自定义打包，与 `ffos-app pack` 不等价。
- 平台私钥绝不能提交到仓库或发给开发者；`app-key.json` 已由平台方签发且被 gitignore，不得提交或重新生成，缺失时上传安装会被拒（`APP_KEY_INVALID`）。
- 界面弹窗交互 `alert/confirm/prompt` 被宿主 sandbox 禁用，使用应用内自定义弹窗/Toast。
- 修改文档后同步 `docs/开发文档/index.md` 与对应目录索引；禁止自动 git 提交；升版本前必须向用户确认。
