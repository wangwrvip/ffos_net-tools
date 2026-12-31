package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// ipAddrJSON 是测试用 `ip -j addr` 桩输出：含一个带 IPv4 地址的 eth0 与一个无地址的 lo。
const ipAddrJSON = `[{"ifindex":2,"ifname":"eth0","flags":["BROADCAST","UP"],"mtu":1500,"operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[{"family":"inet","local":"10.0.0.5","prefixlen":24}]},{"ifindex":1,"ifname":"lo","flags":["LOOPBACK","UP"],"mtu":65536,"operstate":"UNKNOWN","address":"00:00:00:00:00:00","addr_info":[]}]`

// stubIfaceSource 让 buildToolArgs 里的 ifaceSourceAddr 走可控的 `ip -j addr` 桩，
// 返回地址时保留其它命令的桩行为（runToolCmd 为 nil 表示让 ip 命令失败）。
func stubIfaceSource(t *testing.T, ipOut string, ipErr error) {
	t.Helper()
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		if name == "ip" && len(args) >= 2 && args[0] == "-j" && args[1] == "addr" {
			if ipErr != nil {
				return "", "", ipErr
			}
			return ipOut, "", nil
		}
		return "", "", errToolMissing
	}
	t.Cleanup(func() { runToolCmd = old })
}

// TestDiagnoseInvalidRequest 验证诊断参数校验：未知工具、注入目标、非法端口、不存在网口均返回 400。
func TestDiagnoseInvalidRequest(t *testing.T) {
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	cases := []string{
		"/api/diagnose?tool=evil&target=1.1.1.1",
		"/api/diagnose?tool=ping&target=-c",
		"/api/diagnose?tool=ping&target=1.1.1.1;rm%20-rf",
		"/api/diagnose?tool=tcping&target=1.1.1.1&port=70000",
		"/api/diagnose?tool=ping&target=1.1.1.1&iface=no_such_if",
		"/api/diagnose?tool=ping&target=1.1.1.1&iface=bad%20iface",
		"/api/diagnose?tool=dig&target=example.com&dns=not-an-ip",
		"/api/diagnose?tool=dig&target=example.com&iface=bad%20iface",
		"/api/diagnose?tool=curl&url=ftp://x",
	}
	for _, c := range cases {
		resp, err := http.Get(srv.URL + c)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || body.Error.Code != "INVALID_REQUEST" {
			t.Errorf("%s -> status %d code %q, want 400 INVALID_REQUEST", c, resp.StatusCode, body.Error.Code)
		}
	}
}

// TestValidateDiagnoseDigIface 验证 dig 支持 iface 字段并沿用网口名校验（格式 + 已存在网口）。
func TestValidateDiagnoseDigIface(t *testing.T) {
	known := map[string]bool{"eth0": true}
	// 合法网口通过校验，且 Iface 写入请求。
	req, err := validateDiagnose(url.Values{"tool": {"dig"}, "target": {"example.com"}, "iface": {"eth0"}}, known)
	if err != nil || req.Iface != "eth0" {
		t.Fatalf("req=%+v err=%v", req, err)
	}
	// 不存在网口被拒绝。
	if _, err := validateDiagnose(url.Values{"tool": {"dig"}, "target": {"example.com"}, "iface": {"eth9"}}, known); err == nil {
		t.Fatal("不存在的网口应被拒绝")
	}
	// 非法网口名（空格/注入）被拒绝。
	if _, err := validateDiagnose(url.Values{"tool": {"dig"}, "target": {"example.com"}, "iface": {"eth0;id"}}, known); err == nil {
		t.Fatal("非法网口名应被拒绝")
	}
	// iface 可留空（不指定网口）。
	if _, err := validateDiagnose(url.Values{"tool": {"dig"}, "target": {"example.com"}}, known); err != nil {
		t.Fatalf("iface 留空应通过：%v", err)
	}
	// dig 校验 dns 仍是合法 IP。
	if _, err := validateDiagnose(url.Values{"tool": {"dig"}, "target": {"example.com"}, "dns": {"1.1.1.1"}}, known); err != nil {
		t.Fatalf("合法 dns 应通过：%v", err)
	}
}

// TestDiagnosePingArgv 验证 ping 诊断走白名单与网口参数传递（桩输出）。
func TestDiagnosePingArgv(t *testing.T) {
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		if name == "ping" {
			if strings.Join(args, " ") != "-c 2 -W 1 -I enp2s0 192.168.50.1" {
				t.Errorf("unexpected cmd: %s %v", name, args)
			}
			return "2 packets transmitted, 2 received, 0% packet loss, time 5ms\nrtt min/avg/max/mdev = 0.1/0.2/0.3/0.0 ms", "", nil
		}
		if name == "ip" && len(args) >= 2 && args[0] == "-j" && args[1] == "addr" {
			return `[{"ifindex":2,"ifname":"enp2s0","flags":["UP"],"mtu":1500,"operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[]}]`, "", nil
		}
		return "", "", nil
	}
	defer func() { runToolCmd = old }()
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	q := url.Values{"tool": {"ping"}, "target": {"192.168.50.1"}, "iface": {"enp2s0"}}
	resp, err := http.Get(srv.URL + "/api/diagnose?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var res DiagnoseResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Summary != "ping 可达" || res.Ping == nil || res.Ping.Received != 2 {
		t.Fatalf("res = %+v", res)
	}
}

// TestDiagnoseTimeout 验证超时返回 ok=false、error=超时，并保留已输出内容到 raw。
func TestDiagnoseTimeout(t *testing.T) {
	oldTimeout := diagnoseTimeout
	diagnoseTimeout = 100 * time.Millisecond
	defer func() { diagnoseTimeout = oldTimeout }()
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		<-ctx.Done()
		return "partial output before timeout", "", ctx.Err()
	}
	defer func() { runToolCmd = old }()
	res := runDiagnose(nil, DiagnoseRequest{Tool: "ping", Target: "1.1.1.1"})
	if res.OK || res.Error != "超时" || !strings.Contains(res.Summary, "执行超时") {
		t.Fatalf("res = %+v", res)
	}
	if !strings.Contains(res.Raw, "partial output") {
		t.Fatalf("超时应保留已输出内容，raw = %q", res.Raw)
	}
}

// TestDiagnoseToolMissing 验证工具缺失返回 HTTP 200 + ok=false + error「工具未安装：<name>」，不报 500。
func TestDiagnoseToolMissing(t *testing.T) {
	// 模拟板端没有 traceroute：PATH 指向空目录，且工作目录切到临时目录避免命中工程根的随包 bin/。
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	oldWd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	q := url.Values{"tool": {"traceroute"}, "target": {"1.1.1.1"}}
	resp, err := http.Get(srv.URL + "/api/diagnose?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var res DiagnoseResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.OK || !strings.HasPrefix(res.Error, "工具未安装：") || !strings.Contains(res.Summary, "未安装") {
		t.Fatalf("res = %+v", res)
	}
}

// TestDiagnoseToolMissingRunDiagnose 直接验证 runDiagnose 在 toolAvailable 为 false 时的文本字段。
func TestDiagnoseToolMissingRunDiagnose(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	oldWd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)
	// traceroute 不在 PATH 且无随包 bin/，toolAvailable 为 false。
	res := runDiagnose(nil, DiagnoseRequest{Tool: "traceroute", Target: "1.1.1.1"})
	if res.OK || res.Error != "工具未安装：traceroute" || !strings.Contains(res.Summary, "未安装") {
		t.Fatalf("res = %+v", res)
	}
}

// TestBuildToolArgsIface 验证各工具的网口参数传递（ping/arping/mtr/traceroute/nc/dig/curl/tcping）。
func TestBuildToolArgsIface(t *testing.T) {
	cases := []struct {
		name string
		req  DiagnoseRequest
		want string
	}{
		{"ping", DiagnoseRequest{Tool: "ping", Target: "1.1.1.1", Iface: "eth0"}, "ping -c 2 -W 1 -I eth0 1.1.1.1"},
		{"arping", DiagnoseRequest{Tool: "arping", Target: "1.1.1.1", Iface: "eth0"}, "arping -c 2 -w 2 -I eth0 1.1.1.1"},
		{"mtr", DiagnoseRequest{Tool: "mtr", Target: "1.1.1.1", Iface: "eth0"}, "mtr -r -n -c 2 -I eth0 1.1.1.1"},
		{"traceroute", DiagnoseRequest{Tool: "traceroute", Target: "1.1.1.1", Iface: "eth0"}, "traceroute -n -m 20 -i eth0 1.1.1.1"},
		{"dig-no-iface", DiagnoseRequest{Tool: "dig", Target: "example.com"}, "dig +noall +comments +answer example.com"},
		{"dig-dns", DiagnoseRequest{Tool: "dig", Target: "example.com", DNS: "1.1.1.1"}, "dig +noall +comments +answer @1.1.1.1 example.com"},
		{"dig-iface", DiagnoseRequest{Tool: "dig", Target: "example.com", DNS: "1.1.1.1", Iface: "eth0"}, "dig +noall +comments +answer -b 10.0.0.5 @1.1.1.1 example.com"},
		{"nc-iface", DiagnoseRequest{Tool: "nc", Target: "1.1.1.1", Port: "22", Iface: "eth0"}, "nc -v -w 2 -s 10.0.0.5 1.1.1.1 22"},
		{"curl", DiagnoseRequest{Tool: "curl", URL: "https://example.com", Iface: "eth0"}, "curl -sS -f -m 3 -o /dev/null -w HTTP %{http_code} connect=%{time_connect}s total=%{time_total}s --interface eth0 https://example.com"},
		{"tcping", DiagnoseRequest{Tool: "tcping", Target: "1.1.1.1", Port: "22", Iface: "eth0"}, ""},
	}
	stubIfaceSource(t, ipAddrJSON, nil)
	for _, c := range cases {
		name, args, err := buildToolArgs(c.req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := strings.Join(append([]string{name}, args...), " ")
		if got != c.want {
			t.Errorf("%s\n got  %q\n want %q", c.name, got, c.want)
		}
		if c.req.Tool == "tcping" && name != "" {
			t.Errorf("tcping 不走外部命令，应返回空命令名，得到 %q", name)
		}
	}
}

// TestBuildToolArgsIfaceSourceFailure 验证 nc/dig 指定网口但源地址解析失败时不附加 -b/-s 且不报错。
func TestBuildToolArgsIfaceSourceFailure(t *testing.T) {
	stubIfaceSource(t, "", errors.New("ip unavailable"))
	// dig：解析失败时仍执行，只是不带 -b。
	name, args, err := buildToolArgs(DiagnoseRequest{Tool: "dig", Target: "example.com", Iface: "eth0"})
	if err != nil {
		t.Fatalf("dig err = %v", err)
	}
	if got := strings.Join(append([]string{name}, args...), " "); got != "dig +noall +comments +answer example.com" {
		t.Fatalf("dig 解析失败 args = %q", got)
	}
	// nc：同样不附加 -s。
	name, args, err = buildToolArgs(DiagnoseRequest{Tool: "nc", Target: "1.1.1.1", Port: "22", Iface: "eth0"})
	if err != nil {
		t.Fatalf("nc err = %v", err)
	}
	if got := strings.Join(append([]string{name}, args...), " "); got != "nc -v -w 2 1.1.1.1 22" {
		t.Fatalf("nc 解析失败 args = %q", got)
	}
}

// TestIfaceSourceAddr 验证从网口列表选择 IPv4 地址、无 IPv4 或网口不存在时返回空。
func TestIfaceSourceAddr(t *testing.T) {
	stubIfaceSource(t, ipAddrJSON, nil)
	if src := ifaceSourceAddr("eth0"); src != "10.0.0.5" {
		t.Fatalf("eth0 src = %q", src)
	}
	if src := ifaceSourceAddr("lo"); src != "" {
		t.Fatalf("lo src = %q, want empty", src)
	}
	if src := ifaceSourceAddr("no_such_if"); src != "" {
		t.Fatalf("missing src = %q, want empty", src)
	}
}

// TestTruncateOutput 验证输出截断：未超限原样返回、超限保留首尾并带标记、按 UTF-8 字符边界切分。
func TestTruncateOutput(t *testing.T) {
	// 不限制 / 未超限。
	if got := truncateOutput("abc", 10); got != "abc" {
		t.Fatalf("got %q", got)
	}
	if got := truncateOutput("abc", 0); got != "abc" {
		t.Fatalf("limit=0 got %q", got)
	}
	// 超限：长度不超过 limit，含截断标记，保留头部开头与尾部统计行。
	head := "HEAD-START\n" + strings.Repeat("x", 5000)
	tail := "\nTAIL-STATS: 2 received, 0% packet loss"
	s := head + tail
	got := truncateOutput(s, 1024)
	if len(got) > 1024 {
		t.Fatalf("len = %d > 1024", len(got))
	}
	if !strings.Contains(got, "已截断") || !strings.HasPrefix(got, "HEAD-START") || !strings.HasSuffix(got, tail) {
		t.Fatalf("got = %q", got[:80])
	}
	// UTF-8：截断点落在中文多字节字符中间时不能出现半个字符。
	multi := strings.Repeat("中文输出", 200) + "尾部统计行"
	for _, limit := range []int{120, 121, 122, 200, 201} {
		got := truncateOutput(multi, limit)
		if len(got) > limit || strings.ContainsRune(got, '�') {
			t.Fatalf("limit %d: len=%d invalid UTF-8", limit, len(got))
		}
		if !strings.HasSuffix(got, "尾部统计行") {
			t.Fatalf("limit %d: 尾部丢失: %q", limit, got[len(got)-30:])
		}
	}
	// limit 小于标记长度时退化为头部截取且不超限。
	if got := truncateOutput("abcdefghij", 5); len(got) > 5 || got != "abcde" {
		t.Fatalf("small limit got %q", got)
	}
}

// TestRunDiagnoseTruncatesOutput 验证 runDiagnose 对超长输出截断 raw（ping 结构化 raw 同样受限），且摘要仍按完整输出解析。
func TestRunDiagnoseTruncatesOutput(t *testing.T) {
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		// 3 条 ping 回显 + 5000 行填充 + 末尾汇总行，总长度远超 64 KiB。
		var b strings.Builder
		b.WriteString(strings.Repeat("64 bytes from 1.1.1.1: icmp_seq=1 ttl=64 time=0.5 ms\n", 3000))
		b.WriteString("2 packets transmitted, 2 received, 0% packet loss, time 5ms\n")
		b.WriteString("rtt min/avg/max/mdev = 0.1/0.2/0.3/0.0 ms")
		return b.String(), "", nil
	}
	defer func() { runToolCmd = old }()
	res := runDiagnose(nil, DiagnoseRequest{Tool: "ping", Target: "1.1.1.1"})
	if len(res.Raw) > maxDiagnoseRawBytes || !strings.Contains(res.Raw, "已截断") {
		t.Fatalf("raw len = %d, missing truncation", len(res.Raw))
	}
	if !strings.Contains(res.Raw, "0% packet loss") {
		t.Fatal("raw 截断应保留尾部汇总行")
	}
	if !res.OK || res.Ping == nil || res.Ping.Received != 2 || res.Ping.Loss != "0" {
		t.Fatalf("解析应基于完整输出：res=%+v ping=%+v", res, res.Ping)
	}
	if len(res.Ping.Raw) > maxDiagnoseRawBytes || !strings.Contains(res.Ping.Raw, "已截断") {
		t.Fatalf("ping.raw len = %d", len(res.Ping.Raw))
	}
	// 未超限时 raw 原样保留。
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		return "short output", "", nil
	}
	res = runDiagnose(nil, DiagnoseRequest{Tool: "ping", Target: "1.1.1.1"})
	if res.Raw != "short output" {
		t.Fatalf("raw = %q", res.Raw)
	}
}

// TestDigRunWithIface 验证 dig 带 iface 时实际执行的 argv 含 -b <源地址>，且返回结果结构正确。
func TestDigRunWithIface(t *testing.T) {
	old := runToolCmd
	var gotArgs []string
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		switch name {
		case "ip":
			if len(args) >= 2 && args[0] == "-j" && args[1] == "addr" {
				return ipAddrJSON, "", nil
			}
		case "dig":
			gotArgs = append([]string(nil), args...)
			return ";; Got answer:\n;; ->>HEADER<<- opcode: QUERY, status: NOERROR, id: 1\n;; ANSWER SECTION:\nexample.com.\t60\tIN\tA\t10.0.0.5\nexample.com.\t60\tIN\tA\t10.0.0.6\n", "", nil
		}
		return "", "", errToolMissing
	}
	defer func() { runToolCmd = old }()
	req, err := validateDiagnose(url.Values{"tool": {"dig"}, "target": {"example.com"}, "iface": {"eth0"}}, map[string]bool{"eth0": true})
	if err != nil {
		t.Fatal(err)
	}
	res := runDiagnose(nil, req)
	if !res.OK || !strings.Contains(res.Summary, "2 条结果") {
		t.Fatalf("res = %+v", res)
	}
	if got := strings.Join(gotArgs, " "); got != "+noall +comments +answer -b 10.0.0.5 example.com" {
		t.Fatalf("dig args = %q", got)
	}
}

// TestValidateDiagnoseTargetIPv6AndPort 验证 P2-4：接受 IPv6 字面量（含 %网口 作用域），拒绝 +22 等非纯数字端口。
func TestValidateDiagnoseTargetIPv6AndPort(t *testing.T) {
	valid := []url.Values{
		{"tool": {"ping"}, "target": {"2001:db8::1"}},
		{"tool": {"ping"}, "target": {"fe80::1%eth0"}},
		{"tool": {"ping"}, "target": {"example.com"}},
		{"tool": {"tcping"}, "target": {"2001:db8::1"}, "port": {"443"}},
		{"tool": {"dig"}, "target": {"example.com"}, "dns": {"2001:4860:4860::8888"}},
	}
	for _, q := range valid {
		if _, err := validateDiagnose(q, nil); err != nil {
			t.Errorf("应通过：%v -> %v", q, err)
		}
	}
	// 端口 022 归一化为 22（避免原样拼入 argv）。
	if req, err := validateDiagnose(url.Values{"tool": {"tcping"}, "target": {"1.1.1.1"}, "port": {"022"}}, nil); err != nil || req.Port != "22" {
		t.Errorf("port 022 -> req=%+v err=%v", req, err)
	}
	invalid := []url.Values{
		{"tool": {"tcping"}, "target": {"1.1.1.1"}, "port": {"+22"}},
		{"tool": {"tcping"}, "target": {"1.1.1.1"}, "port": {"-1"}},
		{"tool": {"tcping"}, "target": {"1.1.1.1"}, "port": {"2 2"}},
		{"tool": {"tcping"}, "target": {"1.1.1.1"}, "port": {"22a"}},
		{"tool": {"tcping"}, "target": {"1.1.1.1"}, "port": {"0"}},
		{"tool": {"ping"}, "target": {"fe80::1%eth 0"}},
		{"tool": {"ping"}, "target": {"fe80::1%eth0;id"}},
		{"tool": {"ping"}, "target": {"2001:db8::1/64"}},
		{"tool": {"ping"}, "target": {"-c"}},
	}
	for _, q := range invalid {
		if _, err := validateDiagnose(q, nil); err == nil {
			t.Errorf("应拒绝：%v", q)
		}
	}
}

// TestDiagnoseToolVerdicts 验证 P2-3/P2-5：各工具 ok 判定按工具语义（curl 状态码、mtr 末跳、tracepath/traceroute 到达、
// arping 响应数、nc 退出码+文案、dig 状态行）。
func TestDiagnoseToolVerdicts(t *testing.T) {
	type tc struct {
		name    string
		req     DiagnoseRequest
		out     string
		errOut  string
		runErr  error
		wantOK  bool
		wantSub string
	}
	cases := []tc{
		{"curl-200", DiagnoseRequest{Tool: "curl", URL: "http://x/"}, "HTTP 200 connect=0.001s total=0.002s", "", nil, true, "状态码 200"},
		{"curl-302", DiagnoseRequest{Tool: "curl", URL: "http://x/"}, "HTTP 302 connect=0.001s total=0.002s", "", nil, true, "状态码 302"},
		{"curl-404-f", DiagnoseRequest{Tool: "curl", URL: "http://x/"}, "HTTP 404 connect=0.001s total=0.002s", "curl: (22) The requested URL returned error: 404", errors.New("exit status 22"), false, "状态码 404"},
		{"curl-500", DiagnoseRequest{Tool: "curl", URL: "http://x/"}, "HTTP 500 connect=0.001s total=0.002s", "", errors.New("exit status 22"), false, "状态码 500"},
		{"curl-199", DiagnoseRequest{Tool: "curl", URL: "http://x/"}, "HTTP 199 connect=0.001s total=0.002s", "", nil, false, "状态码 199"},
		{"curl-000", DiagnoseRequest{Tool: "curl", URL: "http://x/"}, "HTTP 000 connect=0.000s total=0.000s", "curl: (7) Failed to connect", errors.New("exit status 7"), false, "未获取到状态码"},
		{"arping-iputils-ok", DiagnoseRequest{Tool: "arping", Target: "10.0.0.1"}, "ARPING 10.0.0.1\nReceived 2 response(s)\n", "", nil, true, "ARP 响应正常"},
		{"arping-iputils-zero", DiagnoseRequest{Tool: "arping", Target: "10.0.0.1"}, "Received 0 response(s)\n", "", errors.New("exit status 1"), false, "无 ARP 响应"},
		{"arping-busybox-ok", DiagnoseRequest{Tool: "arping", Target: "10.0.0.1"}, "2 packets received\n", "", nil, true, "ARP 响应正常"},
		{"arping-busybox-zero", DiagnoseRequest{Tool: "arping", Target: "10.0.0.1"}, "0 packets received\n", "", errors.New("exit status 1"), false, "无 ARP 响应"},
		{"arping-not-arpable", DiagnoseRequest{Tool: "arping", Target: "127.0.0.1"}, "", "Interface \"lo\" is not ARPable\n", errors.New("exit status 2"), false, "不支持 ARP"},
		{"mtr-reached", DiagnoseRequest{Tool: "mtr", Target: "127.0.0.1"}, "HOST: ubuntu    Loss% Snt Last\n  1.|-- 127.0.0.1   0.0%  1  0.0\n", "", nil, true, "末跳到达目标"},
		{"mtr-unreached", DiagnoseRequest{Tool: "mtr", Target: "192.0.2.1"}, "HOST: ubuntu    Loss% Snt Last\n  1.|-- ???  100.0  1  0.0\n  2.|-- 192.168.100.2  0.0%  1  0.2\n  3.|-- ???  100.0  1  0.0\n", "", nil, false, "目标不可达"},
		{"mtr-other-host", DiagnoseRequest{Tool: "mtr", Target: "192.0.2.1"}, "HOST: ubuntu    Loss% Snt Last\n  1.|-- 192.0.2.99  0.0%  1  0.2\n", "", nil, false, "目标不可达"},
		{"tracepath-reached", DiagnoseRequest{Tool: "tracepath", Target: "127.0.0.1"}, " 1:  127.0.0.1  0.031ms reached\n     Resume: pmtu 65535 hops 1 back 1\n", "", nil, true, "路径到达目标"},
		{"tracepath-unreached", DiagnoseRequest{Tool: "tracepath", Target: "192.0.2.1"}, " 1:  no reply\n 2:  192.168.100.2  0.592ms\n 3:  no reply\n     Too many hops: pmtu 1492\n", "", nil, false, "未到达目标"},
		{"traceroute-reached", DiagnoseRequest{Tool: "traceroute", Target: "10.0.0.1"}, "traceroute to 10.0.0.1 (10.0.0.1), 20 hops max\n 1  10.0.0.1  0.1 ms  0.1 ms  0.1 ms\n", "", nil, true, "路径到达目标"},
		{"traceroute-unreached", DiagnoseRequest{Tool: "traceroute", Target: "192.0.2.1"}, "traceroute to 192.0.2.1 (192.0.2.1), 20 hops max\n 1  * * *\n 2  192.168.100.2  0.5 ms\n 3  * * *\n", "", nil, false, "未到达目标"},
		{"nc-ok", DiagnoseRequest{Tool: "nc", Target: "1.1.1.1", Port: "22"}, "", "Connection to 1.1.1.1 22 port [tcp/ssh] succeeded!", nil, true, "端口可连接"},
		{"nc-fail", DiagnoseRequest{Tool: "nc", Target: "127.0.0.1", Port: "1"}, "", "nc: connect to 127.0.0.1 port 1 (tcp) failed: Connection refused", errors.New("exit status 1"), false, "端口不可连接"},
		{"nc-fail-connected-text", DiagnoseRequest{Tool: "nc", Target: "127.0.0.1", Port: "1"}, "", "Connected? no", errors.New("exit status 1"), false, "端口不可连接"},
		{"dig-noerror-answers", DiagnoseRequest{Tool: "dig", Target: "example.com"}, ";; ->>HEADER<<- opcode: QUERY, status: NOERROR, id: 1\n;; ANSWER SECTION:\nexample.com.\t60\tIN\tA\t10.0.0.5\nexample.com.\t60\tIN\tA\t10.0.0.6\n", "", nil, true, "返回 2 条结果"},
		{"dig-noerror-empty", DiagnoseRequest{Tool: "dig", Target: "example.com"}, ";; ->>HEADER<<- opcode: QUERY, status: NOERROR, id: 1\n;; ANSWER SECTION:\n", "", nil, true, "返回 0 条结果"},
		{"dig-nxdomain", DiagnoseRequest{Tool: "dig", Target: "nope.example.com"}, ";; ->>HEADER<<- opcode: QUERY, status: NXDOMAIN, id: 1\n", "", nil, false, "NXDOMAIN"},
		{"dig-servfail", DiagnoseRequest{Tool: "dig", Target: "example.com"}, ";; ->>HEADER<<- opcode: QUERY, status: SERVFAIL, id: 1\n", "", nil, false, "SERVFAIL"},
		{"dig-no-status", DiagnoseRequest{Tool: "dig", Target: "example.com"}, ";; communications error to 1.1.1.1#53: timed out\n;; no servers could be reached\n", "", errors.New("exit status 9"), false, "DNS 解析失败"},
	}
	// traceroute 在部分测试机上未安装：临时提供一个假的 traceroute 可执行文件供 toolAvailable 通过
	// （实际执行仍由 runToolCmd 桩接管）。切换到临时工作目录避免命中工程内随包 bin/。
	fakeDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(fakeDir, "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(fakeDir, "bin", "traceroute"), []byte("#!/bin/sh\n"), 0o755)
	oldWd, _ := os.Getwd()
	if err := os.Chdir(fakeDir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)
	for _, c := range cases {
		old := runToolCmd
		runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
			if name == "ip" {
				return ipAddrJSON, "", nil
			}
			return c.out, c.errOut, c.runErr
		}
		res := runDiagnose(nil, c.req)
		runToolCmd = old
		if res.OK != c.wantOK || !strings.Contains(res.Summary, c.wantSub) {
			t.Errorf("%s: ok=%v summary=%q, want ok=%v sub=%q", c.name, res.OK, res.Summary, c.wantOK, c.wantSub)
		}
	}
}

// TestRunDiagnoseCanceledContext 验证 P3-10：请求上下文取消时子进程被终止并返回 ok=false/error=已取消。
func TestRunDiagnoseCanceledContext(t *testing.T) {
	old := runToolCmd
	started := make(chan struct{})
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		close(started)
		<-ctx.Done()
		return "partial", "", ctx.Err()
	}
	defer func() { runToolCmd = old }()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	res := runDiagnose(ctx, DiagnoseRequest{Tool: "ping", Target: "1.1.1.1"})
	if res.OK || res.Error != "已取消" || !strings.Contains(res.Summary, "取消") {
		t.Fatalf("res = %+v", res)
	}
}

// TestTruncateOutputBoundary 验证 P3-9：limit 1..200 遍历下结果长度永不超过 limit 且为合法 UTF-8（含尾部保留）。
func TestTruncateOutputBoundary(t *testing.T) {
	samples := []string{
		strings.Repeat("中文输出测试", 500),
		strings.Repeat("abcdefghij", 100),
		strings.Repeat("中", 300) + "TAIL-STATS",
	}
	for _, s := range samples {
		for limit := 1; limit <= 200; limit++ {
			got := truncateOutput(s, limit)
			if len(got) > limit {
				t.Fatalf("limit %d: len=%d > limit (sample %q...)", limit, len(got), s[:12])
			}
			if !utf8.ValidString(got) {
				t.Fatalf("limit %d: invalid UTF-8", limit)
			}
			// 超过标记长度的 limit（>=50）时头部至少保留首字符，避免截断退化成只有尾部。
			if limit > 50 && !strings.HasPrefix(got, string([]rune(s)[0])) {
				t.Fatalf("limit %d: 头部丢失: %q", limit, got)
			}
			if limit >= 60 && !strings.HasSuffix(got, "TAIL-STATS") && strings.HasSuffix(s, "TAIL-STATS") {
				t.Fatalf("limit %d: 尾部统计行丢失: %q", limit, got)
			}
		}
	}
}

// TestToolEnv 验证 P3-11：toolEnv 对随包二进制追加 LD_LIBRARY_PATH=<abs ./lib>（并保留原值在后），非随包沿用当前环境。
func TestToolEnv(t *testing.T) {
	t.Setenv("LD_LIBRARY_PATH", "/old/lib")
	env := toolEnv(true)
	found := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "LD_LIBRARY_PATH=") {
			found = kv
		}
	}
	if !strings.HasSuffix(found, "/lib:/old/lib") || strings.Contains(found, "LD_LIBRARY_PATH=./") == false && !strings.HasPrefix(found, "LD_LIBRARY_PATH=/") {
		t.Fatalf("bundled env LD_LIBRARY_PATH = %q", found)
	}
	// 非随包：原样返回当前环境。
	sys := toolEnv(false)
	if len(sys) != len(os.Environ()) {
		t.Fatalf("non-bundled env len=%d", len(sys))
	}
}

// TestDoTCPBind 验证 P3-11：doTCPBind 对监听端口返回可连接、对关闭端口返回不可连接，ctx 取消时立即失败。
func TestDoTCPBind(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if res := doTCPBind(context.Background(), "127.0.0.1", port, ""); !res.Reachable {
		t.Fatalf("reachable port res = %+v", res)
	}
	// 关闭端口：先关掉监听再连接。
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := strconv.Itoa(ln2.Addr().(*net.TCPAddr).Port)
	ln2.Close()
	if res := doTCPBind(context.Background(), "127.0.0.1", closedPort, ""); res.Reachable {
		t.Fatalf("closed port res = %+v", res)
	}
	// 已取消的上下文：DialContext 立即返回失败。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := doTCPBind(ctx, "127.0.0.1", port, ""); res.Reachable {
		t.Fatalf("canceled ctx res = %+v", res)
	}
}

// TestDriverNameUsesSysNetRoot 验证 P3-6：driverName 走 sysNetRoot 测试接缝。
func TestDriverNameUsesSysNetRoot(t *testing.T) {
	sysDir := t.TempDir()
	devDir := filepath.Join(sysDir, "eth0", "device")
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/sys/bus/pci/drivers/e1000e", filepath.Join(devDir, "driver")); err != nil {
		t.Fatal(err)
	}
	oldSys := sysNetRoot
	sysNetRoot = sysDir
	t.Cleanup(func() { sysNetRoot = oldSys })
	if got := driverName("eth0"); got != "e1000e" {
		t.Fatalf("driverName = %q, want e1000e", got)
	}
	if got := driverName("missing"); got != "" {
		t.Fatalf("driverName missing = %q", got)
	}
}
