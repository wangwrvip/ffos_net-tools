package main

import (
	"context"
	"errors"
	"fmt"
	"net"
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

// hostRe 校验目标为合法 IP 或主机名（不含空格与 shell 注入字符，长度有限）。
var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,252}[A-Za-z0-9])?$`)

// ifaceRe 校验网口名合法（Linux ifname 不超过 15 字符，允许字母数字与 . _ -）。
var ifaceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,14}$`)

// urlRe 校验 URL 为 http/https。
var urlRe = regexp.MustCompile(`^https?://[^\s"'<>]+$`)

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
		if !hostRe.MatchString(req.Target) {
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
		n, err := strconv.Atoi(req.Port)
		if err != nil || n < 1 || n > 65535 {
			return req, fmt.Errorf("%w：端口非法 %q", errInvalidRequest, req.Port)
		}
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
		args := []string{"+short"}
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
		args := []string{"-sS", "-m", "3", "-o", "/dev/null", "-w", "HTTP %{http_code} connect=%{time_connect}s total=%{time_total}s"}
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
func runDiagnose(req DiagnoseRequest) DiagnoseResult {
	res := DiagnoseResult{Tool: req.Tool}
	switch req.Tool {
	case "tcping":
		tcp := doTCPBind(req.Target, req.Port, req.Iface)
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
	ctx, cancel := context.WithTimeout(context.Background(), diagnoseTimeout)
	defer cancel()
	out, errOut, err := runToolCmd(ctx, name, args...)
	raw := strings.TrimSpace(out + errOut)
	res.Raw = truncateOutput(raw, maxDiagnoseRawBytes)
	if ctx.Err() == context.DeadlineExceeded {
		res.Error = "超时"
		res.Summary = "执行超时（" + diagnoseTimeout.String() + "）"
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
		ok := strings.Contains(out, "Received") && !strings.Contains(out, "Received 0 response")
		res.OK = ok
		if ok {
			res.Summary = "ARP 响应正常"
		} else {
			res.Summary = "无 ARP 响应"
		}
	case "mtr":
		res.OK = err == nil && strings.Contains(out, "Loss%")
		if res.OK {
			res.Summary = "MTR 报告已生成"
		} else {
			res.Summary = "MTR 执行失败"
		}
	case "tracepath":
		res.OK = err == nil && strings.TrimSpace(out) != ""
		if res.OK {
			res.Summary = "路径探测已返回"
		} else {
			res.Summary = "路径探测失败"
		}
	case "traceroute":
		res.OK = err == nil && strings.TrimSpace(out) != ""
		if res.OK {
			res.Summary = "路径探测已返回"
		} else {
			res.Summary = "路径探测失败"
		}
	case "nc":
		ok := strings.Contains(out+errOut, "succeeded") || strings.Contains(out+errOut, "Connected")
		res.OK = ok
		if ok {
			res.Summary = "端口可连接"
		} else {
			res.Summary = "端口不可连接"
		}
	case "dig":
		res.OK = err == nil && strings.TrimSpace(out) != ""
		if res.OK {
			res.Summary = "DNS 解析返回 " + strconv.Itoa(countNonEmptyLines(out)) + " 条结果"
		} else {
			res.Summary = "DNS 解析失败"
		}
	case "curl":
		res.OK = strings.Contains(out, "HTTP 2") || strings.Contains(out, "HTTP 1")
		if res.OK {
			res.Summary = "HTTP 访问成功"
		} else {
			res.Summary = "HTTP 访问失败"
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

// truncateOutput 把超过 limit 字节的文本截断为「头部 + 标记 + 尾部」；未超限原样返回。
// 头部占保留预算的 1/3、尾部占 2/3，便于保留命令末尾的统计/汇总行；按 UTF-8 字符边界切分，避免半个汉字。
// limit <= 0 表示不限制；limit 小于截断标记长度时退化为直接截取头部 limit 字节。
func truncateOutput(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	const marker = "\n...[输出过长，已截断]...\n"
	if limit <= len(marker) {
		return s[:cutUTF8(s, limit)]
	}
	keep := limit - len(marker)
	// 尾部占保留预算的 2/3，并回退到 UTF-8 字符首字节，避免出现半个汉字。
	tailStart := cutUTF8(s, len(s)-keep*2/3)
	headLen := limit - len(marker) - (len(s) - tailStart)
	if headLen < 0 {
		headLen = 0
	}
	head := s[:cutUTF8(s, headLen)]
	return head + marker + s[tailStart:]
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
func doTCPBind(target, port, iface string) *TCPResult {
	d := net.Dialer{Timeout: 2 * time.Second}
	if iface != "" {
		if src := ifaceSourceAddr(iface); src != "" {
			if ip := net.ParseIP(src); ip != nil {
				d.LocalAddr = &net.TCPAddr{IP: ip}
			}
		}
	}
	start := time.Now()
	conn, err := d.Dial("tcp", net.JoinHostPort(target, port))
	if err != nil {
		return &TCPResult{Reachable: false, Error: err.Error()}
	}
	_ = conn.Close()
	return &TCPResult{Reachable: true, LatencyMs: fmt.Sprintf("%.1f ms", float64(time.Since(start).Microseconds())/1000)}
}
