package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// stubAllTools 替换 runToolCmd，按命令名返回预设输出；未命中的命令返回 errToolMissing。
func stubAllTools(t *testing.T, outputs map[string]string, errs map[string]error) {
	t.Helper()
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		key := name + " " + strings.Join(args, " ")
		if e, ok := errs[key]; ok {
			return outputs[key], "", e
		}
		for k, v := range outputs {
			if strings.HasPrefix(key, k) {
				return v, "", nil
			}
		}
		return "", "", errToolMissing
	}
	t.Cleanup(func() { runToolCmd = old })
}

// TestHealthAndStatic 验证 /api/health 返回 200 且含 ok/euid/tools(13 项)/time，静态资源从 ui 目录提供。
func TestHealthAndStatic(t *testing.T) {
	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("<h1>网络工具</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newHandler(uiDir))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["ok"] != true || body["tools"] == nil || body["time"] == "" || body["euid"] == nil {
		t.Fatalf("body = %+v", body)
	}
	tools := body["tools"].(map[string]any)
	if len(tools) != 13 {
		t.Fatalf("tools 数量 = %d，want 13: %v", len(tools), tools)
	}
	// 静态资源：相对路径可获取 index.html。
	sresp, err := http.Get(srv.URL + "/index.html")
	if err != nil {
		t.Fatal(err)
	}
	defer sresp.Body.Close()
	if sresp.StatusCode != http.StatusOK {
		t.Fatalf("static status = %d", sresp.StatusCode)
	}
}

// TestOverviewAPI 验证 /api/overview 聚合返回：顶层独立字段 defaultDev/defaultGateway/interfaces 与 arp/routes/firewall/ports 摘要。
func TestOverviewAPI(t *testing.T) {
	stubAllTools(t, map[string]string{
		"ip -j addr":        `[{"ifindex":2,"ifname":"eth0","flags":["UP"],"mtu":1500,"operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[{"family":"inet","local":"10.0.0.5","prefixlen":24}]}]`,
		"ip -j route":       `[{"dst":"default","gateway":"10.0.0.1","dev":"eth0","family":"inet"}]`,
		"ip -j -s neigh":    `[{"dst":"10.0.0.1","dev":"eth0","lladdr":"aa:bb:cc:dd:ee:01","state":["REACHABLE"]},{"dst":"10.0.0.2","dev":"eth0","lladdr":"aa:bb:cc:dd:ee:02","state":["STALE"]}]`,
		"ip -j -s -d route": `[{"dst":"default","gateway":"10.0.0.1","dev":"eth0","protocol":"static","metric":100}]`,
		"ip rule":           "0:\tfrom all lookup local\n32766:\tfrom all lookup main\n",
		"iptables -S":       "-P INPUT ACCEPT\n-P FORWARD DROP\n-A INPUT -p tcp --dport 22 -j ACCEPT\n",
		"ss -tunapieom --cgroup": "Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\n" +
			"tcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:((\"sshd\",pid=1,fd=3))\n" +
			"tcp ESTAB 0 0 10.0.0.5:22 10.0.0.9:50000 users:((\"sshd\",pid=2,fd=4))\n" +
			"udp UNCONN 0 0 127.0.0.1:53 0.0.0.0:* users:((\"named\",pid=3,fd=5))\n",
	}, nil)
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["defaultDev"] != "eth0" || body["defaultGateway"] != "10.0.0.1" {
		t.Fatalf("defaultDev/defaultGateway = %v / %v", body["defaultDev"], body["defaultGateway"])
	}
	if len(body["interfaces"].([]any)) != 1 {
		t.Fatalf("interfaces = %v", body["interfaces"])
	}
	if _, hasCounts := body["counts"]; hasCounts {
		t.Fatal("overview 不应有 counts 字段")
	}
	arp := body["arp"].(map[string]any)
	if arp["source"] != "ip neigh" || arp["total"].(float64) != 2 || arp["reachable"].(float64) != 1 {
		t.Fatalf("arp = %v", arp)
	}
	routes := body["routes"].(map[string]any)
	if routes["total"].(float64) != 1 || routes["rules"].(float64) != 2 {
		t.Fatalf("routes = %v", routes)
	}
	fw := body["firewall"].(map[string]any)
	if fw["source"] != "iptables -S" || fw["chains"].(float64) != 2 || fw["rules"].(float64) != 1 {
		t.Fatalf("firewall = %v", fw)
	}
	ports := body["ports"].(map[string]any)
	if ports["total"].(float64) != 3 || ports["listen"].(float64) != 1 || ports["estab"].(float64) != 1 || ports["unconn"].(float64) != 1 {
		t.Fatalf("ports = %v", ports)
	}
}

// TestInterfacesAPI 验证 /api/interfaces 返回 defaultDev、interfaces 与 type 字段（/sys/class/net/<if>/type）。
func TestInterfacesAPI(t *testing.T) {
	// 用临时目录模拟 /sys/class/net/eth0，写入 ARPHRD 类型 1（以太网）。
	sysDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(sysDir, "eth0"), 0o755)
	_ = os.WriteFile(filepath.Join(sysDir, "eth0", "type"), []byte("1\n"), 0o644)
	oldSys := sysNetRoot
	sysNetRoot = sysDir
	t.Cleanup(func() { sysNetRoot = oldSys })
	stubAllTools(t, map[string]string{
		"ip -j addr":  `[{"ifindex":2,"ifname":"eth0","flags":["UP"],"mtu":1500,"operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[]}]`,
		"ip -j route": `[{"dst":"default","gateway":"10.0.0.1","dev":"eth0","family":"inet"}]`,
	}, nil)
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/interfaces")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body struct {
		DefaultDev string  `json:"defaultDev"`
		Interfaces []Iface `json:"interfaces"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.DefaultDev != "eth0" || len(body.Interfaces) != 1 || !body.Interfaces[0].IsDefault {
		t.Fatalf("body = %+v", body)
	}
	// type 来自 /sys/class/net/<if>/type，应与 portType（ethtool 端口类型）区分。
	if body.Interfaces[0].Type != "1" {
		t.Fatalf("Iface.Type = %q, want \"1\"", body.Interfaces[0].Type)
	}
}

// TestARPAPI 验证 /api/arp 返回 source 与 entries；ip neigh 失败时回退 arp -n。
func TestARPAPI(t *testing.T) {
	stubAllTools(t, map[string]string{
		"arp -n": "Address HWtype HWaddress Flags Mask Iface\n1.2.3.4 ether aa:bb:cc:dd:ee:ff C eth0\n",
	}, map[string]error{"ip -j -s neigh": os.ErrNotExist})
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/arp")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body struct {
		Source  string     `json:"source"`
		Entries []ArpEntry `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Source != "arp -n" || len(body.Entries) != 1 || body.Entries[0].IP != "1.2.3.4" {
		t.Fatalf("body = %+v", body)
	}
}

// TestRoutesAPI 验证 /api/routes 返回 entries/rules/extraTables；全部失败时返回 500 UPSTREAM_ERROR 错误信封。
func TestRoutesAPI(t *testing.T) {
	stubAllTools(t, map[string]string{
		"ip -j -s -d route":       `[{"dst":"default","gateway":"10.0.0.1","dev":"eth0","protocol":"static","metric":100}]`,
		"ip rule":                 "0:\tfrom all lookup local\n",
		"ip route show table all": "default via 10.0.0.1 dev eth0 table 100 \nlocal 127.0.0.0/8 dev lo table local \n",
	}, nil)
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/routes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body RoutesResult
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Entries) != 1 || body.Entries[0].Dst != "default" || body.Entries[0].Table != "main" {
		t.Fatalf("entries = %+v", body.Entries)
	}
	if len(body.Rules) != 1 || len(body.ExtraTables) != 1 || !strings.Contains(body.ExtraTables[0], "table 100") {
		t.Fatalf("rules=%v extraTables=%v", body.Rules, body.ExtraTables)
	}
	// 路由与规则全部不可用：500 UPSTREAM_ERROR。
	stubAllTools(t, nil, nil)
	resp2, err := http.Get(srv.URL + "/api/routes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp2.StatusCode)
	}
	var errBody struct {
		Error map[string]string `json:"error"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&errBody); err != nil {
		t.Fatal(err)
	}
	if errBody.Error["code"] != "UPSTREAM_ERROR" {
		t.Fatalf("error = %v", errBody.Error)
	}
}

// TestFirewallAPI 验证 /api/firewall 成功返回链/规则中文说明，失败统一 500 PERMISSION_DENIED。
func TestFirewallAPI(t *testing.T) {
	stubAllTools(t, map[string]string{
		"iptables -S": "-P INPUT ACCEPT\n-A INPUT -p tcp --dport 22 -j ACCEPT\n",
	}, nil)
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/firewall")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body FirewallResult
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Source != "iptables -S" || len(body.Chains) != 1 || len(body.Chains[0].Rules) != 1 ||
		!strings.Contains(body.Chains[0].Rules[0].Description, "放行") {
		t.Fatalf("body = %+v", body)
	}
	// iptables 不可用（例如非 root）：统一 PERMISSION_DENIED。
	stubAllTools(t, map[string]string{"iptables -S": "Permission denied"}, map[string]error{"iptables -S": os.ErrPermission})
	resp2, err := http.Get(srv.URL + "/api/firewall")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var errBody struct {
		Error map[string]string `json:"error"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&errBody); err != nil {
		t.Fatal(err)
	}
	if resp2.StatusCode != http.StatusInternalServerError || errBody.Error["code"] != "PERMISSION_DENIED" {
		t.Fatalf("status=%d error=%v", resp2.StatusCode, errBody.Error)
	}
}

// TestPortsAPI 验证 /api/ports 成功返回解析结果；ss 两种参数都失败时返回 500 UPSTREAM_ERROR。
func TestPortsAPI(t *testing.T) {
	stubAllTools(t, map[string]string{
		"ss -tunapieom --cgroup": "Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port\n" +
			"tcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:((\"sshd\",pid=1,fd=3)) uid:0 ino:1 sk:1 cgroup:/system.slice/sshd.service\n" +
			"\tskmem:(r0,rb212992,t0,tb212992,f0,w0,o0,bl0,d0)\n",
	}, nil)
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/ports")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body PortsResult
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Source != "ss -tunapieom --cgroup" || len(body.Entries) != 1 || body.Entries[0].Ino != "1" || body.Entries[0].Sk != "1" {
		t.Fatalf("body = %+v", body)
	}
	// 完整命令与降级命令都失败：统一 UPSTREAM_ERROR。
	stubAllTools(t, nil, nil)
	resp2, err := http.Get(srv.URL + "/api/ports")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var errBody struct {
		Error map[string]string `json:"error"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&errBody); err != nil {
		t.Fatal(err)
	}
	if resp2.StatusCode != http.StatusInternalServerError || errBody.Error["code"] != "UPSTREAM_ERROR" {
		t.Fatalf("status=%d error=%v", resp2.StatusCode, errBody.Error)
	}
}

// TestOpenListenerUnixSocket 验证 FFOS_APP_SOCKET 监听 Unix socket 且权限为 0600。
func TestOpenListenerUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket 仅 Linux/Unix")
	}
	sock := filepath.Join(t.TempDir(), "run", "app.sock")
	t.Setenv("FFOS_APP_SOCKET", sock)
	ln, err := openListener()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.Addr().Network() != "unix" {
		t.Fatalf("network = %s", ln.Addr().Network())
	}
	st, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket perm = %o, want 600", perm)
	}
	// 通过 unix socket 请求 /api/health 应返回 200。
	srv := httptest.NewUnstartedServer(newHandler(t.TempDir()))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", sock)
	}}}
	resp, err := client.Get("http://unix/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// TestOpenListenerTCPLoopback 验证未设置 FFOS_APP_SOCKET 时只监听 127.0.0.1:$FFOS_APP_PORT。
func TestOpenListenerTCPLoopback(t *testing.T) {
	t.Setenv("FFOS_APP_SOCKET", "")
	t.Setenv("FFOS_APP_PORT", "0") // 端口 0 由内核分配，避免与开发环境端口冲突
	ln, err := openListener()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("addr = %T", ln.Addr())
	}
	if !addr.IP.IsLoopback() {
		t.Fatalf("listen ip = %v, want 127.0.0.1", addr.IP)
	}
}

// TestOverviewCollectsRoutesOnce 验证 P3-7：/api/overview 只采集一次路由（不再重复调用 collectRoutes）。
func TestOverviewCollectsRoutesOnce(t *testing.T) {
	old := runToolCmd
	routeCalls := 0
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		key := name + " " + strings.Join(args, " ")
		switch {
		case strings.HasPrefix(key, "ip -j -s -d route"):
			routeCalls++
			return `[{"dst":"default","gateway":"10.0.0.1","dev":"eth0","protocol":"static"}]`, "", nil
		case strings.HasPrefix(key, "ip -j -s -d -6 route"):
			return `[]`, "", nil
		case strings.HasPrefix(key, "ip -j addr"):
			return `[{"ifindex":2,"ifname":"eth0","flags":["UP"],"mtu":1500,"operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[]}]`, "", nil
		case strings.HasPrefix(key, "ip rule"):
			return "0:\tfrom all lookup local\n", "", nil
		case strings.HasPrefix(key, "iptables -S"):
			return "-P INPUT ACCEPT\n", "", nil
		}
		return "", "", errToolMissing
	}
	defer func() { runToolCmd = old }()
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["defaultGateway"] != "10.0.0.1" {
		t.Fatalf("defaultGateway = %v", body["defaultGateway"])
	}
	if routes, ok := body["routes"].(map[string]any); !ok || routes["total"].(float64) != 1 {
		t.Fatalf("routes = %v", body["routes"])
	}
	// 仅 1 次 ip -j route 调用（此前会调用两次）。
	if routeCalls != 1 {
		t.Fatalf("collectRoutes 调用 %d 次，want 1", routeCalls)
	}
}

// TestJSONNoStoreAndServerTimeouts 验证 writeJSON 携带 Cache-Control: no-store，且 newHTTPServer 配置了 ReadHeaderTimeout。
func TestJSONNoStoreAndServerTimeouts(t *testing.T) {
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	s := newHTTPServer(http.NewServeMux())
	if s.ReadHeaderTimeout <= 0 || s.IdleTimeout <= 0 {
		t.Fatalf("server timeouts = %+v", s)
	}
}

// TestDiagnoseConcurrencyCap 验证 P3-10：并发诊断达到上限后，超出请求返回 429 BUSY。
func TestDiagnoseConcurrencyCap(t *testing.T) {
	oldCap := diagnoseConcurrency
	diagnoseConcurrency = 1
	defer func() { diagnoseConcurrency = oldCap }()
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		if name == "ip" {
			return `[{"ifindex":2,"ifname":"eth0","flags":["UP"],"mtu":1500,"operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[]}]`, "", nil
		}
		if name == "ping" {
			started <- struct{}{}
			<-release
			return "2 packets transmitted, 2 received, 0% packet loss\n", "", nil
		}
		return "", "", errToolMissing
	}
	defer func() { runToolCmd = old }()
	srv := httptest.NewServer(newHandler(t.TempDir()))
	defer srv.Close()
	// 第一个诊断占住信号量。
	done := make(chan int, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/api/diagnose?tool=ping&target=1.1.1.1")
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	<-started
	// 第二个请求立即返回 429 BUSY。
	resp2, err := http.Get(srv.URL + "/api/diagnose?tool=ping&target=1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	close(release)
	<-done
	if resp2.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429", resp2.StatusCode)
	}
}
