# 代码检查

每个源文件建一份检查文档，路径镜像代码路径：`docs/开发文档/代码检查/src/<镜像代码路径>.md`，从
`代码检查/src/_模板_代码检查.md` 复制后填写。本项目为 Go（`server/*.go`），一个模块（如 `server/collect.go` 及其关联的 `runtime.go`/`diagnose.go`/`main.go`）可写入同一份文档；下表规则按 Go 语言改写（模板原 C/C++ 规则中不适用 Go 的保留为提示）。

## 纪律

- 先别直接改代码，只把发现的问题记录到检查文档里。
- 一个问题一个问题讨论，逐项确认修复方案后再动手。
- 修改的地方要补充注释，说明意图、约束或原因。

## 规则清单

### G1 控制流完整性

- `if` / `else` 覆盖所有分支，确认没有遗漏的 `else`。
- `switch` 包含 `default` 分支。
- 循环的终止条件不会永远不满足（死循环），也不会提前过度退出。
- 递归函数有明确的终止条件与最大深度限制。

### G2 错误处理与返回值检查

- Go 的 `error` 返回值必须显式检查，不得用 `_ =` 静默吞掉关键路径错误；可忽略的错误（如 `os.Chmod` 后清理）需写明原因。
- 关键失败路径补充日志或返回包装错误（`fmt.Errorf("...：%w", err)`），记录失败原因与关键参数；被调用方已返回的错误不重复包装。
- 读写文件/执行命令失败要有降级或明确返回（`readFileString` 失败返回空串、`resolveTool` 回退 PATH、命令失败返回包装错误），不 panic；测试中可替换的函数（`runToolCmd`、`sysNetRoot`）必须在 `t.Cleanup`/`defer` 恢复。

### G3 资源配对与释放（文件、套接字、锁、连接）

- `context.WithTimeout` 必须 `defer cancel()`；`net.Listener`、`http.Response.Body`、`exec.Cmd` 管道等获取后必须关闭/释放。
- 错误返回路径同样要释放已获取的资源（如 `openListener` 中 `os.Chmod` 失败时先 `ln.Close()` 再返回错误）。
- 多资源获取后按逆序释放；不在函数内泄漏 goroutine（诊断命令用 `exec.CommandContext` 在超时/取消时结束子进程）。

### G4 并发与共享状态

- 共享数据的读写有锁（`sync.Mutex`/`sync.RWMutex`）或原子操作（`sync/atomic`）保护；当前服务按请求独立处理、无跨请求可变业务状态。
- 包级可替换变量仅限测试注入（`runToolCmd`、`sysNetRoot`、`diagnoseTimeout`），生产代码不得在请求路径修改它们；需要并发安全的常量用 `const`（如 `maxDiagnoseRawBytes`、`bundledBinDir`）。
- 临界区尽量短，不在其中调用外部命令或阻塞 I/O；`go test -race` 可在有 cgo 的环境作为额外检查（本机 `CGO_ENABLED=0` 未跑）。

### G5 逻辑清晰度、性能与过度设计

- 逻辑直奔主题，避免简单问题套用复杂设计；能用标准库完成的（如 `net.Dial` 直连替代外部命令）不引入第三方依赖。
- 避免循环内频繁分配、不必要的深拷贝（如 `collectInterfaces` 一次遍历完成解析）、热路径上重复执行外部命令（`ethtoolInfo` 每个网口一次而非每个字段一次）。
- 不用空转轮询代替阻塞等待；注释描述的意图与实际实现一致；外部命令输出长度受限（`maxDiagnoseRawBytes` 64 KiB）防止内存与页面膨胀。

### G6 入口参数检查

- HTTP 接口（`/api/diagnose`）与函数入口使用前校验参数：tool 白名单、target 合法主机名/IP（`hostRe`）、网口名（`ifaceRe` + 已存在网口）、端口 1..65535、DNS 为合法 IP、URL 为 http(s)。
- 切片/字符串长度边界检查（`parseIPAddrText`、`parseRouteText`、`describeMatches` 的索引越界保护）；超时、长度上限检查合法范围。
- 校验失败立即返回（`validateDiagnose` 返回 `errInvalidRequest` → 400 `INVALID_REQUEST`），不继续访问参数或执行命令；不重复校验上级已保证的参数。

### G7 注释完整性与时效性

- 函数、结构体（`Iface`/`ArpEntry`/`RouteEntry`/`PortEntry`/`ToolSpec`）、全局变量和重要字段按模板写中文注释（函数以 `// <函数名> <一句话用途>：` 开头）。
- 关键协议步骤、状态切换、资源获取/释放、边界判断（截断切分、UTF-8 边界、nil context）和异常返回路径补充注释。
- 注释与当前参数、返回值、控制流保持一致，及时删除过时或误导性注释（如注释里的 `/api/hello` 等模板残留）。

### G8 代码尽可能简洁

在保证可读性的前提下，用最少的语法元素表达相同的逻辑，避免不必要的分支、临时变量和冗余结构。

#### 条件表达式与分支

- Go 没有三元运算符：只有单条赋值/返回的短分支可用 `if` 语句；分支不能内联省略。
- 复杂条件优先用 `switch`（如 `parseRouteText` 的字段解析）代替长 `if-else if` 链。
- 布尔表达式不做冗余比较（`if ok` 而非 `if ok == true`）；错误判断用 `err != nil` 提前退出。

#### 花括号与缩进

- Go 强制花括号与 `gofmt` 风格：左花括号同行、所有执行体都带花括号、tab 缩进；不手写与 `gofmt` 冲突的格式。

#### 空循环体或循环控制

- 空循环体用注释说明意图；循环内用 `continue`/`break` 提前退出，减少嵌套（如 `collectRoutes`、`isExtraTableRoute`）。
- 遍历用 `for _, x := range xs`，需要索引时显式命名（`for i := 0; i+1 < len(f); i++`）。

#### 减少临时变量

- 避免仅用于传递中间结果的临时变量；中间结果被多次引用或表达式超过三层嵌套时保留临时变量。

#### 合并声明与初始化

- 变量声明时尽量同时初始化（`ln, err := net.Listen(...)`），无法在声明时确定值时再分开赋值。

#### 简化布尔表达式

- 不对布尔值做冗余比较；不用一层 `if` 包裹布尔值本身。

#### 减少嵌套层级

- 优先用 `return`、`continue`、`break` 提前退出；保持代码平铺。

#### 宏与辅助函数

- Go 无宏/preprocessor：简单或高频使用的逻辑抽成小函数（`ifaceSourceAddr`、`cutUTF8`、`isExtraTableRoute`）；常量用 `const`，仅测试可覆盖的用 `var` 并注释。

## 需要进行复检

完成一轮检查或修复后，如果出现新的问题，需要进行下一轮复检，直到没有新的问题出现。
修改涉及公共接口、并发、资源管理或错误处理时，也要触发复检。

## 检查结果

检查文档存放在 `docs/开发文档/代码检查/src/`，按原来的代码路径和名称存放。本表只做索引：每行给出一句话结论，
逐项的现象、根因、修法与验证记录见对应模块文档。

| 日期 | 模块 | 文档 | 回归测试 | 状态 |
| --- | --- | --- | --- | --- |
| 2026-12-31 | server/collect.go | [collect.go.md](src/server/collect.go.md) | `go test ./server`、`go vet ./server`、`gofmt -l server` 通过 | 已完成（无遗留） |

行写法示例（把尖括号内容换成实际值）：

```markdown
| <YYYY-MM-DD> | <模块名> | [<模块文档>](src/<镜像代码路径>.md) | <回归命令与结果> | <状态与一句话结论> |
```

## 复检记录

| 日期 | 模块 | 文档 | 回归命令与结果 | 说明 |
| --- | --- | --- | --- | --- |
| 2026-12-31 | server/前端 | [collect.go.md](src/server/collect.go.md) | `make test`、`go vet`、`gofmt`、`doc_lint` 0/0、`doc_symbols` 48 PASS | 评审批次修复后复检，详见该文档「修复轮复检」；无遗留 |
