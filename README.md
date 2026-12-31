# ffos_net-tools（网络工具）

`com.ffos.net-tools`（显示名「网络工具」）是 ffos 的只读网络查看与诊断应用：Go 标准库 HTTP 服务（`server/`）+ 原生静态前端（`ui/`）+ 随包 `ss`/`ethtool` 运行时。在 ffos 桌面打开 `/apps/com.ffos.net-tools/`，提供 7 个页签：

- **概览**：默认出口网口/网关、网口 UP 数、ARP/路由/防火墙/端口计数、网口概览与网络概况。
- **诊断**：工具下拉 + 动态表单，执行 9 种连通性诊断（`ping`、`arping`、`mtr`、`tracepath`、`traceroute`、TCP 端口探测、`nc`、`dig`、`curl`），支持指定网口/源地址。
- **网口**：状态、链路、MTU、速率、双工、自协商、驱动、MAC、IP、收/发流量、错误/丢弃；点网口名看详情（网口类型 `/sys/class/net/<if>/type`、链路变化次数、收发包/字节、冲突、虚拟设备等）。
- **ARP**：邻居表（`ip -j -s neigh`，回退 `arp -n`）+ 9 种状态中文说明与分布。
- **路由**：路由表（IPv4/IPv6）、策略路由规则（`ip rule`）、其他路由表条目与字段说明。
- **防火墙**：`iptables -S` 解析，每条规则有中文功能说明，支持链/动作筛选。
- **端口/连接**：`ss -tunapieom --cgroup` 的 TCP/UDP 监听与连接、Recv-Q/Send-Q、skmem 缓冲区与丢弃、进程信息、CGroup（截断悬停）。

只做**查看和诊断**，不修改网络配置。`manifest.json` 为 `schemaVersion: 2` + `permissions: ["root"]`（读取 iptables 与端口进程信息需要 root）。`app-key.json` 已由平台方签发并随包打入包根。

## 目录结构

```text
.
├─ go.mod                        # 独立 Go module（仅标准库）
├─ manifest.json                 # 应用清单 schemaVersion 2 + permissions ["root"]
├─ icon.svg                      # 桌面图标
├─ ui/                           # 前端：index.html（样式）+ app.js（7 页签，API 相对路径）
├─ server/                       # Go 服务
│  ├─ main.go                    # 路由、错误信封、Unix socket 0600 / 127.0.0.1:$FFOS_APP_PORT
│  ├─ collect.go                 # 网口/ARP/路由/iptables（含中文说明）/端口采集
│  ├─ diagnose.go                # 9 工具白名单、参数校验、argv 构造、超时、tcping
│  ├─ runtime.go                 # 随包 bin/{ss,ethtool} 定位与回退、LD_LIBRARY_PATH
│  └─ *_test.go                  # 解析/回退/白名单/argv/超时/描述 单元测试
├─ scripts/
│  ├─ fetch-tools.sh             # 获取随包 ss/ethtool（amd64/arm64）与依赖闭包
│  ├─ pack-app.sh                # 打包 .opkg（白名单含 bin/ss、bin/ethtool、lib/）
│  ├─ pack-arch.sh               # 跨架构暂存打包，不覆盖本机构建
│  ├─ prepare-sysroot-arm64.sh   # 准备 qemu-aarch64 冒烟用 sysroot（.tmp/）
│  └─ ui_check.js                # 前端零依赖 DOM 桩自检（make test 在有 node 时调用）
├─ Makefile                      # fetch-tools/build/test/pack/clean + 跨架构目标
├─ third_party/tools/...         # 随包运行时来源（fetch-tools 解包，不入库/不入包）
├─ lib/、bin/、dist/、build/     # 构建产物（不入库）
└─ docs/开发文档/                # doc-kit 文档（需求/设计/用例/计划/检查/测试记录）
```

## 构建与测试

```bash
make fetch-tools   # 下载解包随包 ss/ethtool（amd64/arm64）到 third_party/tools/v1/linux-<arch>/
make test          # CGO_ENABLED=0 go test ./...（45 个 Go 测试函数：解析/回退/白名单/argv/超时/截断/工具判定/进程组/API 等）+ node scripts/ui_check.js（有 node 时，92 条断言）
make build         # 生成 bin/server 并复制随包 bin/{ss,ethtool}、lib/
make pack          # 先 build，再打包 dist/com.ffos.net-tools.opkg
make clean         # 删除 bin、dist、lib、third_party、.tmp

make build-linux-amd64 / build-linux-arm64   # 隔离目录 build/linux-<arch>/ 交叉构建
make pack-linux-amd64  / pack-linux-arm64    # 生成 dist/com.ffos.net-tools-linux-<arch>.opkg
```

- 随包 `ss`（iproute2）与 `ethtool` 来自 Ubuntu noble 的 `iproute2`/`ethtool` deb，依赖按 NEEDED 闭包复制、排除系统基础库（libc/libm/libstdc++/libgcc_s/libresolv）；`ss` 最高要求 `GLIBC_2.38`、`ethtool` 要求 `GLIBC_2.34`（板端 glibc 需不低于此）。`scripts/fetch-tools.sh` 默认走 HTTPS 镜像（USTC）并用 Ubuntu archive keyring 校验 apt 仓库签名（`TOOLS_MIRROR`/`TOOLS_KEYRING` 可覆盖；不再关闭签名校验）。
- 本机直接运行服务：`FFOS_APP_PORT=18090 ./bin/server`（前端 `http://127.0.0.1:18090/`）；正式以 root 运行。
- **须在应用根目录（`bin/server`、`ui/`、`lib/` 所在目录）执行**：服务按相对工作目录加载 `ui/`、随包 `bin/{ss,ethtool}` 与 `lib/`，在其它目录启动会 404 或找不到随包工具。
- arm64 本机冒烟：`scripts/prepare-sysroot-arm64.sh` 生成 `.tmp/sysroot-arm64/rootfs/`，再 `qemu-aarch64-static -L .tmp/sysroot-arm64/rootfs -E LD_LIBRARY_PATH=build/linux-arm64/lib build/linux-arm64/bin/ss -h`（`bin/server` 为静态二进制可直接 qemu 运行；用户态验证不能替代上板）。
- 文档自检：`python3 tools/doc_kit/doc_lint.py`；符号校验：`python3 tools/doc_kit/doc_symbols.py`。
- 测试数量口径：Go 测试函数 45 个（`server/*_test.go`）；TC-NET 用例 17 条（`TC-NET-001～017`，见 `docs/开发文档/详细设计/测试设计/用例/net-tools.md`）；前端自检断言 92 条。

## 接口

全部路径相对应用根（前端用 `api/...`），错误信封 `{"error":{"code","message"}}`：

| 方法/路径 | 说明 |
| --- | --- |
| `GET /api/health` | 健康状态、euid、工具可用性 |
| `GET /api/overview` | 概览统计（默认出口/网关、各模块计数、网口列表） |
| `GET /api/interfaces` | 网口列表（含 sysfs/ethtool 扩展字段） |
| `GET /api/arp` | ARP/邻居表（含状态、时间戳、计数、router、来源） |
| `GET /api/routes` | 路由表 + `rules`（ip rule）+ `extraTables` |
| `GET /api/firewall` | iptables 链/规则/动作 + 中文 `description`（非 root 返回 `PERMISSION_DENIED`） |
| `GET /api/ports` | TCP/UDP 监听与连接（skmem/uid/cgroup/timer/tcpInfo/process） |
| `GET /api/diagnose?tool=&target=&iface=&port=&dns=&url=` | 9 种诊断工具；参数校验失败返回 400 `INVALID_REQUEST`；工具缺失/超时给明确说明 |

诊断工具白名单：`ping`、`arping`、`mtr`、`tracepath`、`traceroute`、`tcping`、`nc`、`dig`、`curl`。网口参数：`ping/arping/mtr -I <iface>`、`traceroute -i <iface>`、`nc -s <网口源地址>`、`dig -b <网口源地址>`（`-b` 只接受源地址，由所选网口 IPv4 解析得到）、`curl --interface <iface>`、`tcping` 绑定网口源地址；命令用 `exec.CommandContext` 直传 argv（不走 shell）。诊断结果 `raw` 超过 64 KiB 时截断并保留首尾（带截断标记），ping 结构化 `raw` 同样受限。

## 本地调试（ffos-app dev）

> 以下 `ffos-app dev` / `validate` 段落按 ffos 平台契约整理，**未经本机 `ffos-app` 实测**（本机未安装该 CLI）。

```bash
ffos-app dev . --listen 127.0.0.1:18090
# 浏览器访问 http://127.0.0.1:18090/apps/com.ffos.net-tools/
```

`dev` 会：

1. 校验应用目录；
2. 启动 `bin/server`，注入 `FFOS_APP_ID`、`FFOS_APP_DATA_DIR`（默认 `.ffos-dev/data`）、
   `FFOS_APP_CONFIG_DIR`（默认 `.ffos-dev/config`）、`FFOS_APP_SOCKET`（默认 `.ffos-dev/run/app.sock`），
   或 TCP 模式下注入 `FFOS_APP_PORT`；
3. 把 `/apps/<id>/*` 代理到上游（剥离前缀、保留 query），清洗客户端 `Cookie`/`X-Ffos-*`/`X-Forwarded-*`/`Forwarded`，
   注入模拟身份头 `X-Ffos-User-Id`、`X-Ffos-User`、`X-Ffos-Role`、`X-Ffos-App-Id` 与 `X-Forwarded-Prefix`；
4. 支持 HTTP 与 WebSocket；上游不可用返回 502 JSON 错误信封；Ctrl-C 退出并清理子进程与运行目录。

`ffos-app dev` 不做登录/CSRF 校验，仅限本机开发调试，不能用于生产。

## 打包与安装

```bash
make pack
# 实际执行：scripts/pack-app.sh . dist/com.ffos.net-tools.opkg
# 自定义白名单（含 bin/ss、bin/ethtool、lib/），与 `ffos-app pack` 不等价，请勿互换
ffos-app validate .   # 未经本机 ffos-app 实测（CLI 未安装）
```

- `.opkg` 运行时白名单：`manifest.json`、`icon.svg`、`ui/`、`bin/server`、`bin/ss`、`bin/ethtool`、`lib/`，以及存在时的 `app-key.json`（本工程已签发）；源码 `server/`、文档、脚本与 README 不进入包。
- 跨架构包：`dist/com.ffos.net-tools-linux-amd64.opkg`、`dist/com.ffos.net-tools-linux-arm64.opkg`；包内 `bin/server` 为对应架构静态二进制，`bin/{ss,ethtool}` 为对应架构动态二进制并随包 `lib/`。
- `app-key.json` 现状：已由平台方按 `manifest.id + name + permissions` 签发（root 权限），被 `.gitignore` 忽略、不入库；打包时存在则打入包根。缺失 `app-key.json` 时 `make pack` 仍可完成（开发期），但上传安装会被拒（`APP_KEY_INVALID`）；`ffos-app validate` 的对应行为未经本机实测；平台私钥不得入库。

## 对接约定

- 服务应用只监听 `FFOS_APP_SOCKET`（Unix socket，权限 0600）或 `127.0.0.1:$FFOS_APP_PORT`，不要绑定公网地址。
- 工作目录是应用安装目录；读取前端文件请使用相对路径（如 `./ui/index.html`）。
- 页面与接口位于 `/apps/<id>/` 子路径下，前端资源与 API 请求必须使用相对路径（如 `api/interfaces`、`./app.js`）。
- Host Bridge 消息（postMessage，`v: 1`，appId `com.ffos.net-tools`）：`ffos:context`（应用 → 桌面，请求上下文）。
- 应用数据写入 `FFOS_APP_DATA_DIR`，配置写入 `FFOS_APP_CONFIG_DIR`，不要写入程序目录。
- 界面禁用 `alert/confirm/prompt`（宿主 sandbox 不支持）；数据页签切页/点「刷新」重拉接口，检索/筛选仅前端过滤，诊断结果手动执行。

## 常见错误

| 现象 | 处理 |
| --- | --- |
| `validate` 报 `ui/index.html` 缺失 | 静态应用必须有 `ui/index.html` |
| `validate` 报 `service.command[0]` 不可执行 | 先执行 `make fetch-tools && make build`，并保持 `bin/server` 可执行权限 |
| `make build` 报缺少 `third_party/tools/.../bin/{ss,ethtool}` | 先执行 `make fetch-tools`（需要网络与 Ubuntu archive keyring，可用 `TOOLS_MIRROR`/`TOOLS_KEYRING` 换源/指定 keyring；默认 HTTPS + 签名校验） |
| `fetch-tools`/`prepare-sysroot-arm64.sh` 报未找到 Ubuntu archive keyring | 安装 `ubuntu-keyring` 或用 `TOOLS_KEYRING`/`SYSROOT_KEYRING` 指向 `ubuntu-archive-keyring.gpg` |
| `pack` 报未构建占位脚本/缺少随包工具 | 先执行 `make fetch-tools && make build` |
| `pack` 报 iframe 应用缺少 `ui/index.html` | 确认 `ui/index.html` 存在（静态应用与 `entry.type=iframe` 应用都必须有前端入口） |
| `/api/firewall` 返回 `PERMISSION_DENIED` | 读取 iptables 规则需要 root；确认服务以 root 运行（`manifest.json` 已申请 root） |
| `/api/ports` 进程信息为空 | 非 root 降级或随包 `ss` 缺失；以 root 运行并确认 `bin/ss` 与 `lib/` 正常 |
| 诊断显示「工具未安装」 | 该工具不在板端默认集合（仅 ip/arp/iptables/ping）；需随包提供或改用其它工具（`ss`/`ethtool` 已随包） |
| 安装返回 403 `APP_KEY_INVALID` | 应用到平台方申请并签发 `app-key.json`，放到工程根后重新打包；确认 `appId/appName` 与 manifest 一致 |
| 安装返回 403 `APP_KEY_UNCONFIGURED` | ffos 未配置 `app_public_key`，让平台管理员用 `ffos-app keygen` 生成并写入配置后重启 |
| 页面样式/脚本/接口 404 | 使用相对路径（`./app.js`、`api/interfaces`），不要以 `/` 开头 |
| 上游 502 | 检查 `bin/server` 是否构建成功、日志是否有监听失败 |
| arm64 包在板端报 `GLIBC_2.38` 缺失 | 板端 glibc 低于随包 `ss` 的要求；改用匹配板端 libc 的构建或确认板端版本 |
