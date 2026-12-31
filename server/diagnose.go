package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// diagnoseTimeout 是诊断命令默认超时时间（包级变量，仅单测可覆盖，无环境变量/配置入口）。
var diagnoseTimeout = 10 * time.Second

// maxDiagnoseRawBytes 是诊断结果 raw 字段的最大字节数，超出时截断为首尾两段（保留尾部统计行）。
const maxDiagnoseRawBytes = 64 * 1024

// ToolSpec 是诊断工具元数据（服务端白名单来源，与前端工具下拉对应）。
// Fields 取值为 target/iface/port/dns/url；其中 iface 对 ping/arping/mtr/traceroute/curl
// 直接作为网口名传给命令，对 nc/dig/tcping 则先由 ifaceSourceAddr 解析为网口 IPv4 源地址再绑定。
type ToolSpec struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Desc     string   `json:"desc"`
	IfaceCap string   `json:"ifaceSupport"`
	Fields   []string `json:"fields"` // target/iface/port/dns/url
}

// diagnoseTools 是允许执行的诊断工具白名单。
var diagnoseTools = []ToolSpec{
	{ID: "ping", Name: "Ping", Desc: "ICMP 连通性测试；可指定网口或源地址", IfaceCap: "支持指定网口", Fields: []string{"target", "iface"}},
	{ID: "arping", Name: "ARPING", Desc: "二层 ARP 级别探测目标是否在同一链路存活", IfaceCap: "支持指定网口", Fields: []string{"target", "iface"}},
	{ID: "mtr", Name: "MTR", Desc: "逐跳路由与丢包统计（报告模式）", IfaceCap: "支持指定网口", Fields: []string{"target", "iface"}},
	{ID: "tracepath", Name: "Tracepath", Desc: "逐跳路径探测（不依赖 raw socket）", IfaceCap: "不支持指定网口", Fields: []string{"target"}},
	{ID: "traceroute", Name: "Traceroute", Desc: "逐跳路径探测（基于 UDP/ICMP，需 root）", IfaceCap: "支持指定网口", Fields: []string{"target", "iface"}},
	{ID: "tcping", Name: "TCP 端口探测", Desc: "TCP 连接测试（Go 标准库直连，可绑定网口源地址）", IfaceCap: "可绑定指定网口", Fields: []string{"target", "port", "iface"}},
	{ID: "nc", Name: "nc（netcat）", Desc: "TCP/UDP 端口连通测试", IfaceCap: "可指定源地址（网口）", Fields: []string{"target", "port", "iface"}},
	{ID: "dig", Name: "dig", Desc: "DNS 解析测试（可指定 DNS 服务器与网口源地址）", IfaceCap: "可指定源地址（网口）", Fields: []string{"target", "dns", "iface"}},
	{ID: "curl", Name: "curl", Desc: "HTTP(S) 访问测试（可指定网口/连接超时）", IfaceCap: "支持指定网口", Fields: []string{"url", "iface"}},
}

// toolByName 按 id 查找白名单工具。
func toolByName(id string) (ToolSpec, bool) {
	for _, t := range diagnoseTools {
		if t.ID == id {
			return t, true
		}
	}
	return ToolSpec{}, false
}

// DiagnoseRequest 是一次诊断请求的已校验参数。
type DiagnoseRequest struct {
	Tool   string
	Target string
	Iface  string
	Port   string
	DNS    string
	URL    string
}

// DiagnoseResult 是诊断结果（通用字段 + 各工具专用字段）。
type DiagnoseResult struct {
	Tool      string      `json:"tool"`
	OK        bool        `json:"ok"`
	Summary   string      `json:"summary"`
	Raw       string      `json:"raw"`
	Error     string      `json:"error,omitempty"`
	LatencyMs string      `json:"latencyMs,omitempty"`
	Ping      *PingResult `json:"ping,omitempty"`
	TCP       *TCPResult  `json:"tcp,omitempty"`
}

// PingResult 是 ping 工具的结构化结果。
type PingResult struct {
	Reachable bool   `json:"reachable"`
	LatencyMs string `json:"latencyMs"`
	Sent      int    `json:"sent"`
	Received  int    `json:"received"`
	Loss      string `json:"loss"`
	Raw       string `json:"raw"`
	Error     string `json:"error,omitempty"`
}

// TCPResult 是 tcping 工具的结构化结果。
type TCPResult struct {
	Reachable bool   `json:"reachable"`
	LatencyMs string `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

// errInvalidRequest 表示诊断参数非法（对应 HTTP 400 INVALID_REQUEST）。
var errInvalidRequest = errors.New("invalid request")

// hostRe 校验主机名（不含冒号、空格与 shell 注入字符，长度有限；首字符须字母数字，排除 - 开头参数注入）。
var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,252}[A-Za-z0-9])?$`)

// portRe 校验端口为纯数字（1~5 位）；拒绝前导 + / - 与其它非数字字符（Atoi 会接受 "+22"）。
var portRe = regexp.MustCompile(`^[0-9]{1,5}$`)

// ifaceRe 校验网口名合法（Linux ifname 不超过 15 字符，允许字母数字与 . _ -）。
var ifaceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,14}$`)

// urlRe 校验 URL 为 http/https。
var urlRe = regexp.MustCompile(`^https?://[^\s"'<>]+$`)

// validTarget 校验诊断目标：合法 IP 字面量（含 IPv4/IPv6；IPv6 允许用 %<网口> 指定作用域，作用域须符合网口名规则）
// 或符合 hostRe 的主机名。IPv6 字面量若按主机名规则校验会因含 ":" 被拒，因此优先用 netip 解析。
func validTarget(target string) bool {
	if target == "" {
		return false
	}
	if addr, err := netip.ParseAddr(target); err == nil {
		if zone := addr.Zone(); zone != "" {
			// 作用域（如 fe80::1%eth0）只对 IPv6 有意义，且限制为网口名字符，避免把任意串拼进 argv。
			return strings.Contains(target, ":") && ifaceRe.MatchString(zone)
		}
		return true
	}
	return hostRe.MatchString(target)
}

// validateDiagnose 校验诊断请求参数：tool 白名单、目标/端口/网口/DNS/URL。
func validateDiagnose(q map[string][]string, knownIfaces map[string]bool) (DiagnoseRequest, error) {
	get := func(k string) string {
		if v, ok := q[k]; ok && len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	req := DiagnoseRequest{Tool: get("tool"), Target: get("target"), Iface: get("iface"), Port: get("port"), DNS: get("dns"), URL: get("url")}
	spec, ok := toolByName(req.Tool)
	if !ok {
		return req, fmt.Errorf("%w：不支持的工具 %q", errInvalidRequest, req.Tool)
	}
	has := func(f string) bool {
		for _, x := range spec.Fields {
			if x == f {
				return true
			}
		}
		return false
	}
	if has("target") {
		if req.Target == "" {
			return req, fmt.Errorf("%w：缺少目标", errInvalidRequest)
		}
		if !validTarget(req.Target) {
			return req, fmt.Errorf("%w：目标非法 %q", errInvalidRequest, req.Target)
		}
	}
	if has("url") {
		if req.URL == "" {
			return req, fmt.Errorf("%w：缺少 URL", errInvalidRequest)
		}
		if !urlRe.MatchString(req.URL) {
			return req, fmt.Errorf("%w：URL 非法 %q", errInvalidRequest, req.URL)
		}
	}
	if has("port") {
		if !portRe.MatchString(req.Port) {
			return req, fmt.Errorf("%w：端口非法 %q", errInvalidRequest, req.Port)
		}
		n, err := strconv.Atoi(req.Port)
		if err != nil || n < 1 || n > 65535 {
			return req, fmt.Errorf("%w：端口非法 %q", errInvalidRequest, req.Port)
		}
		// 归一化为十进制规范形式（如 "022" -> "22"），避免原样拼入 argv 的歧义。
		req.Port = strconv.Itoa(n)
	}
	if has("iface") && req.Iface != "" {
		if !ifaceRe.MatchString(req.Iface) {
			return req, fmt.Errorf("%w：网口名非法 %q", errInvalidRequest, req.Iface)
		}
		if knownIfaces != nil && !knownIfaces[req.Iface] {
			return req, fmt.Errorf("%w：网口不存在 %q", errInvalidRequest, req.Iface)
		}
	}
	if has("dns") && req.DNS != "" && net.ParseIP(req.DNS) == nil {
		return req, fmt.Errorf("%w：DNS 服务器非法 %q", errInvalidRequest, req.DNS)
	}
	return req, nil
}

// buildToolArgs 构造外部诊断命令的 argv（不走 shell，参数逐项传递，防止注入）。
// 返回命令名与参数列表；tcping 不走外部命令（直接返回空并由调用方处理）。
func buildToolArgs(req DiagnoseRequest) (string, []string, error) {
	switch req.Tool {
	case "ping":
		args := []string{"-c", "2", "-W", "1"}
		if req.Iface != "" {
			args = append(args, "-I", req.Iface)
		}
		return "ping", append(args, req.Target), nil
	case "arping":
		args := []string{"-c", "2", "-w", "2"}
		if req.Iface != "" {
			args = append(args, "-I", req.Iface)
		}
		return "arping", append(args, req.Target), nil
	case "mtr":
		args := []string{"-r", "-n", "-c", "2"}
		if req.Iface != "" {
			args = append(args, "-I", req.Iface)
		}
		return "mtr", append(args, req.Target), nil
	case "tracepath":
		return "tracepath", []string{"-n", "-m", "3", req.Target}, nil
	case "traceroute":
		args := []string{"-n", "-m", "20"}
		if req.Iface != "" {
			args = append(args, "-i", req.Iface)
		}
		return "traceroute", append(args, req.Target), nil
	case "nc":
		args := []string{"-v", "-w", "2"}
		if req.Iface != "" {
			if src := ifaceSourceAddr(req.Iface); src != "" {
				args = append(args, "-s", src)
			}
		}
		return "nc", append(args, req.Target, req.Port), nil
	case "dig":
		// 使用 +noall +comments +answer：保留查询状态行（status: NOERROR/NXDOMAIN/...）与 ANSWER SECTION，
		// 以便区分「NXDOMAIN（域名不存在）」与「NOERROR 但无记录（0 条结果）」。
		args := []string{"+noall", "+comments", "+answer"}
		if req.Iface != "" {
			// dig 的 -b 只接受源地址，因此把所选网口解析为 IPv4 地址；解析不到时与 nc/tcping 一致不附加该参数。
			if src := ifaceSourceAddr(req.Iface); src != "" {
				args = append(args, "-b", src)
			}
		}
		if req.DNS != "" {
			args = append(args, "@"+req.DNS)
		}
		args = append(args, req.Target)
		return "dig", args, nil
	case "curl":
		// -f 让 4xx/5xx 返回非 0 退出码（配合状态码判定双保险），仍用 -w 输出状态码供解析。
		args := []string{"-sS", "-f", "-m", "3", "-o", "/dev/null", "-w", "HTTP %{http_code} connect=%{time_connect}s total=%{time_total}s"}
		if req.Iface != "" {
			args = append(args, "--interface", req.Iface)
		}
		return "curl", append(args, req.URL), nil
	case "tcping":
		return "", nil, nil
	}
	return "", nil, fmt.Errorf("%w：不支持的工具 %q", errInvalidRequest, req.Tool)
}

// ifaceSourceAddr 取指定网口的 IPv4 地址（用于 nc -s、dig -b 与 tcping 源地址绑定），取不到返回空。
func ifaceSourceAddr(iface string) string {
	ifaces, _, err := collectInterfaces()
	if err != nil {
		return ""
	}
	for _, i := range ifaces {
		if i.Name != iface {
			continue
		}
		for _, a := range i.Addresses {
			if strings.Contains(a, ".") {
				if idx := strings.Index(a, "/"); idx > 0 {
					return a[:idx]
				}
				return a
			}
		}
	}
	return ""
}

// runDiagnose 执行已校验的诊断请求：白名单工具构造 argv、超时 10s、解析输出为统一结果。
// raw 输出超过 maxDiagnoseRawBytes 时截断并保留首尾；工具未安装/超时通过 ok=false + error/summary 文本返回。
// ctx 为上游请求上下文（可为 nil，等价于 Background）；其取消会终止诊断子进程并返回 ok=false + error「已取消」。
func runDiagnose(ctx context.Context, req DiagnoseRequest) DiagnoseResult {
	if ctx == nil {
		ctx = context.Background()
	}
	res := DiagnoseResult{Tool: req.Tool}
	switch req.Tool {
	case "tcping":
		tcp := doTCPBind(ctx, req.Target, req.Port, req.Iface)
		res.TCP = tcp
		res.OK = tcp.Reachable
		if tcp.Reachable {
			res.Summary = "端口可连接"
			res.LatencyMs = tcp.LatencyMs
		} else {
			res.Summary = "端口不可连接"
			res.Error = tcp.Error
		}
		return res
	}
	name, args, err := buildToolArgs(req)
	if err != nil {
		res.Error = err.Error()
		res.Summary = err.Error()
		return res
	}
	if !toolAvailable(name) {
		res.OK = false
		res.Error = "工具未安装：" + name
		res.Summary = name + " 未安装，无法执行（板端需随包提供或改用其它工具）"
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, diagnoseTimeout)
	defer cancel()
	out, errOut, err := runToolCmd(ctx, name, args...)
	raw := strings.TrimSpace(out + errOut)
	res.Raw = truncateOutput(raw, maxDiagnoseRawBytes)
	if ctx.Err() == context.DeadlineExceeded {
		res.Error = "超时"
		res.Summary = "执行超时（" + diagnoseTimeout.String() + "）"
		return res
	}
	if ctx.Err() == context.Canceled {
		// 请求方已断开/取消：子进程已被 Context 终止，不再做输出判定。
		res.Error = "已取消"
		res.Summary = "诊断被取消（请求已断开）"
		return res
	}
	switch req.Tool {
	case "ping":
		pr := parsePingOutput(out)
		// ping 结构化结果里的 raw 同样受长度上限约束（解析仍基于完整 out，避免截断统计行）。
		pr.Raw = truncateOutput(pr.Raw, maxDiagnoseRawBytes)
		res.Ping = pr
		res.OK = pr.Reachable
		if res.OK {
			res.Summary = "ping 可达"
			res.LatencyMs = pr.LatencyMs
		} else {
			res.Summary = "ping 不可达（" + pr.Loss + "% 丢包）"
			if pr.Error == "" {
				pr.Error = strings.TrimSpace(errOut)
			}
		}
	case "arping":
		// 解析各版本 arping 的「收到响应数」：iputils "Received 1 response"、
		// busybox "1 packets received" / "Received 1 replies" 等；只认 N>0 才算有 ARP 响应。
		recv, parsed := parseArpingReceived(out + "\n" + errOut)
		res.OK = parsed && recv > 0
		if res.OK {
			res.Summary = "ARP 响应正常（收到 " + strconv.Itoa(recv) + " 个响应）"
		} else if strings.Contains(out+errOut, "not ARPable") || strings.Contains(out+errOut, "Not ARPable") {
			// 如对回环口 arping：命令本身不可用，给出明确原因而非笼统「无响应」。
			res.Summary = "网口不支持 ARP（Interface is not ARPable）"
		} else {
			res.Summary = "无 ARP 响应"
		}
	case "mtr":
		// 报告模式：末跳到达目标（末跳主机列为目标 IP/主机名且丢包未 100%）才算通；
		// 仅有 Loss% 表头但目标不可达（末跳 ??? 或 100% 丢包）判失败。
		reached, lastLoss := parseMtrReport(out, req.Target)
		res.OK = err == nil && reached
		if res.OK {
			res.Summary = "MTR 报告已生成（末跳到达目标）"
		} else if err == nil && strings.Contains(out, "Loss%") {
			res.Summary = "目标不可达（末跳丢包 " + lastLoss + "）"
		} else {
			res.Summary = "MTR 执行失败"
		}
	case "tracepath", "traceroute":
		// 只有输出中明确出现 reached（tracepath）或目标地址/主机名出现在跳点行（traceroute），才判路径到达。
		reached := parseTraceReached(req.Tool, out, req.Target)
		res.OK = err == nil && reached
		if res.OK {
			res.Summary = "路径到达目标"
		} else if err == nil && strings.TrimSpace(out) != "" {
			res.Summary = "路径探测未到达目标"
		} else {
			res.Summary = "路径探测失败"
		}
	case "nc":
		// nc 成功：退出码为 0 且输出/错误输出含成功文案（不同版本：succeeded / Connected / open）。
		// 失败时即便文本出现 "Connected" 等子串，也因退出码非 0 判否。
		text := out + "\n" + errOut
		ok := err == nil && (strings.Contains(strings.ToLower(text), "succeeded") ||
			strings.Contains(strings.ToLower(text), "connected") ||
			strings.Contains(strings.ToLower(text), "open"))
		res.OK = ok
		if ok {
			res.Summary = "端口可连接"
		} else {
			res.Summary = "端口不可连接"
		}
	case "dig":
		// dig 查询状态：必须成功拿到响应且 status 非 NXDOMAIN/SERVFAIL/REFUSED 等错误。
		// 这里同时保留 +short 的地址列表与 +noall +comments +answer 的状态行（见 buildToolArgs），
		// 以便区分「NOERROR 但无记录」与「NXDOMAIN」。
		status, hasStatus := parseDigStatus(out)
		n := countDigAnswers(out)
		res.OK = err == nil && hasStatus && status == "NOERROR"
		if res.OK {
			res.Summary = "DNS 解析成功（状态 NOERROR，返回 " + strconv.Itoa(n) + " 条结果）"
		} else if hasStatus {
			res.Summary = "DNS 解析失败（状态 " + status + "）"
		} else {
			res.Summary = "DNS 解析失败"
		}
	case "curl":
		// 解析 -w 输出的 HTTP 状态码；仅退出码为 0 且 2xx/3xx 判访问成功
		// （curl -f 对 4xx/5xx 返回非 0；对连接失败输出 HTTP 000）。
		code := parseCurlHTTPCode(out)
		res.OK = err == nil && code >= 200 && code < 400
		if res.OK {
			res.Summary = "HTTP 访问成功（状态码 " + strconv.Itoa(code) + "）"
		} else if code > 0 {
			res.Summary = "HTTP 访问失败（状态码 " + strconv.Itoa(code) + "）"
		} else {
			res.Summary = "HTTP 访问失败（未获取到状态码）"
		}
	default:
		res.OK = err == nil
		res.Summary = "执行完成"
	}
	if err != nil && res.Error == "" {
		res.Error = strings.TrimSpace(errOut)
		if res.Error == "" {
			res.Error = err.Error()
		}
	}
	return res
}

// parseArpingReceived 从 arping 输出解析收到的响应数。
// 兼容：iputils "Received 1 response" / "Received 2 responses"（含 0），
// busybox "1 packets received" / "0 packets received"，以及 "Received 1 replies" 等变体。
// 返回 (数量, 是否成功解析到类似统计行)。
func parseArpingReceived(text string) (int, bool) {
	// iputils/部分实现：Received N response(s)
	if m := arpingRespRe.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	// busybox：N packets received（含 0）
	if m := arpingBusyRe.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	// 其他变体：N replies received / N received
	if m := arpingOtherRe.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	return 0, false
}

// arpingRespRe 匹配 "Received N response(s)"（iputils arping 汇总行）。
var arpingRespRe = regexp.MustCompile(`(?i)Received\s+(\d+)\s+responses?`)

// arpingBusyRe 匹配 busybox arping 的 "N packets received"。
var arpingBusyRe = regexp.MustCompile(`(?i)(\d+)\s+packets?\s+received`)

// arpingOtherRe 匹配 "N replies received" 等变体。
var arpingOtherRe = regexp.MustCompile(`(?i)(\d+)\s+repl(?:y|ies)\s+received`)

// parseMtrReport 解析 mtr 报告模式输出，判断是否到达目标：
// 取报告最后一条跳点行（形如 "  1.|-- 127.0.0.1   0.0%  1 ..."），末跳主机列非 "???" 且丢包率 < 100% 即视为到达目标
// （mtr 到达目标后不再输出后续跳点；-n 为数字输出，主机名目标会显示为解析后的 IP，因此不强制与 target 字面相等）。
// 若最后一条跳点行是 "???" 或丢包 100%，说明探测未到达目标。
// 返回 (是否到达, 末跳丢包率文本)。
func parseMtrReport(out, target string) (bool, string) {
	// 跳点行：序号 + ".|--"，随后是主机列与丢包率（有百分比时带 %，100.0 时可能无 %）。
	lineRe := regexp.MustCompile(`^\s*\d+\.\|--\s+(\S+)\s+([0-9.]+)%?`)
	lastHost, lastLoss := "", ""
	for _, line := range strings.Split(out, "\n") {
		if m := lineRe.FindStringSubmatch(line); m != nil {
			lastHost, lastLoss = m[1], m[2]
		}
	}
	if lastHost == "" {
		return false, "100"
	}
	if lastHost == "???" {
		return false, lastLoss
	}
	// 末跳主机列可能是目标的解析地址/带端口方括号形式；只要不是 "???" 且丢包 < 100% 即判到达。
	// 若目标本身是 IP 字面量（-n 模式下原样显示），再要求末跳主机列等于目标，避免中途路由被误判为到达。
	loss, err := strconv.ParseFloat(strings.TrimSuffix(lastLoss, "%"), 64)
	if err != nil {
		return false, lastLoss
	}
	if loss >= 100 {
		return false, lastLoss
	}
	if _, err := netip.ParseAddr(target); err == nil {
		host := stripPortSuffix(lastHost)
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		if host != target {
			return false, lastLoss
		}
	}
	return true, lastLoss
}

// stripPortSuffix 去掉 mtr 主机列可能附带的 ":port" 后缀（如 "1.2.3.4:443"）；保留 IPv6 方括号形式。
func stripPortSuffix(h string) string {
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		return strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	}
	// 仅在恰好一个冒号（IPv4:port）时裁剪；IPv6 地址本身含多个冒号不裁剪。
	if strings.Count(h, ":") == 1 {
		if i := strings.LastIndex(h, ":"); i > 0 {
			return h[:i]
		}
	}
	return h
}

// parseTraceReached 判断 tracepath/traceroute 是否到达目标。
// tracepath：输出含 "reached"（如 "1: 127.0.0.1 ... reached"）判到达。
// traceroute：输出含目标地址/主机名（单独成词）且该行不是 "* * *" 超时行，或含 "reached"。
func parseTraceReached(tool, out, target string) bool {
	lower := strings.ToLower(out)
	if strings.Contains(lower, "reached") {
		return true
	}
	if tool == "tracepath" {
		// tracepath 未到达目标时常见 "Too many hops" / "Resume: pmtu ..."，不含 reached 即不到达。
		return false
	}
	// traceroute：逐行找含目标的主机列（如 " 3  10.0.0.1 ..." 或 " 3  example.com (...)"）。
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "traceroute to") {
			continue
		}
		if strings.Contains(line, "* * *") {
			continue
		}
		fields := strings.Fields(l)
		for _, f := range fields {
			if strings.EqualFold(stripPortSuffix(strings.Trim(f, "()")), target) {
				return true
			}
		}
	}
	return false
}

// parseDigStatus 从 dig 输出解析 DNS 状态（如 NOERROR/NXDOMAIN/SERVFAIL/REFUSED）。
// 优先匹配 ";; ->>HEADER<<- ... status: <STATUS>,"；找不到时返回 ("", false)。
func parseDigStatus(out string) (string, bool) {
	m := digStatusRe.FindStringSubmatch(out)
	if m == nil {
		return "", false
	}
	return strings.ToUpper(m[1]), true
}

// digStatusRe 匹配 dig 头部状态行。
var digStatusRe = regexp.MustCompile(`status:\s*([A-Z]+)`)

// countDigAnswers 统计 dig 输出中的回答记录行数。
// 若输出含 ";; ANSWER SECTION:"，统计其后的非注释、非空记录行（直到空行或下一个 ";;" 段）；
// 否则对 +short 输出回退为非空行计数。
func countDigAnswers(out string) int {
	idx := strings.Index(out, ";; ANSWER SECTION:")
	if idx < 0 {
		return countNonEmptyLines(out)
	}
	n := 0
	// 先跳过 ANSWER SECTION 标题后的空行；随后遇到空行或下一个 ";;" 注释段即结束。
	rest := strings.Split(out[idx+len(";; ANSWER SECTION:"):], "\n")
	started := false
	for _, line := range rest {
		l := strings.TrimSpace(line)
		if l == "" {
			if !started {
				continue
			}
			break
		}
		if strings.HasPrefix(l, ";;") {
			break
		}
		started = true
		n++
	}
	return n
}

// parseCurlHTTPCode 从 curl -w 'HTTP %{http_code} ...' 输出解析 3 位 HTTP 状态码。
// 找不到返回 0。
func parseCurlHTTPCode(out string) int {
	m := curlCodeRe.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// curlCodeRe 匹配 curl -w 输出里的 "HTTP <3位状态码>"。
var curlCodeRe = regexp.MustCompile(`HTTP\s+(\d{3})`)

// truncateOutput 把超过 limit 字节的文本截断为「头部 + 标记 + 尾部」；未超限原样返回。
// 头部占保留预算的 1/3、尾部占 2/3，便于保留命令末尾的统计/汇总行；按 UTF-8 字符边界切分，避免半个汉字。
// 保证返回值字节数不超过 limit：在按 UTF-8 回退后若仍超出（尾部实际长度大于预算或头部回退为 0），
// 收缩尾部起点/头部长度二次校正。limit <= 0 表示不限制；limit 小于等于截断标记长度时退化为头部截取。
func truncateOutput(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	const marker = "\n...[输出过长，已截断]...\n"
	if limit <= len(marker) {
		return s[:cutUTF8(s, limit)]
	}
	keep := limit - len(marker)
	// 尾部占保留预算的 2/3，并回退到 UTF-8 字符首字节，避免出现半个汉字；若回退导致尾部超过预算，
	// 则逐步收缩尾部起点直到不超过预算（保证 head + marker + tail <= limit）。
	tailBudget := keep * 2 / 3
	tailStart := cutUTF8(s, len(s)-tailBudget)
	for tailStart < len(s) && len(s)-tailStart > tailBudget {
		// 回退到前一个 UTF-8 字符的首字节（跳过当前字符的续字节后继续前移）。
		i := tailStart
		for i > 0 && s[i-1]&0xC0 == 0x80 {
			i--
		}
		if i == 0 {
			break
		}
		tailStart = i - 1
		for tailStart > 0 && s[tailStart]&0xC0 == 0x80 {
			tailStart--
		}
		// 若前移后仍超预算，继续循环。
	}
	tailLen := len(s) - tailStart
	headBudget := keep - tailLen
	if headBudget < 0 {
		headBudget = 0
	}
	head := s[:cutUTF8(s, headBudget)]
	// 二次校正：head 因 UTF-8 回退变短则总长 <= limit；若因某种边界仍超出，从尾部起点再收缩。
	res := head + marker + s[tailStart:]
	for len(res) > limit && tailStart < len(s) {
		tailStart++
		// 保持尾部从 UTF-8 字符首字节开始（若当前字节是续字节则继续前移）。
		for tailStart < len(s) && s[tailStart]&0xC0 == 0x80 {
			tailStart++
		}
		res = head + marker + s[tailStart:]
	}
	return res
}

// cutUTF8 返回不超过 n 且位于 UTF-8 字符首字节的切分位置（s 的字节下标）。
func cutUTF8(s string, n int) int {
	if n >= len(s) {
		return len(s)
	}
	if n < 0 {
		return 0
	}
	for n > 0 && s[n]&0xC0 == 0x80 { // 0x80..0xBF 为 UTF-8 续字节
		n--
	}
	return n
}

// countNonEmptyLines 统计非空行数（用于 dig 结果条数说明）。
func countNonEmptyLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// pingTransRe 匹配 iputils 的 "2 packets transmitted, 2 received, 0% packet loss"。
var pingTransRe = regexp.MustCompile(`(\d+)\s+packets transmitted,\s*(\d+)\s+received,\s*(\d+(?:\.\d+)?)% packet loss`)

// pingBusyRe 匹配 busybox 的 "2 packets transmitted, 2 packets received, 0% packet loss"。
var pingBusyRe = regexp.MustCompile(`(\d+)\s+packets transmitted,\s*(\d+)\s+packets received,\s*(\d+(?:\.\d+)?)% packet loss`)

// parsePingOutput 解析板载 ping 的统计行与延迟（兼容 iputils 与 busybox 格式）。
func parsePingOutput(out string) *PingResult {
	pr := &PingResult{Sent: 2, Raw: strings.TrimSpace(out), Loss: "100"}
	if m := pingBusyRe.FindStringSubmatch(out); m != nil {
		sent, _ := strconv.Atoi(m[1])
		recv, _ := strconv.Atoi(m[2])
		pr.Sent, pr.Received, pr.Loss = sent, recv, m[3]
	} else if m := pingTransRe.FindStringSubmatch(out); m != nil {
		sent, _ := strconv.Atoi(m[1])
		recv, _ := strconv.Atoi(m[2])
		pr.Sent, pr.Received, pr.Loss = sent, recv, m[3]
	}
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		if strings.Contains(l, "time=") {
			for _, tok := range strings.Fields(l) {
				if strings.HasPrefix(tok, "time=") {
					pr.LatencyMs = strings.TrimSuffix(strings.TrimPrefix(tok, "time="), "ms")
					break
				}
			}
		}
		if strings.Contains(l, "min/avg/max") && strings.Contains(l, "=") {
			if idx := strings.Index(l, "="); idx > 0 {
				parts := strings.Split(strings.TrimSpace(l[idx+1:]), "/")
				if len(parts) >= 2 {
					pr.LatencyMs = strings.TrimSpace(parts[1]) + " ms (avg)"
				}
			}
		}
	}
	pr.Reachable = pr.Received > 0
	return pr
}

// doTCPBind 用 Go 标准库做一次 TCP 连接测试；指定网口时绑定该网口地址作为源地址。
// ctx 透传给 Dialer.DialContext：请求取消或 2s 超时都会立即中止连接尝试。
func doTCPBind(ctx context.Context, target, port, iface string) *TCPResult {
	if ctx == nil {
		ctx = context.Background()
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	if iface != "" {
		if src := ifaceSourceAddr(iface); src != "" {
			if ip := net.ParseIP(src); ip != nil {
				d.LocalAddr = &net.TCPAddr{IP: ip}
			}
		}
	}
	start := time.Now()
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(target, port))
	if err != nil {
		return &TCPResult{Reachable: false, Error: err.Error()}
	}
	_ = conn.Close()
	return &TCPResult{Reachable: true, LatencyMs: fmt.Sprintf("%.1f ms", float64(time.Since(start).Microseconds())/1000)}
}
