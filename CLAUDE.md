<!-- doc-kit:claude begin -->
@AGENTS.md

> 上面一行把 `AGENTS.md` 的规则引进本文件；这个块由 doc-kit 维护，安装后不再改动。下面是这个项目自己的补充内容。
<!-- doc-kit:claude end -->

# ffos_net-tools

本文件只放这个项目的补充内容。通用规则在 `AGENTS.md`，不要在这里重复。

## 构建与测试速查

- `make test`：`CGO_ENABLED=0 go test ./...`
- `make build`：`CGO_ENABLED=0 go build -trimpath -o bin/server ./server`
- `make fetch-tools`：下载并解包随包 ss/ethtool（amd64/arm64）到 `third_party/tools/v1/linux-{amd64,arm64}/`
- `make pack`：先 `make build`，再 `scripts/pack-app.sh . dist/com.ffos.net-tools.opkg`（需要 `python3`；未构建的占位 server 拒绝打包）
- `make clean`：删除 `bin/`、`dist/`
- 文档自检：`python3 tools/doc_kit/doc_lint.py`；符号校验：`python3 tools/doc_kit/doc_symbols.py`
- 跨架构：`make build-linux-{amd64,arm64}` / `make pack-linux-{amd64,arm64}`；`scripts/prepare-sysroot-arm64.sh` 准备 qemu 冒烟用的 arm64 sysroot（`.tmp/sysroot-arm64/`）
- 新任务编码前先走 `superpowers:brainstorming`

## 架构速览

`com.ffos.net-tools`（显示名「网络工具」）：当前仍是 ffos 独立应用模板骨架（Go 标准库后端 + 原生静态前端），业务功能待实现。

- 应用标识：`manifest.json` 的 `id` 为 `com.ffos.net-tools`、`name` 为 `网络工具`、`version` 为 `0.1.0`、`schemaVersion: 1`（`entry.type: iframe`，`service.command: ["bin/server"]`，`upstream.kind: unix`）；`go.mod` 模块 `example.com/ffos-net-tools`；`Makefile` 的 `APP_ID` 为 `com.ffos.net-tools`。
- `server/main.go`：`defaultPort`（18090）、`newHandler`（`/api/hello` 返回模拟身份头与路径，其余从 `ui/` 提供静态资源）、`main`（优先监听 `FFOS_APP_SOCKET` Unix socket，否则 `127.0.0.1:$FFOS_APP_PORT` / `defaultPort`）。
- `server/main_test.go`：`TestHelloHandler` 用 `httptest` 校验 `/api/hello` 200 与身份头。
- `ui/index.html`、`ui/app.js`：7 页签只读界面（概览/诊断/网口/ARP/路由/防火墙/端口-连接），API 相对路径 `api/...`，Host Bridge `v: 1`；数据页签切页/点「刷新」重拉接口，切离网口页清理详情面板，检索/筛选仅前端过滤，诊断结果手动执行。
- `scripts/pack-app.sh`：解析 `manifest.json`，只打包运行时白名单（`manifest.json`、`app-key.json` 可选、`ui/`、`icon.svg`、`bin/server`），拒绝占位脚本。
- 文档入口：`docs/开发文档/index.md`（概要设计、需求、详细设计、任务列表、测试记录等均为模板骨架）。

## 最容易违反的硬约束

- 服务只监听 `FFOS_APP_SOCKET` 或 `127.0.0.1:$FFOS_APP_PORT`，禁止绑定公网地址。
- 页面与接口位于 `/apps/<id>/` 子路径；前端资源与 API 请求必须使用相对路径（如 `./app.js`、`api/hello`），不能以 `/` 开头。
- 应用数据写入 `FFOS_APP_DATA_DIR`，配置写入 `FFOS_APP_CONFIG_DIR`，不要写入程序目录。
- 只依赖 ffos 公开应用契约，不引用 ffos 内部 Go 包；`go.mod` 仅标准库（第三方依赖须经用户确认并记录）。
- `bin/server` 未构建（仍是占位脚本）或缺少 `ui/index.html` 时 `make pack` 会拒绝打包；`pack-app.sh` 依赖 `python3`。
- 平台私钥绝不能提交到仓库或发给开发者；`app-key.json` 未预置，上传安装前需平台方签发。
- 界面弹窗交互 `alert/confirm/prompt` 被宿主 sandbox 禁用，使用应用内自定义弹窗/Toast。
- 修改文档后同步 `docs/开发文档/index.md` 与对应目录索引；禁止自动 git 提交；升版本前必须向用户确认。
