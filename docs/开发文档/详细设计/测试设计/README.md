# ffos_net-tools 测试设计

更新日期：2026-12-31

## 分层与目录

测试分三层，各自有固定目录：

- 单元测试：`server/*_test.go`，按模块拆分，白盒验证函数级行为：
  - `server/collect_test.go`：采集解析与回退（`ip -j` JSON、`ip -o` 文本回退、`arp -n` 回退、`iptables -S`/`describeRule`、`ss` 解析、`ping` 汇总行解析等）；
  - `server/diagnose_test.go`：诊断参数校验、argv 构造（含 dig `-b`）、源地址解析、超时、工具缺失、输出截断；
  - `server/main_test.go`：`/api/*` 路由与错误信封（用 `runToolCmd` 桩，不依赖本机真实网络工具）、`/api/health` 与静态资源、Unix socket 0600 / 回环 TCP 监听；
  - `server/runtime_test.go`：随包工具定位与 PATH 回退。
- 前端自检：`scripts/ui_check.js`（零依赖 Node DOM 桩），在 `make test` 有 `node` 时自动执行；真实浏览器点击为**手工检查**项（未入库浏览器自动化）。
- 集成/上板测试：**手工执行**，无独立目录。本机以 `make build` + root/非 root 启动 `./bin/server` 后 curl 冒烟；arm64 以 `scripts/prepare-sysroot-arm64.sh` + `qemu-aarch64-static` 冒烟；真实 ffos 板端安装验证为后续收口项（执行记录见 `docs/开发文档/测试记录/`）。

## 编写顺序

先写单元测试锁定函数行为，再补集成测试覆盖模块协作，最后按风险排定上板测试；每层先写失败用例，再写实现。

## 模块索引

用例文档按模块一份，放在 `用例/<模块>.md`；表格里的「用例文档」列填这个路径。

| 模块 | 用例文档 | 状态 |
| --- | --- | --- |
| net-tools | [用例/net-tools.md](用例/net-tools.md) | 已执行（17 条用例中 15 通过、2 部分通过；详见测试记录） |

新增模块时按下面的写法补一行：

```text
| <模块名> | <用例文档路径> | <状态> |
```

## 通过准则

- 单元测试：`CGO_ENABLED=0 go test ./server` 全部 PASS（当前 45 个 Go 测试函数）；`go vet ./...` 无输出；`gofmt -l server` 无输出。
- 前端自检：`node scripts/ui_check.js` 全部断言通过（当前 92 条）。
- 文档：`python3 tools/doc_kit/doc_lint.py` 0 error / 0 warning；`python3 tools/doc_kit/doc_symbols.py` 全部 PASS / 0 FAIL / 0 SKIP。
- 集成/上板：按用例文档预期判断；出现失败时先确认是否为环境预期（如本机无外网 DNS 导致 dig/curl 超时、非 root 时 firewall 返回 `PERMISSION_DENIED`）。

## 执行入口

统一入口为 `make test`：执行 `CGO_ENABLED=0 go test ./server`，并在有 `node` 时执行 `node scripts/ui_check.js`（无 node 时跳过并提示）。单独执行某层：`CGO_ENABLED=0 go test -v ./server -run TestName`、`node scripts/ui_check.js`、`go vet ./...`、`python3 tools/doc_kit/doc_lint.py`、`python3 tools/doc_kit/doc_symbols.py`。执行结果记录到 `docs/开发文档/测试记录/`（测试日志、用例执行记录、测试报告）。
