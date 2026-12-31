package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Iface 是网口在概览与网口页展示的结构，由 ip -j addr（失败时回退 ip -o）、/sys/class/net 与 ethtool 合成。
type Iface struct {
	Name          string   `json:"name"`
	IfIndex       int      `json:"ifindex"`
	State         string   `json:"state"`
	Flags         []string `json:"flags"`
	MTU           int      `json:"mtu"`
	MAC           string   `json:"mac"`
	Type          string   `json:"type"` // Linux ARPHRD 类型号（/sys/class/net/<if>/type：1=以太网、772=回环等），与 portType 区分
	Addresses     []string `json:"addresses"`
	SpeedMbps     string   `json:"speedMbps"`
	Duplex        string   `json:"duplex"`
	Autoneg       string   `json:"autoneg"`
	PortType      string   `json:"portType"`
	Driver        string   `json:"driver"`
	Link          string   `json:"link"`
	Carrier       string   `json:"carrier"`
	CarrierChange string   `json:"carrierChanges"`
	RxBytes       string   `json:"rxBytes"`
	RxPackets     string   `json:"rxPackets"`
	RxErrors      string   `json:"rxErrors"`
	RxDropped     string   `json:"rxDropped"`
	TxBytes       string   `json:"txBytes"`
	TxPackets     string   `json:"txPackets"`
	TxErrors      string   `json:"txErrors"`
	TxDropped     string   `json:"txDropped"`
	Collisions    string   `json:"collisions"`
	Virtual       []string `json:"virtual"`
	IsDefault     bool     `json:"isDefault"`
}

// ArpEntry 是一条 ARP/邻居表记录。
type ArpEntry struct {
	IP        string `json:"ip"`
	MAC       string `json:"mac"`
	Dev       string `json:"dev"`
	State     string `json:"state"`
	Source    string `json:"source"`
	Used      *int64 `json:"used"`
	Confirmed *int64 `json:"confirmed"`
	Updated   *int64 `json:"updated"`
	Probes    *int64 `json:"probes"`
	Refcnt    *int64 `json:"refcnt"`
	Router    bool   `json:"router"`
}

// RouteEntry 是一条路由记录。
type RouteEntry struct {
	Family  string   `json:"family"`
	Dst     string   `json:"dst"`
	Gateway string   `json:"gateway"`
	Dev     string   `json:"dev"`
	Type    string   `json:"type"`
	Proto   string   `json:"proto"`
	Scope   string   `json:"scope"`
	Metric  string   `json:"metric"`
	Prefsrc string   `json:"prefsrc"`
	Flags   []string `json:"flags"`
	Used    *int64   `json:"used"`
	Expires *int64   `json:"expires"`
	MTU     *int64   `json:"mtu"`
	Table   string   `json:"table"`
}

// RoutesResult 是路由接口返回：路由条目、策略规则（ip rule）与其他路由表条目。
type RoutesResult struct {
	Entries     []RouteEntry `json:"entries"`
	Rules       []string     `json:"rules"`
	ExtraTables []string     `json:"extraTables"`
}

// FirewallRule 是解析后的一条 iptables 规则；描述字段为中文功能说明。
type FirewallRule struct {
	Chain       string `json:"chain"`
	Rule        string `json:"rule"`
	Action      string `json:"action"`
	Proto       string `json:"proto"`
	Dport       string `json:"dport"`
	Sport       string `json:"sport"`
	Src         string `json:"src"`
	Dst         string `json:"dst"`
	InIface     string `json:"inIface"`
	OutIface    string `json:"outIface"`
	Description string `json:"description"`
}

// FirewallChain 是一个链及其规则、默认策略与是否内置链。
type FirewallChain struct {
	Name    string         `json:"name"`
	Policy  string         `json:"policy"`
	Builtin bool           `json:"builtin"`
	Rules   []FirewallRule `json:"rules"`
}

// FirewallResult 是防火墙接口返回。
type FirewallResult struct {
	Source string          `json:"source"`
	Chains []FirewallChain `json:"chains"`
}

// PortEntry 是一条 TCP/UDP 监听或连接记录（来自 ss -tunapieom --cgroup）。
type PortEntry struct {
	Proto   string           `json:"proto"`
	State   string           `json:"state"`
	RecvQ   int              `json:"recvq"`
	SendQ   int              `json:"sendq"`
	Local   string           `json:"local"`
	Peer    string           `json:"peer"`
	Process string           `json:"process"`
	UID     string           `json:"uid"`
	Ino     string           `json:"ino"`
	Sk      string           `json:"sk"`
	CGroup  string           `json:"cgroup"`
	Timer   string           `json:"timer"`
	TCPInfo string           `json:"tcpInfo"`
	SkMem   map[string]int64 `json:"skmem"`
}

// PortsResult 是端口接口返回。
type PortsResult struct {
	Source  string      `json:"source"`
	Entries []PortEntry `json:"entries"`
}

// readFileString 读取文件内容并去除首尾空白，失败返回空串。
func readFileString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// sysNetRoot 是 sysfs 网口目录的根路径；变量而非常量，仅便于单测指向临时目录。
var sysNetRoot = "/sys/class/net"

// sysNet 读取 /sys/class/net/<iface>/<file>。
func sysNet(iface, file string) string {
	return readFileString(filepath.Join(sysNetRoot, iface, file))
}

// ethtoolInfo 执行 ethtool <iface>，解析速率/双工/自协商/端口/链路检测字段。
func ethtoolInfo(iface string) map[string]string {
	res := map[string]string{}
	if !toolAvailable("ethtool") {
		return res
	}
	out, _, err := runToolCmd(nil, "ethtool", iface)
	if err != nil {
		return res
	}
	return parseEthtool(out)
}

// parseEthtool 解析 ethtool <iface> 的文本输出为 key/value（speed/duplex/autoneg/port/link）。
func parseEthtool(out string) map[string]string {
	res := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Speed:"):
			res["speed"] = strings.TrimSpace(strings.TrimPrefix(line, "Speed:"))
		case strings.HasPrefix(line, "Duplex:"):
			res["duplex"] = strings.TrimSpace(strings.TrimPrefix(line, "Duplex:"))
		case strings.HasPrefix(line, "Auto-negotiation:"):
			res["autoneg"] = strings.TrimSpace(strings.TrimPrefix(line, "Auto-negotiation:"))
		case strings.HasPrefix(line, "Port:"):
			res["port"] = strings.TrimSpace(strings.TrimPrefix(line, "Port:"))
		case strings.HasPrefix(line, "Link detected:"):
			res["link"] = strings.TrimSpace(strings.TrimPrefix(line, "Link detected:"))
		}
	}
	return res
}

// cleanSpeed 把 ethtool 的 "100Mb/s" 或 sysfs 的 "100" 统一成 Mbps 数字串；未知返回空。
func cleanSpeed(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.Contains(v, "Unknown") {
		return ""
	}
	v = strings.TrimSuffix(v, "Mb/s")
	return v
}

// driverName 从 <sysNetRoot>/<iface>/device/driver 符号链接取驱动名，失败返回空。
// 走 sysNetRoot 测试接缝（与 sysNet/enrichIfaces 的其它 sysfs 读取一致），单测可指向临时目录。
func driverName(iface string) string {
	target, err := os.Readlink(filepath.Join(sysNetRoot, iface, "device", "driver"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// collectInterfaces 采集网口列表与默认出口网口：优先 ip -j addr；失败时回退解析 ip -o addr/link 文本。
func collectInterfaces() ([]Iface, string, error) {
	defaultDev := ""
	if routeOut, _, err := runToolCmd(nil, "ip", "-j", "route"); err == nil {
		defaultDev = parseDefaultDev(routeOut)
	} else if textOut, _, terr := runToolCmd(nil, "ip", "-o", "route"); terr == nil {
		// ip -j 不可用时默认出口也从 ip -o route 文本取，避免默认网口标记丢失。
		defaultDev = parseDefaultDevText(textOut)
	}
	out, _, err := runToolCmd(nil, "ip", "-j", "addr")
	if err == nil {
		if ifaces, perr := parseIPAddrJSON(out, defaultDev); perr == nil {
			return enrichIfaces(ifaces), defaultDev, nil
		}
	}
	// 回退：部分板端 iproute2 版本不支持 -j，改用 `ip -o addr show` + `ip -o link show` 文本解析。
	ifaces, ferr := collectInterfacesText(defaultDev)
	if ferr != nil {
		if err != nil {
			return nil, defaultDev, fmt.Errorf("读取网口失败：%w", err)
		}
		return nil, defaultDev, ferr
	}
	return enrichIfaces(ifaces), defaultDev, nil
}

// parseIPAddrJSON 解析 ip -j addr 输出为 Iface 基础字段（尚未补 sysfs/ethtool 扩展字段）。
func parseIPAddrJSON(out, defaultDev string) ([]Iface, error) {
	var raw []struct {
		IfIndex   int      `json:"ifindex"`
		IfName    string   `json:"ifname"`
		Flags     []string `json:"flags"`
		MTU       int      `json:"mtu"`
		Operstate string   `json:"operstate"`
		Address   string   `json:"address"`
		AddrInfo  []struct {
			Family    string `json:"family"`
			Local     string `json:"local"`
			Prefixlen int    `json:"prefixlen"`
		} `json:"addr_info"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, fmt.Errorf("解析 ip -j addr 失败：%w", err)
	}
	result := make([]Iface, 0, len(raw))
	for _, r := range raw {
		item := Iface{
			Name: r.IfName, IfIndex: r.IfIndex, State: r.Operstate, Flags: r.Flags, MTU: r.MTU,
			MAC: r.Address, IsDefault: r.IfName == defaultDev,
		}
		for _, a := range r.AddrInfo {
			if a.Family == "inet" || a.Family == "inet6" {
				item.Addresses = append(item.Addresses, fmt.Sprintf("%s/%d", a.Local, a.Prefixlen))
			}
		}
		result = append(result, item)
	}
	return result, nil
}

// collectInterfacesText 用 ip -o addr show 与 ip -o link show 文本盲解析网口基础字段。
// 两条命令都失败才返回错误；仅其中一条可用时仍返回已解析到的部分字段。
func collectInterfacesText(defaultDev string) ([]Iface, error) {
	addrOut, _, aerr := runToolCmd(nil, "ip", "-o", "addr", "show")
	linkOut, _, lerr := runToolCmd(nil, "ip", "-o", "link", "show")
	if aerr != nil && lerr != nil {
		return nil, fmt.Errorf("读取网口失败：%v", aerr)
	}
	byName := map[string]*Iface{}
	order := []string{}
	get := func(name string, idx int) *Iface {
		if it, ok := byName[name]; ok {
			return it
		}
		it := &Iface{Name: name, IfIndex: idx}
		byName[name] = it
		order = append(order, name)
		return it
	}
	if aerr == nil {
		parseIPAddrText(addrOut, get)
	}
	if lerr == nil {
		parseIPLinkText(linkOut, get)
	}
	if len(order) == 0 {
		// 命令成功但没有任何网口输出视为失败，避免上层把「空列表」当成「没有已知网口」而误拒绝诊断请求。
		return nil, fmt.Errorf("读取网口失败：ip -o 输出为空")
	}
	res := make([]Iface, 0, len(order))
	for _, n := range order {
		it := *byName[n]
		it.IsDefault = n == defaultDev
		res = append(res, it)
	}
	return res, nil
}

// parseIPAddrText 解析 ip -o addr show 文本行：`2: enp2s0    inet 192.168.50.33/24 ...`。
// 网口名后可能带 `@父网口`（如 veth@if1），解析时去掉 @ 后缀。
func parseIPAddrText(out string, get func(name string, idx int) *Iface) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.ReplaceAll(line, "\\", " "))
		if len(f) < 4 || !strings.HasSuffix(f[0], ":") {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimSuffix(f[0], ":"))
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(f[1], ":")
		if i := strings.Index(name, "@"); i > 0 {
			name = name[:i]
		}
		family := f[2]
		if family != "inet" && family != "inet6" {
			continue
		}
		item := get(name, idx)
		item.Addresses = append(item.Addresses, f[3])
	}
}

// parseIPLinkText 解析 ip -o link show 文本行：`2: enp2s0: <BROADCAST,...,UP> mtu 1500 ... state UP ... link/ether <mac>`。
// 用于回退时补充 state/flags/mtu/MAC。
func parseIPLinkText(out string, get func(name string, idx int) *Iface) {
	for _, line := range strings.Split(out, "\n") {
		clean := strings.ReplaceAll(line, "\\", " ")
		f := strings.Fields(clean)
		if len(f) < 3 || !strings.HasSuffix(f[0], ":") {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimSuffix(f[0], ":"))
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(strings.TrimSuffix(f[1], ":"), "@if0")
		if i := strings.Index(name, "@"); i > 0 {
			name = name[:i]
		}
		item := get(name, idx)
		for i := 2; i < len(f); i++ {
			switch {
			case strings.HasPrefix(f[i], "<") && strings.HasSuffix(f[i], ">"):
				flags := strings.TrimSuffix(strings.TrimPrefix(f[i], "<"), ">")
				if flags != "" {
					item.Flags = strings.Split(flags, ",")
				}
			case f[i] == "mtu" && i+1 < len(f):
				item.MTU, _ = strconv.Atoi(f[i+1])
			case f[i] == "state" && i+1 < len(f):
				item.State = f[i+1]
			case f[i] == "link/ether" && i+1 < len(f):
				item.MAC = f[i+1]
			}
		}
	}
}

// enrichIfaces 为网口列表补充 /sys/class/net、ethtool 与虚拟设备信息。
func enrichIfaces(raw []Iface) []Iface {
	result := make([]Iface, 0, len(raw))
	for _, base := range raw {
		r := base
		eth := ethtoolInfo(r.Name)
		item := Iface{
			Name: r.Name, IfIndex: r.IfIndex, State: r.State, Flags: r.Flags, MTU: r.MTU,
			MAC: r.MAC, Addresses: r.Addresses, IsDefault: r.IsDefault,
			Type:          sysNet(r.Name, "type"),
			SpeedMbps:     cleanSpeed(firstNonEmpty(eth["speed"], sysNet(r.Name, "speed"))),
			Duplex:        firstNonEmpty(eth["duplex"], sysNet(r.Name, "duplex")),
			Autoneg:       eth["autoneg"],
			PortType:      eth["port"],
			Driver:        driverName(r.Name),
			Link:          eth["link"],
			Carrier:       sysNet(r.Name, "carrier"),
			CarrierChange: sysNet(r.Name, "carrier_changes"),
			RxBytes:       sysNet(r.Name, "statistics/rx_bytes"),
			RxPackets:     sysNet(r.Name, "statistics/rx_packets"),
			RxErrors:      sysNet(r.Name, "statistics/rx_errors"),
			RxDropped:     sysNet(r.Name, "statistics/rx_dropped"),
			TxBytes:       sysNet(r.Name, "statistics/tx_bytes"),
			TxPackets:     sysNet(r.Name, "statistics/tx_packets"),
			TxErrors:      sysNet(r.Name, "statistics/tx_errors"),
			TxDropped:     sysNet(r.Name, "statistics/tx_dropped"),
			Collisions:    sysNet(r.Name, "statistics/collisions"),
		}
		for _, vf := range []struct {
			name string
			dir  string
		}{{"bond", "bonding"}, {"bridge", "bridge"}, {"vlan", "vlan_parent"}, {"wireless", "wireless"}} {
			if _, err := os.Stat(filepath.Join(sysNetRoot, r.Name, vf.dir)); err == nil {
				item.Virtual = append(item.Virtual, vf.name)
			}
		}
		result = append(result, item)
	}
	return result
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// parseDefaultDev 从 ip -j route 中找出 default 路由的网口。
func parseDefaultDev(routeJSON string) string {
	var routes []struct {
		Dst     string `json:"dst"`
		Gateway string `json:"gateway"`
		Dev     string `json:"dev"`
		Family  string `json:"family"`
	}
	if json.Unmarshal([]byte(routeJSON), &routes) != nil {
		return ""
	}
	for _, r := range routes {
		if r.Dst == "default" && (r.Family == "" || r.Family == "inet") {
			return r.Dev
		}
	}
	return ""
}

// parseDefaultDevText 从 ip -o route 文本中找出 default 路由的网口（ip -j 不可用时的回退）。
func parseDefaultDevText(out string) string {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		// 形如 `default via 192.168.50.1 dev enp2s0 proto static metric 100`。
		if len(f) < 4 || (f[0] != "default" && f[1] != "default") {
			continue
		}
		for i := 0; i < len(f)-1; i++ {
			if f[i] == "dev" {
				return f[i+1]
			}
		}
	}
	return ""
}

// collectARP 优先解析 ip -j -s neigh，失败时回退 arp -n。
func collectARP() ([]ArpEntry, string, error) {
	out, _, err := runToolCmd(nil, "ip", "-j", "-s", "neigh")
	if err == nil {
		entries, perr := parseNeighJSON(out)
		if perr == nil {
			return entries, "ip neigh", nil
		}
	}
	return collectARPFromArp()
}

// parseNeighJSON 解析 ip -j -s neigh 输出。
func parseNeighJSON(out string) ([]ArpEntry, error) {
	var raw []struct {
		Dst       string   `json:"dst"`
		Dev       string   `json:"dev"`
		Lladdr    string   `json:"lladdr"`
		State     []string `json:"state"`
		Used      *int64   `json:"used"`
		Confirmed *int64   `json:"confirmed"`
		Updated   *int64   `json:"updated"`
		Probes    *int64   `json:"probes"`
		Refcnt    *int64   `json:"refcnt"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, err
	}
	res := make([]ArpEntry, 0, len(raw))
	for _, r := range raw {
		state := "NONE"
		if len(r.State) > 0 {
			state = strings.Join(r.State, ",")
		}
		res = append(res, ArpEntry{
			IP: r.Dst, MAC: r.Lladdr, Dev: r.Dev, State: state, Source: "ip neigh",
			Used: r.Used, Confirmed: r.Confirmed, Updated: r.Updated, Probes: r.Probes, Refcnt: r.Refcnt,
			Router: strings.Contains(state, "router"),
		})
	}
	return res, nil
}

// collectARPFromArp 回退解析 arp -n 输出。
func collectARPFromArp() ([]ArpEntry, string, error) {
	out, _, err := runToolCmd(nil, "arp", "-n")
	if err != nil {
		return nil, "arp -n", err
	}
	return parseArpOutput(out), "arp -n", nil
}

// parseArpOutput 解析 arp -n 的文本表格（Address HWtype HWaddress Flags Mask Iface）。
func parseArpOutput(out string) []ArpEntry {
	var res []ArpEntry
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		// arp -n 行：Address HWtype HWaddress Flags Mask Iface（Flags 为 C/CM 等标记）。
		if len(f) < 5 || !strings.Contains(f[0], ".") || strings.HasPrefix(f[0], "Address") {
			continue
		}
		state := "STALE"
		if strings.Contains(f[4], "C") || strings.Contains(f[3], "C") {
			state = "REACHABLE"
		}
		dev := f[len(f)-1]
		res = append(res, ArpEntry{IP: f[0], MAC: f[2], State: state, Dev: dev, Source: "arp -n"})
	}
	return res
}

// collectRoutes 用 ip -j -s -d route 读取 IPv4/IPv6 路由表（失败时回退 ip -o -s -d route 文本），
// 并补充 ip rule 与 table all。
func collectRoutes() (RoutesResult, error) {
	res := RoutesResult{}
	for _, fam := range []string{"ipv4", "ipv6"} {
		args := []string{"-j", "-s", "-d", "route"}
		if fam == "ipv6" {
			args = []string{"-j", "-s", "-d", "-6", "route"}
		}
		parsed := false
		if out, _, err := runToolCmd(nil, "ip", args...); err == nil {
			var raw []map[string]any
			if json.Unmarshal([]byte(out), &raw) == nil {
				parsed = true
				for _, m := range raw {
					res.Entries = append(res.Entries, RouteEntry{
						Family: fam, Dst: strVal(m["dst"]), Gateway: strVal(m["gateway"]), Dev: strVal(m["dev"]),
						Type: firstNonEmpty(strVal(m["type"]), "unicast"), Proto: strVal(m["protocol"]),
						Scope: strVal(m["scope"]), Metric: strVal(m["metric"]), Prefsrc: strVal(m["prefsrc"]),
						Flags: strSlice(m["flags"]), Used: intPtr(m["used"]), Expires: intPtr(m["expires"]),
						MTU: intPtr(m["mtu"]), Table: "main",
					})
				}
			}
		}
		if parsed {
			continue
		}
		// 回退：iproute2 不支持 -j 时解析 `ip -o -s -d [-6] route` 的文本行。
		textArgs := []string{"-o", "-s", "-d", "route"}
		if fam == "ipv6" {
			textArgs = []string{"-o", "-s", "-d", "-6", "route"}
		}
		if textOut, _, err := runToolCmd(nil, "ip", textArgs...); err == nil {
			for _, e := range parseRouteText(textOut, fam) {
				res.Entries = append(res.Entries, e)
			}
		}
	}
	if out, _, err := runToolCmd(nil, "ip", "rule"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				res.Rules = append(res.Rules, s)
			}
		}
	}
	if out, _, err := runToolCmd(nil, "ip", "route", "show", "table", "all"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if s := strings.TrimSpace(line); isExtraTableRoute(s) {
				res.ExtraTables = append(res.ExtraTables, s)
			}
		}
	}
	if len(res.Entries) == 0 && len(res.Rules) == 0 {
		return res, errors.New("读取路由表失败")
	}
	return res, nil
}

// isExtraTableRoute 判断 `ip route show table all` 的一行是否属于「其他路由表」：
// 要求含 `table <名>` 且表名不是 local / main（主表与本地表已由 entries 展示）。
// 按字段判断而不是子串匹配，避免行尾空格或 `table local` 收尾时漏判。
func isExtraTableRoute(line string) bool {
	f := strings.Fields(line)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "table" {
			return f[i+1] != "local" && f[i+1] != "main"
		}
	}
	return false
}

// parseRouteText 解析 ip -o [-6] [-s] -d route 的文本行，例如：
// `unicast default via 192.168.50.1 dev enp2s0 proto static scope global metric 100 \    linkdown`。
// 仅解析首行字段（续行的 cache 统计不展开），type 缺省为 unicast、table 固定 main。
func parseRouteText(out, family string) []RouteEntry {
	var res []RouteEntry
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.ReplaceAll(line, "\\", " "))
		if len(f) < 2 {
			continue
		}
		e := RouteEntry{Family: family, Type: "unicast", Table: "main"}
		i := 0
		// 可选的路由类型前缀（unicast/local/blackhole/unreachable/prohibit/throw/multicast/anycast/nat）。
		switch f[0] {
		case "unicast", "local", "broadcast", "multicast", "unreachable", "blackhole", "prohibit", "throw", "anycast", "nat":
			e.Type = f[0]
			i = 1
		}
		if i >= len(f) {
			continue
		}
		e.Dst = f[i]
		i++
		for ; i < len(f); i++ {
			switch f[i] {
			case "via", "dev", "proto", "scope", "metric", "src", "mtu", "table":
				if i+1 < len(f) {
					val := f[i+1]
					switch f[i] {
					case "via":
						e.Gateway = val
					case "dev":
						e.Dev = val
					case "proto":
						e.Proto = val
					case "scope":
						e.Scope = val
					case "metric":
						e.Metric = val
					case "src":
						e.Prefsrc = val
					case "mtu":
						if n, err := strconv.ParseInt(val, 10, 64); err == nil {
							e.MTU = &n
						}
					case "table":
						e.Table = val
					}
					i++
				}
			case "linkdown", "pervasive", "dead":
				// 无值标记归入 flags，供页面 linkdown 统计与着色。
				e.Flags = append(e.Flags, f[i])
			}
		}
		res = append(res, e)
	}
	return res
}

// strVal 把 JSON 任意值转成字符串。
func strVal(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

// strSlice 把 JSON 数组值转成字符串切片。
func strSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		out = append(out, strVal(it))
	}
	return out
}

// intPtr 把 JSON 数值转换为 int64 指针（缺失返回 nil）。
func intPtr(v any) *int64 {
	f, ok := v.(float64)
	if !ok {
		return nil
	}
	n := int64(f)
	return &n
}

// collectFirewall 用 iptables -S 读取规则，并按链聚合，同时为每条规则生成中文说明。
func collectFirewall() (FirewallResult, error) {
	out, errOut, err := runToolCmd(nil, "iptables", "-S")
	if err != nil {
		return FirewallResult{}, fmt.Errorf("iptables -S 失败：%v；%s", err, strings.TrimSpace(errOut))
	}
	chains := parseIptablesS(out)
	return FirewallResult{Source: "iptables -S", Chains: chains}, nil
}

// parseIptablesS 解析 iptables -S 输出为链/规则结构（不含中文说明之外的业务逻辑）。
func parseIptablesS(out string) []FirewallChain {
	var chains []FirewallChain
	idx := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		switch f[0] {
		case "-P":
			if len(f) >= 3 {
				chains = append(chains, FirewallChain{Name: f[1], Policy: f[2], Builtin: true})
				idx[f[1]] = len(chains) - 1
			}
		case "-N":
			if len(f) >= 2 {
				chains = append(chains, FirewallChain{Name: f[1]})
				idx[f[1]] = len(chains) - 1
			}
		case "-A":
			if len(f) < 2 {
				continue
			}
			chain := f[1]
			if _, ok := idx[chain]; !ok {
				chains = append(chains, FirewallChain{Name: chain})
				idx[chain] = len(chains) - 1
			}
			rule := parseFirewallRule(line, chain)
			chains[idx[chain]].Rules = append(chains[idx[chain]].Rules, rule)
		}
	}
	return chains
}

// parseFirewallRule 解析单条 -A 规则的动作与匹配条件，并生成中文说明。
func parseFirewallRule(line, chain string) FirewallRule {
	f := strings.Fields(line)
	r := FirewallRule{Chain: chain, Rule: line}
	get := func(flag string) string {
		for i := 0; i < len(f)-1; i++ {
			if f[i] == flag && (i == 0 || f[i-1] != "!") {
				return f[i+1]
			}
		}
		return ""
	}
	for i := 2; i < len(f)-1; i++ {
		if f[i] == "-j" || f[i] == "-g" {
			r.Action = f[i+1]
			break
		}
	}
	r.Proto = get("-p")
	r.Dport = get("--dport")
	r.Sport = get("--sport")
	r.Src = get("-s")
	r.Dst = get("-d")
	r.InIface = get("-i")
	r.OutIface = get("-o")
	r.Description = describeRule(line, chain)
	return r
}

// describeRule 把 iptables -S 规则翻译成中文功能说明：
// 链上下文（进入本机/经过本机转发/本机发出/自定义链）+ 匹配条件（协议、端口、地址、网口、否定）
// + 目标动作（放行/丢弃/拒绝/日志/NAT/返回/跳转自定义链）。不熟悉 iptables 的用户也能看懂。
func describeRule(rule, chain string) string {
	f := strings.Fields(rule)
	if len(f) == 0 {
		return rule
	}
	if f[0] == "-P" && len(f) >= 3 {
		return "链 " + f[1] + " 的默认策略：默认" + actionText(f[2]) + "（" + f[1] + "）"
	}
	if f[0] == "-N" && len(f) >= 2 {
		return "新建自定义链 " + f[1]
	}
	if f[0] != "-A" || len(f) < 2 {
		return rule
	}
	chain = f[1]
	actionIdx := -1
	for i := 2; i < len(f); i++ {
		if f[i] == "-j" || f[i] == "-g" {
			actionIdx = i
			break
		}
	}
	matchEnd := len(f)
	if actionIdx > 0 {
		matchEnd = actionIdx
	}
	parts := describeMatches(f[2:matchEnd])
	action := ""
	if actionIdx >= 0 && actionIdx+1 < len(f) {
		target := f[actionIdx+1]
		if target == "ACCEPT" || target == "DROP" || target == "REJECT" || target == "LOG" ||
			target == "RETURN" || target == "MASQUERADE" || target == "SNAT" || target == "DNAT" ||
			target == "MARK" || target == "QUEUE" {
			action = actionText(target)
		} else {
			action = "跳转到自定义链 " + target
		}
	}
	ctx := chainContext(chain)
	cond := strings.Join(parts, "，")
	switch {
	case cond != "" && action != "":
		return "对" + ctx + "：" + cond + " → " + action
	case cond != "":
		return "对" + ctx + "：" + cond
	case action != "":
		return "对" + ctx + "：" + action
	default:
		return "链 " + chain + " 的规则"
	}
}

// chainContext 返回链的中文上下文描述。
func chainContext(chain string) string {
	switch chain {
	case "INPUT":
		return "进入本机的流量"
	case "FORWARD":
		return "经过本机转发的流量"
	case "OUTPUT":
		return "本机发出的流量"
	default:
		return "自定义链 " + chain
	}
}

// actionText 返回目标/策略动作的中文说明。
func actionText(a string) string {
	switch a {
	case "ACCEPT":
		return "放行（允许通过）"
	case "DROP":
		return "丢弃（静默丢弃，不回复）"
	case "REJECT":
		return "拒绝（回复拒绝信息）"
	case "LOG":
		return "记录日志"
	case "MASQUERADE":
		return "源地址伪装（NAT）"
	case "SNAT":
		return "源地址转换"
	case "DNAT":
		return "目的地址转换"
	case "RETURN":
		return "结束本链，返回上级链"
	case "MARK":
		return "打标记"
	case "QUEUE":
		return "送入队列"
	default:
		return a
	}
}

// describeMatches 解析匹配条件 token 序列为中文描述列表（支持 ! 否定前缀）。
func describeMatches(m []string) []string {
	var parts []string
	for i := 0; i < len(m); i++ {
		k := m[i]
		if k == "-m" {
			i++ // 跳过匹配模块名（-m tcp、-m conntrack 等）
			continue
		}
		if k == "!" {
			continue // 否定标记，由后续条件读取 m[i-1]=="!" 处理
		}
		neg := i > 0 && m[i-1] == "!"
		val := ""
		if i+1 < len(m) {
			val = m[i+1]
		}
		switch k {
		case "-p":
			parts = append(parts, "协议 "+protoText(val))
			i++
		case "--dport":
			parts = append(parts, "目的端口 "+val)
			i++
		case "--sport":
			parts = append(parts, "源端口 "+val)
			i++
		case "-d":
			if neg {
				parts = append(parts, "不是发往 "+val)
			} else {
				parts = append(parts, "发往 "+val)
			}
			i++
		case "-s":
			if neg {
				parts = append(parts, "源地址不是 "+val)
			} else {
				parts = append(parts, "源地址 "+val)
			}
			i++
		case "-i":
			if neg {
				parts = append(parts, "不是从网口 "+val+" 进入")
			} else {
				parts = append(parts, "从网口 "+val+" 进入")
			}
			i++
		case "-o":
			if neg {
				parts = append(parts, "不是从网口 "+val+" 发出")
			} else {
				parts = append(parts, "从网口 "+val+" 发出")
			}
			i++
		case "--state", "--ctstate":
			parts = append(parts, "连接状态 "+val)
			i++
		}
	}
	return parts
}

// protoText 返回协议中文名（TCP/UDP/ICMP 等）。
func protoText(p string) string {
	switch p {
	case "tcp":
		return "TCP"
	case "udp":
		return "UDP"
	case "icmp":
		return "ICMP"
	default:
		return p
	}
}

// collectPorts 用 ss -tunapieom --cgroup 读取全部 TCP/UDP 监听与连接。
// 无 root 时进程名/uid/cgroup 可能缺失，不视为失败。
func collectPorts() (PortsResult, error) {
	args := []string{"-tunapieom", "--cgroup"}
	out, errOut, err := runToolCmd(nil, "ss", args...)
	if err != nil {
		// 降级：不带进程信息再试一次（部分环境权限不足时仍可列出套接字）。
		out2, errOut2, err2 := runToolCmd(nil, "ss", "-tunapiem")
		if err2 != nil {
			return PortsResult{}, fmt.Errorf("ss 失败：%v；%s", err, strings.TrimSpace(firstNonEmpty(errOut, errOut2)))
		}
		out = out2
	}
	return PortsResult{Source: "ss -tunapieom --cgroup", Entries: parseSSOutput(out)}, nil
}

// parseSSOutput 解析 ss -tunapieom --cgroup 输出（主行 + 缩进的续行）。
// 续行可能是 skmem:(...) 或 skmem 同行附带的 tcpInfo 文本。
func parseSSOutput(out string) []PortEntry {
	var res []PortEntry
	var cur *PortEntry
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "  ") {
			txt := strings.TrimSpace(line)
			if cur == nil || txt == "" {
				continue
			}
			if m := regexSkMem(txt); m != "" {
				cur.SkMem = parseSkMem(m)
				if idx := strings.Index(txt, ")"); idx >= 0 {
					if rest := strings.TrimSpace(txt[idx+1:]); rest != "" {
						cur.TCPInfo = rest
					}
				}
				continue
			}
			if cur.TCPInfo != "" {
				cur.TCPInfo += " " + txt
			} else {
				cur.TCPInfo = txt
			}
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 || f[0] == "Netid" {
			continue
		}
		recvq, _ := strconv.Atoi(f[2])
		sendq, _ := strconv.Atoi(f[3])
		rest := line
		// 从第 5 列（对端地址）之后取剩余列作为进程/扩展字段。
		for _, tok := range []string{f[0], f[1], f[2], f[3], f[4], f[5]} {
			if idx := strings.Index(rest, tok); idx >= 0 {
				rest = rest[idx+len(tok):]
				rest = strings.TrimLeft(rest, " \t")
			}
		}
		p := PortEntry{Proto: f[0], State: f[1], RecvQ: recvq, SendQ: sendq, Local: f[4], Peer: f[5]}
		p.Process = extractProcess(rest)
		p.UID = extractKV(rest, "uid")
		p.Ino = extractKV(rest, "ino")
		p.Sk = extractKV(rest, "sk")
		p.CGroup = extractKV(rest, "cgroup")
		p.Timer = extractTimer(rest)
		res = append(res, p)
		cur = &res[len(res)-1]
	}
	return res
}

// regexSkMem 取 skmem:(...) 里的内容（r0,rb212992,...）。
func regexSkMem(txt string) string {
	const marker = "skmem:("
	i := strings.Index(txt, marker)
	if i < 0 {
		return ""
	}
	start := i + len(marker)
	if j := strings.Index(txt[start:], ")"); j >= 0 {
		return txt[start : start+j]
	}
	return ""
}

// parseSkMem 解析 skmem 明细为 r/rb/t/tb/f/w/o/bl/d 字段。
func parseSkMem(s string) map[string]int64 {
	res := map[string]int64{}
	for _, kv := range strings.Split(s, ",") {
		kv = strings.TrimSpace(kv)
		if kv == "" {
			continue
		}
		i := 0
		for i < len(kv) && kv[i] >= 'a' && kv[i] <= 'z' {
			i++
		}
		if i == 0 || i >= len(kv) {
			continue
		}
		n, err := strconv.ParseInt(kv[i:], 10, 64)
		if err == nil {
			res[kv[:i]] = n
		}
	}
	return res
}

// extractProcess 从剩余列取 users:(("name",pid=..,fd=..))。
func extractProcess(rest string) string {
	i := strings.Index(rest, "users:")
	if i < 0 {
		return ""
	}
	// 括号配对取到 users:(...) 结束。
	depth := 0
	for j := i; j < len(rest); j++ {
		switch rest[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return strings.TrimSpace(rest[i : j+1])
			}
		}
	}
	return strings.TrimSpace(rest[i:])
}

// extractKV 从剩余列取 key:value 的值（如 uid:111、cgroup:/system.slice/xx.service）。
func extractKV(rest, key string) string {
	marker := key + ":"
	i := strings.Index(rest, marker)
	if i < 0 {
		return ""
	}
	start := i + len(marker)
	end := start
	for end < len(rest) && rest[end] != ' ' && rest[end] != '\t' {
		end++
	}
	return rest[start:end]
}

// extractTimer 从剩余列取 timer:(kind,time,retrans)。
func extractTimer(rest string) string {
	const marker = "timer:("
	i := strings.Index(rest, marker)
	if i < 0 {
		return ""
	}
	start := i + len(marker)
	if j := strings.Index(rest[start:], ")"); j >= 0 {
		return rest[start : start+j]
	}
	return ""
}
