package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubRun 替换 runToolCmd，按命令名返回预设输出，用于采集层解析测试。
func stubRun(t *testing.T, outputs map[string]string, errs map[string]error) {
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

// TestParseNeighJSON 验证 ip -j -s neigh 解析（状态/时间戳/计数/router）。
func TestParseNeighJSON(t *testing.T) {
	out := `[{"dst":"192.168.50.1","dev":"enp2s0","lladdr":"aa:bb:cc:dd:ee:ff","state":["REACHABLE","router"],"used":100,"confirmed":90,"updated":80,"probes":2,"refcnt":1},
{"dst":"192.168.50.9","dev":"enp2s0","state":["FAILED"]}]`
	entries, err := parseNeighJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("len = %d", len(entries))
	}
	e := entries[0]
	if e.IP != "192.168.50.1" || e.MAC != "aa:bb:cc:dd:ee:ff" || !e.Router || e.Used == nil || *e.Used != 100 {
		t.Fatalf("entry = %+v", e)
	}
	if entries[1].State != "FAILED" || entries[1].Used != nil {
		t.Fatalf("entry2 = %+v", entries[1])
	}
}

// TestParseArpOutput 验证 arp -n 回退解析。
func TestParseArpOutput(t *testing.T) {
	out := "Address                  HWtype  HWaddress           Flags Mask            Iface\n192.168.50.1             ether   aa:bb:cc:dd:ee:ff   C                     eth0\n"
	entries := parseArpOutput(out)
	if len(entries) != 1 || entries[0].IP != "192.168.50.1" || entries[0].MAC != "aa:bb:cc:dd:ee:ff" || entries[0].Dev != "eth0" {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Source != "arp -n" {
		t.Fatalf("source = %q", entries[0].Source)
	}
}

// TestCollectARPFallback 验证 ip neigh 失败时回退 arp -n。
func TestCollectARPFallback(t *testing.T) {
	stubRun(t, map[string]string{
		"ip -j -s neigh": "",
		"arp -n":         "Address HWtype HWaddress Flags Mask Iface\n1.2.3.4 ether aa:bb:cc:dd:ee:ff C eth0\n",
	}, map[string]error{"ip -j -s neigh": errors.New("fail")})
	entries, source, err := collectARP()
	if err != nil || source != "arp -n" || len(entries) != 1 {
		t.Fatalf("entries=%v source=%q err=%v", entries, source, err)
	}
	if !strings.Contains(entries[0].MAC, ":") {
		t.Fatalf("entry = %+v", entries[0])
	}
}

// TestParseIptablesSAndDescribeRule 验证 iptables -S 解析与中文功能说明。
func TestParseIptablesSAndDescribeRule(t *testing.T) {
	out := strings.Join([]string{
		"-P INPUT ACCEPT",
		"-P FORWARD DROP",
		"-N DOCKER",
		"-A FORWARD -j DOCKER-USER",
		"-A DOCKER -d 172.19.0.7/32 ! -i br0 -o br0 -p tcp -m tcp --dport 8080 -j ACCEPT",
		"-A INPUT -p tcp --dport 22 -j ACCEPT",
		"-A INPUT -s 10.0.0.0/8 -j DROP",
		"-A DOCKER -j RETURN",
	}, "\n")
	chains := parseIptablesS(out)
	if len(chains) != 3 {
		t.Fatalf("chains = %d: %+v", len(chains), chains)
	}
	if !chains[0].Builtin || chains[0].Policy != "ACCEPT" {
		t.Fatalf("INPUT chain = %+v", chains[0])
	}
	if chains[1].Policy != "DROP" {
		t.Fatalf("FORWARD chain = %+v", chains[1])
	}
	docker := chains[2]
	if docker.Name != "DOCKER" || len(docker.Rules) != 2 || docker.Builtin {
		t.Fatalf("DOCKER = %+v", docker)
	}
	r := docker.Rules[0]
	if r.Action != "ACCEPT" || r.Proto != "tcp" || r.Dport != "8080" || r.OutIface != "br0" {
		t.Fatalf("rule = %+v", r)
	}
	want := "对自定义链 DOCKER：发往 172.19.0.7/32，不是从网口 br0 进入，从网口 br0 发出，协议 TCP，目的端口 8080 → 放行（允许通过）"
	if r.Description != want {
		t.Fatalf("description = %q\nwant        = %q", r.Description, want)
	}
	if !strings.Contains(describeRule("-A FORWARD -j DOCKER-USER", "FORWARD"), "跳转到自定义链 DOCKER-USER") {
		t.Fatal("FORWARD jump description 不含跳转说明")
	}
	if got := describeRule("-A INPUT -p tcp --dport 22 -j ACCEPT", "INPUT"); got != "对进入本机的流量：协议 TCP，目的端口 22 → 放行（允许通过）" {
		t.Fatalf("got = %q", got)
	}
	if got := describeRule("-A INPUT -s 10.0.0.0/8 -j DROP", "INPUT"); !strings.Contains(got, "丢弃") {
		t.Fatalf("got = %q", got)
	}
	if got := describeRule("-P INPUT DROP", "INPUT"); !strings.Contains(got, "默认丢弃") {
		t.Fatalf("got = %q", got)
	}
}

// TestParseSSOutput 验证 ss -tunapieom --cgroup 解析（skmem、tcpInfo、uid、cgroup、timer、process）。
func TestParseSSOutput(t *testing.T) {
	out := strings.Join([]string{
		"Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port Process",
		"udp   UNCONN 0      0      127.0.0.1:748 0.0.0.0:* users:((\"rpc.statd\",pid=1844,fd=5)) uid:111 ino:22136 sk:1 cgroup:/system.slice/rpc-statd.service timer:(keepalive,39min,0)",
		"\t skmem:(r0,rb212992,t0,tb212992,f0,w0,o0,bl0,d0)",
		"tcp   ESTAB  0      0      127.0.0.1:6800 127.0.0.1:47772 users:((\"MainThread\",pid=1896185,fd=73)) ino:48723504 sk:7019 cgroup:/user.slice/session-3921.scope timer:(timewait,37sec,0)",
		"\t skmem:(r100,rb131072,t0,tb2626560,f0,w0,o0,bl0,d5) ts sack cubic wscale:7,7 rto:219 rtt:18.405/21.707 cwnd:10 bytes_sent:19780",
	}, "\n")
	entries := parseSSOutput(out)
	if len(entries) != 2 {
		t.Fatalf("entries = %d: %+v", len(entries), entries)
	}
	u := entries[0]
	if u.Proto != "udp" || u.RecvQ != 0 || u.Process != `users:(("rpc.statd",pid=1844,fd=5))` || u.UID != "111" {
		t.Fatalf("udp = %+v", u)
	}
	if u.CGroup != "/system.slice/rpc-statd.service" || u.SkMem["rb"] != 212992 || u.SkMem["tb"] != 212992 {
		t.Fatalf("udp cgroup/skmem = %+v", u)
	}
	if u.Timer != "keepalive,39min,0" {
		t.Fatalf("timer = %q", u.Timer)
	}
	tcp := entries[1]
	if tcp.Proto != "tcp" || tcp.State != "ESTAB" || tcp.SkMem["r"] != 100 || tcp.SkMem["d"] != 5 {
		t.Fatalf("tcp = %+v", tcp)
	}
	if !strings.Contains(tcp.TCPInfo, "cubic") || !strings.Contains(tcp.TCPInfo, "wscale:7,7") {
		t.Fatalf("tcpInfo = %q", tcp.TCPInfo)
	}
}

// TestParsePingOutput 验证 iputils 与 busybox 两种 ping 汇总格式解析。
func TestParsePingOutput(t *testing.T) {
	iputils := "PING 192.168.50.1 (192.168.50.1) from 192.168.50.33 enp2s0: 56(84) bytes of data.\n64 bytes from 192.168.50.1: icmp_seq=1 ttl=255 time=0.637 ms\n\n--- 192.168.50.1 ping statistics ---\n2 packets transmitted, 2 received, 0% packet loss, time 1008ms\nrtt min/avg/max/mdev = 0.626/0.630/0.637/0.005 ms"
	p := parsePingOutput(iputils)
	if !p.Reachable || p.Received != 2 || p.Loss != "0" || !strings.Contains(p.LatencyMs, "0.630") {
		t.Fatalf("iputils = %+v", p)
	}
	busybox := "2 packets transmitted, 0 packets received, 100% packet loss"
	p2 := parsePingOutput(busybox)
	if p2.Reachable || p2.Received != 0 || p2.Loss != "100" {
		t.Fatalf("busybox = %+v", p2)
	}
}

// TestCollectPortsParses 验证 collectPorts 调用 runToolCmd 的参数与 source 标记。
func TestCollectPortsParses(t *testing.T) {
	stubRun(t, map[string]string{"ss -tunapieom --cgroup": "Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port\ntcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:((\"sshd\",pid=1,fd=3))\n"}, nil)
	res, err := collectPorts()
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != "ss -tunapieom --cgroup" || len(res.Entries) != 1 || res.Entries[0].Local != "0.0.0.0:22" {
		t.Fatalf("res = %+v", res)
	}
}

// TestSysNetReal 验证本机 /sys/class/net 读取（无 root 也读不到时跳过断言）。
func TestSysNetReal(t *testing.T) {
	if _, err := os.Stat("/sys/class/net/lo"); err != nil {
		t.Skip("no sysfs")
	}
	if v := sysNet("lo", "address"); v == "" {
		t.Fatal("lo address 为空")
	}
}

// TestParseIPAddrJSONAndEnrich 验证 ip -j addr 解析与 enrichIfaces 的 type/sysfs 字段填充。
func TestParseIPAddrJSONAndEnrich(t *testing.T) {
	sysDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(sysDir, "eth0", "statistics"), 0o755)
	_ = os.WriteFile(filepath.Join(sysDir, "eth0", "type"), []byte("1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(sysDir, "eth0", "address"), []byte("aa:bb:cc:dd:ee:ff\n"), 0o644)
	_ = os.WriteFile(filepath.Join(sysDir, "eth0", "statistics", "rx_bytes"), []byte("1234\n"), 0o700)
	oldSys := sysNetRoot
	sysNetRoot = sysDir
	t.Cleanup(func() { sysNetRoot = oldSys })
	raw := `[{"ifindex":2,"ifname":"eth0","flags":["BROADCAST","UP"],"mtu":1500,"operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[{"family":"inet","local":"10.0.0.5","prefixlen":24},{"family":"inet6","local":"fe80::1","prefixlen":64}]}]`
	base, err := parseIPAddrJSON(raw, "eth0")
	if err != nil {
		t.Fatal(err)
	}
	if len(base) != 1 || !base[0].IsDefault || len(base[0].Addresses) != 2 || base[0].Addresses[0] != "10.0.0.5/24" {
		t.Fatalf("base = %+v", base)
	}
	got := enrichIfaces(base)[0]
	if got.Type != "1" || got.RxBytes != "1234" || got.MAC != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("enriched = %+v", got)
	}
}

// TestCollectInterfacesFallbackText 验证 ip -j addr 失败/不可解析时回退 ip -o addr/link 文本解析，并取默认出口。
func TestCollectInterfacesFallbackText(t *testing.T) {
	stubRun(t, map[string]string{
		"ip -o addr show": "1: lo    inet 127.0.0.1/8 scope host lo\\       valid_lft forever preferred_lft forever\n" +
			"2: eth0@if3    inet 10.0.0.5/24 brd 10.0.0.255 scope global eth0\\       valid_lft forever preferred_lft forever\n" +
			"2: eth0@if3    inet6 fe80::1/64 scope link \\       valid_lft forever preferred_lft forever\n",
		"ip -o link show": "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000\\    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n" +
			"2: eth0@if3: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc fq_codel state UP mode DEFAULT group default \\    link/ether aa:bb:cc:dd:ee:ff brd ff:ff:ff:ff:ff:ff\n",
		"ip -o route": "default via 10.0.0.1 dev eth0 proto static metric 100 \n",
	}, map[string]error{"ip -j addr": errors.New("unsupported -j"), "ip -j route": errors.New("unsupported -j")})
	ifaces, defaultDev, err := collectInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	if defaultDev != "eth0" {
		t.Fatalf("defaultDev = %q", defaultDev)
	}
	if len(ifaces) != 2 {
		t.Fatalf("ifaces = %+v", ifaces)
	}
	eth := ifaces[1]
	if eth.Name != "eth0" || eth.State != "UP" || eth.MTU != 1500 || eth.MAC != "aa:bb:cc:dd:ee:ff" ||
		!eth.IsDefault || len(eth.Addresses) != 2 || eth.Addresses[0] != "10.0.0.5/24" {
		t.Fatalf("eth = %+v", eth)
	}
	if len(eth.Flags) != 4 || eth.Flags[0] != "BROADCAST" {
		t.Fatalf("flags = %v", eth.Flags)
	}
}

// TestCollectRoutesFallbackText 验证 ip -j route 失败时回退 ip -o route 文本解析（含网关/网口/协议/metric/src/flags/类型）。
func TestCollectRoutesFallbackText(t *testing.T) {
	stubRun(t, map[string]string{
		"ip -o -s -d route": "unicast default via 192.168.50.1 dev enp2s0 proto static scope global metric 100 \n" +
			"172.17.0.0/16 dev docker0 proto kernel scope link src 172.17.0.1 linkdown \n",
		"ip rule":                 "0:\tfrom all lookup local\n",
		"ip route show table all": "",
	}, map[string]error{"ip -j -s -d route": errors.New("unsupported -j"), "ip -j -s -d -6 route": errors.New("unsupported -j")})
	res, err := collectRoutes()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("entries = %+v", res.Entries)
	}
	e := res.Entries[0]
	if e.Family != "ipv4" || e.Dst != "default" || e.Gateway != "192.168.50.1" || e.Dev != "enp2s0" ||
		e.Type != "unicast" || e.Proto != "static" || e.Scope != "global" || e.Metric != "100" || e.Table != "main" {
		t.Fatalf("entry0 = %+v", e)
	}
	e2 := res.Entries[1]
	if e2.Prefsrc != "172.17.0.1" || len(e2.Flags) != 1 || e2.Flags[0] != "linkdown" {
		t.Fatalf("entry1 = %+v", e2)
	}
}

// TestIsExtraTableRoute 验证其他路由表条目按表名字段过滤（排除 local/main，行尾空格不影响）。
func TestIsExtraTableRoute(t *testing.T) {
	cases := map[string]bool{
		"default via 10.0.0.1 dev eth0 table 100 ":               true,
		"100.64.0.1 dev eth0 table 52":                           true,
		"local 127.0.0.0/8 dev lo table local ":                  false,
		"local 10.0.0.5 dev eth0 table main":                     false,
		"default via 10.0.0.1 dev eth0":                          false,
		"blackhole 10.0.0.0/8 table 200 metric 10":               true,
		"broadcast 10.0.0.255 dev eth0 table local proto kernel": false,
	}
	for line, want := range cases {
		if got := isExtraTableRoute(line); got != want {
			t.Errorf("isExtraTableRoute(%q) = %v, want %v", line, got, want)
		}
	}
}
