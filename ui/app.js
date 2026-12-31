'use strict';
// ffos 网络工具应用前端脚本（纯原生 JS，无构建链）。
// 结构：状态与工具函数 -> 各页签渲染 -> 诊断下拉与执行 -> 页签切换与初始化。
// 所有 API 均使用相对路径（api/...），适配 /apps/com.ffos.net-tools/ 子路径部署。

// 当前页签与筛选/检索状态（由各页签渲染函数读取并触发重渲染）。
let state = {
  tab: 'overview',
  interfaces: {q: ''}, arp: {q: '', stateVal: 'all'}, routes: {q: '', family: 'all'},
  firewall: {q: '', chain: 'all', action: 'all'}, ports: {q: '', proto: 'all', stateVal: 'all'}
};

// 缓存最近一次接口拉取结果（页签切换/筛选重渲染复用，避免重复请求）。
const DATA = {
  overview: null, interfaces: null, arp: null, routes: null, firewall: null, ports: null,
  tools: null, health: null
};

// 工具元数据（与后端白名单一致；服务端 /api/health 可提供可用性）。
const TOOLS = [
  {id: 'ping', name: 'Ping', desc: 'ICMP 连通性测试；可指定网口或源地址', ifaceCap: '支持指定网口', fields: ['target', 'iface']},
  {id: 'arping', name: 'ARPING', desc: '二层 ARP 级别探测目标是否在同一链路存活', ifaceCap: '支持指定网口', fields: ['target', 'iface']},
  {id: 'mtr', name: 'MTR', desc: '逐跳路由与丢包统计（报告模式）', ifaceCap: '支持指定网口', fields: ['target', 'iface']},
  {id: 'tracepath', name: 'Tracepath', desc: '逐跳路径探测（不依赖 raw socket）', ifaceCap: '不支持指定网口', fields: ['target']},
  {id: 'traceroute', name: 'Traceroute', desc: '逐跳路径探测（基于 UDP/ICMP，需 root）', ifaceCap: '支持指定网口', fields: ['target', 'iface']},
  {id: 'tcping', name: 'TCP 端口探测', desc: 'TCP 连接测试（Go 标准库直连，可绑定网口源地址）', ifaceCap: '可绑定指定网口', fields: ['target', 'port', 'iface']},
  {id: 'nc', name: 'nc（netcat）', desc: 'TCP/UDP 端口连通测试', ifaceCap: '可指定源地址（网口）', fields: ['target', 'port', 'iface']},
  {id: 'dig', name: 'dig', desc: 'DNS 解析测试（可指定 DNS 服务器与网口源地址）', ifaceCap: '可指定源地址（网口）', fields: ['target', 'dns', 'iface']},
  {id: 'curl', name: 'curl', desc: 'HTTP(S) 访问测试（可指定网口/连接超时）', ifaceCap: '支持指定网口', fields: ['url', 'iface']}
];

// $ 按 id 取元素；esc 做 HTML 转义防止数据注入页面（含单引号，属性与文本均安全）。
const $ = id => document.getElementById(id);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'}[c]));

// api 发起 GET 请求并解析 JSON；非 2xx 抛出错误（含服务端错误信封 message）。
async function api(url) {
  const resp = await fetch(url, {credentials: 'same-origin'});
  let data = null;
  try { data = await resp.json(); } catch (e) { data = null; }
  if (!resp.ok) {
    const msg = (data && data.error && (data.error.message || data.error.code)) || ('HTTP ' + resp.status);
    throw new Error(msg);
  }
  return data;
}

// 错误/空状态卡片渲染工具。
function errorCard(msg) { return '<div class="card down">' + esc(msg) + '</div>'; }
function loadingCard() { return '<div class="card dim">加载中…</div>'; }

function table(headers, rows, empty) {
  if (!rows.length) return '<div class="dim">' + (empty || '无数据') + '</div>';
  return '<table><tr>' + headers.map(h => '<th>' + h + '</th>').join('') + '</tr>' +
    rows.map(r => '<tr>' + r.map(c => '<td>' + c + '</td>').join('') + '</tr>').join('') + '</table>';
}
function searchBox(tab, placeholder, extra) {
  return '<div class="head"><input class="search" id="q-' + tab + '" placeholder="' + placeholder + '" value="' + esc(state[tab].q) + '" oninput="setQ(\'' + tab + '\', this.value)">' + (extra || '') +
    '<button class="act refresh-btn" title="重新拉取本页签数据" onclick="refreshTab(\'' + tab + '\')">刷新</button></div>';
}

// refreshTab 重新拉取指定页签的接口数据并重渲染（切换页签/筛选/检索之外的手动刷新入口）。
function refreshTab(tab) {
  const fn = {overview: loadOverview, interfaces: loadInterfaces, arp: loadARP, routes: loadRoutes, firewall: loadFirewall, ports: loadPorts}[tab];
  if (fn) fn();
}
function setQ(tab, v) { state[tab].q = v; render(tab, true); }
function setFilter(tab, key, v) { state[tab][key] = v; render(tab, true); }
function match(text, q) { return !q || String(text || '').toLowerCase().includes(q.toLowerCase()); }

// render 重新渲染指定页签（保留搜索框焦点）；数据来自 DATA 缓存。
function render(tab, keepFocus) {
  const fn = {interfaces: renderInterfaces, arp: renderARP, routes: renderRoutes, firewall: renderFirewall, ports: renderPorts}[tab];
  if (!fn) return;
  fn();
  if (keepFocus) { const el = $('q-' + tab); if (el) { el.focus(); el.setSelectionRange(1e9, 1e9); } }
}

// 通用格式化函数：字节数转可读单位、缺失值显示 -。
function fmtBytes(v) {
  let n = Number(v || 0);
  if (!n) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0; while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return n.toFixed(i ? 1 : 0) + ' ' + u[i];
}

// 诊断工具表单项渲染：按工具字段动态生成输入控件（目标/网口/端口/DNS/URL）。
function fieldHTML(name) {
  const defs = {
    target: '<label class="dim" style="font-size:12px">目标 IP / 域名</label><input id="f-target" value="192.168.50.1" placeholder="例如 192.168.50.1" style="width:180px">',
    iface: '<label class="dim" style="font-size:12px">网口</label><select id="f-iface"></select>',
    port: '<label class="dim" style="font-size:12px">端口</label><input id="f-port" value="22" placeholder="例如 22" style="width:100px">',
    dns: '<label class="dim" style="font-size:12px">DNS 服务器</label><input id="f-dns" placeholder="例如 8.8.8.8" style="width:150px">',
    url: '<label class="dim" style="font-size:12px">URL</label><input id="f-url" value="https://example.com" placeholder="例如 https://example.com" style="width:200px">'
  };
  return defs[name];
}
// ifaceOptions 填充网口下拉（从已加载的网口列表取），默认选中默认出口网口。
function ifaceOptions(id) {
  const sel = $(id || 'd-iface');
  if (!sel || sel.tagName !== 'SELECT') return;
  const ifs = (DATA.interfaces && DATA.interfaces.interfaces) || [];
  if (!ifs.length) return;
  sel.innerHTML = '<option value="">不指定网口</option>' + ifs.map(i => '<option value="' + esc(i.name) + '"' + (i.isDefault ? ' selected' : '') + '>' + esc(i.name) + (i.isDefault ? '（默认出口）' : '') + '</option>').join('');
}

function arpStateInfo(st) {
  // Linux 邻居子系统（netlink NDISC）状态说明：ip neigh 输出的 state 取值
  const map = {
    REACHABLE: ['可达', '最近确认过对端可达，MAC 有效，可直接发送'],
    STALE: ['陈旧', '曾经确认可达，但长时间未再确认；MAC 仍缓存，发数据时重新探测'],
    DELAY: ['延迟', '等待上层数据触发重新确认（探测前等待窗口）'],
    PROBE: ['探测中', '正在发送 ARP 请求探测对端'],
    INCOMPLETE: ['未完成', '尚未解析出 MAC（首次解析中）'],
    FAILED: ['失败', 'ARP 解析失败，对端无响应'],
    PERMANENT: ['永久', '静态永久表项，不会老化'],
    NOARP: ['无需 ARP', '该表项不需要 ARP 解析'],
    NONE: ['无状态', '无状态信息']
  };
  const parts = String(st || 'NONE').split(',').map(x => x.trim()).filter(Boolean);
  return parts.map(x => ({ code: x, label: (map[x] || [x, '未知状态'])[0], desc: (map[x] || [x, '未知状态'])[1] }));
}
function arpStateCls(st) {
  const s = String(st || '');
  if (s.includes('REACHABLE')) return 'up';
  if (s.includes('FAILED')) return 'down';
  if (s.includes('DELAY') || s.includes('PROBE')) return 'warn';
  return 'dim';
}
function fmtAgo(v) {
  // ip -j -s neigh 的时间戳为相对内核 jiffies 的毫秒/秒值，快照中按“相对现在”换算展示说明
  if (v === null || v === undefined) return '-';
  return String(v);
}
function routeKind(r) {
  // 路由类型/协议的中文说明
  const proto = { static: '静态配置', kernel: '内核自动（网卡/内核生成）', ra: 'IPv6 路由通告', boot: '启动时配置', dhcp: 'DHCP 下发', zebra: '动态路由协议（zebra）' };
  const scope = { global: '全局可达', link: '仅本链路直达', host: '仅本机', universe: '全局' };
  const type = { unicast: '单播', local: '本地', broadcast: '广播', multicast: '组播', unreachable: '不可达', blackhole: '黑洞（丢弃）', prohibit: '禁止', throw: '回退到上级表' };
  return {
    proto: proto[r.proto] || r.proto || '-',
    scope: scope[r.scope] || r.scope || '-',
    type: type[r.type] || r.type || '-'
  };
}
function fwActionCls(action) {
  const a = String(action || '').toUpperCase();
  if (a === 'ACCEPT') return 'up';
  if (a === 'DROP' || a === 'REJECT') return 'down';
  if (['MASQUERADE','SNAT','DNAT','LOG','MARK','QUEUE'].includes(a)) return 'warn';
  return 'dim';
}
function describeRule(rule, chain, policy) {
  // 前端兜底描述：仅在服务端未提供 r.description 时使用，逻辑与后端 server/collect.go describeRule 保持一致
  // （-P/-N、-A 链的匹配条件与目标动作；否定条件 ! 由 m[i-1] 判断）。
  // 规则语法：-A <链> [匹配条件...] -j <目标> [-g <跳转链>]
  const f = String(rule || '').split(/\s+/);
  if (f[0] !== '-A') {
    if (f[0] === '-P' && f.length >= 3) {
      const pol = f[2] === 'ACCEPT' ? '放行（允许通过）' : (f[2] === 'DROP' ? '丢弃（静默丢弃，不回复）' : f[2]);
      return '链 ' + f[1] + ' 的默认策略：默认' + pol + '（' + f[1] + '）';
    }
    if (f[0] === '-N' && f.length >= 2) return '新建自定义链 ' + f[1];
    return rule || '';
  }
  const chainName = f[1] || chain;
  const actionI = (() => { for (let i = 2; i < f.length; i++) { if (f[i] === '-j' || f[i] === '-g') return i; } return -1; })();
  const m = actionI > 0 ? f.slice(2, actionI) : f.slice(2);
  const target = actionI > 0 ? f[actionI + 1] : '';
  const parts = [];
  // 匹配条件（与后端 describeMatches 一致：-m 跳过模块名；--ctstate/--state 统一为连接状态）。
  for (let i = 0; i < m.length; i++) {
    const k = m[i], v = m[i + 1];
    if (k === '-m') { i++; continue; }
    if (k === '!') continue;
    const neg = i > 0 && m[i - 1] === '!';
    if (k === '-p') { parts.push('协议 ' + (v === 'tcp' ? 'TCP' : v === 'udp' ? 'UDP' : v === 'icmp' ? 'ICMP' : v)); i++; }
    else if (k === '--dport') { parts.push('目的端口 ' + v); i++; }
    else if (k === '--sport') { parts.push('源端口 ' + v); i++; }
    else if (k === '-d') { parts.push((neg ? '不是发往 ' : '发往 ') + v); i++; }
    else if (k === '-s') { parts.push((neg ? '源地址不是 ' : '源地址 ') + v); i++; }
    else if (k === '-i') { parts.push(neg ? '不是从网口 ' + v + ' 进入' : '从网口 ' + v + ' 进入'); i++; }
    else if (k === '-o') { parts.push(neg ? '不是从网口 ' + v + ' 发出' : '从网口 ' + v + ' 发出'); i++; }
    else if (k === '--ctstate' || k === '--state') { parts.push('连接状态 ' + v); i++; }
  }
  const cond = parts.length ? parts.join('，') : '';
  // 目标动作（与后端 actionText 一致）。
  let act = '';
  if (target === 'ACCEPT') act = '放行（允许通过）';
  else if (target === 'DROP') act = '丢弃（静默丢弃，不回复）';
  else if (target === 'REJECT') act = '拒绝（回复拒绝信息）';
  else if (target === 'LOG') act = '记录日志';
  else if (target === 'MASQUERADE') act = '源地址伪装（NAT）';
  else if (target === 'SNAT') act = '源地址转换';
  else if (target === 'DNAT') act = '目的地址转换';
  else if (target === 'RETURN') act = '结束本链，返回上级链';
  else if (target === 'MARK') act = '打标记';
  else if (target === 'QUEUE') act = '送入队列';
  else if (target) act = '跳转到自定义链 ' + target;
  const chainDesc = chainName === 'INPUT' ? '进入本机的流量' : chainName === 'FORWARD' ? '经过本机转发的流量' : chainName === 'OUTPUT' ? '本机发出的流量' : '自定义链 ' + chainName;
  let out = '';
  if (cond && act) out = '对' + chainDesc + '：' + cond + ' → ' + act;
  else if (cond) out = '对' + chainDesc + '：' + cond;
  else if (act) out = '对' + chainDesc + '：' + act;
  else out = '链 ' + chainName + ' 的规则';
  return out;
}
function portStateInfo(st) {
  // TCP/UDP 连接状态含义说明（ss 输出的 State 列）
  const map = {
    LISTEN: ['监听中', '服务端已在该端口等待连接'],
    ESTAB: ['已建立', '连接已建立（ESTABLISHED），正在通信'],
    'TIME-WAIT': ['关闭等待', '本端主动关闭后等待对端确认，短暂保留'],
    'SYN-SENT': ['连接中', '已发出 SYN 请求，等待对端响应'],
    'SYN-RECV': ['半连接', '收到 SYN，等待三次握手完成'],
    CLOSE_WAIT: ['待关闭', '对端已关闭，本端还未关闭'],
    CLOSE: ['已关闭', '连接已关闭'],
    'FIN-WAIT-1': ['等待关闭1', '本端发出 FIN，等待对端确认'],
    'FIN-WAIT-2': ['等待关闭2', '收到对端确认，等待对端关闭'],
    'LAST-ACK': ['最后确认', '等待对端对 FIN 的最终确认'],
    UNCONN: ['未连接', 'UDP 无连接，端口已在本地绑定'],
    UNKNOWN: ['未知', '未知状态']
  };
  return map[st] || [st, '其他状态'];
}
function parseAddrPort(ap) {
  // 把 "127.0.0.1:748" / ":::22" / "0.0.0.0:*" 拆成 地址 + 端口
  const idx = String(ap || '').lastIndexOf(':');
  if (idx < 0) return {addr: ap || '', port: ''};
  return {addr: ap.slice(0, idx), port: ap.slice(idx + 1)};
}
function portProcess(p) {
  // 从 ss 的 process 列提取进程名、pid、fd
  const m = (p.process || '').match(/"([^"]+)"(?:,pid=(\d+))?(?:,fd=(\d+))?/);
  if (!m) return {name: '', pid: '', fd: '', raw: p.process || ''};
  return {name: m[1], pid: m[2] || '', fd: m[3] || '', raw: p.process || ''};
}
function portClass(st) {
  if (st === 'LISTEN' || st === 'ESTAB' || st === 'ESTABLISHED') return 'up';
  if (st === 'TIME-WAIT' || st === 'SYN-SENT' || st === 'SYN-RECV' || st === 'CLOSE-WAIT') return 'warn';
  return 'dim';
}
function cgroupShort(cg) {
  // CGroup 路径常见形如 /system.slice/xxx.service 或 /user.slice/.../session-3921.scope；
  // 保留前缀与末尾名称，中间过长时省略，完整路径放 title 悬停。
  const parts = String(cg || '').split('/').filter(Boolean);
  if (parts.length <= 2) return cg;
  return '/' + parts[0] + '/…/' + parts[parts.length - 1];
}

// ===== 页签渲染（数据来自 DATA 缓存，均为只读展示） =====

// 概览页签：展示默认出口/网关、网口 UP 数、各模块计数与网口概览/网络概况表。
// 数据来自 /api/overview（聚合接口）；首次进入或刷新时调用 loadOverview。
async function loadOverview() {
  $('overview').innerHTML = loadingCard();
  try {
    DATA.overview = await api('api/overview');
    renderOverview();
  } catch (e) {
    $('overview').innerHTML = errorCard('加载概览失败：' + e.message);
  }
}
function renderOverview() {
  const o = DATA.overview || {}, ifs = o.interfaces || [];
  const gw = o.defaultGateway || '-';
  const up = ifs.filter(i => i.state === 'UP').length;
  const arp = o.arp || {}, rts = o.routes || {}, fw = o.firewall || {}, ports = o.ports || {};
  $('overview').innerHTML =
    '<div class="card"><div class="row" style="justify-content:space-between"><span class="dim" style="font-size:12px">最近加载：' + esc(new Date().toLocaleTimeString()) + '</span>' +
    '<button class="act" title="重新拉取概览数据" onclick="refreshTab(\'overview\')">刷新</button></div><div class="stats" style="margin-top:8px">' +
    '<div class="stat"><div class="v">' + esc(o.defaultDev || '-') + '</div><div class="k">默认出口网口</div></div>' +
    '<div class="stat"><div class="v">' + esc(gw) + '</div><div class="k">默认网关</div></div>' +
    '<div class="stat"><div class="v">' + up + ' / ' + ifs.length + '</div><div class="k">网口 UP / 总数</div></div>' +
    '<div class="stat"><div class="v">' + (arp.total ?? '-') + '</div><div class="k">ARP 邻居</div></div>' +
    '<div class="stat"><div class="v">' + (rts.total ?? '-') + '</div><div class="k">路由条目</div></div>' +
    '<div class="stat"><div class="v">' + (fw.chains ?? '-') + '</div><div class="k">iptables 链</div></div>' +
    '<div class="stat"><div class="v">' + (ports.total ?? '-') + '</div><div class="k">TCP/UDP 连接</div></div>' +
    '</div></div>' +
    '<div class="card"><h3>网口概览</h3>' + table(['网口','状态','速率','双工','MAC','地址','出口'], ifs.map(i => [
      esc(i.name), '<span class="' + (i.state === 'UP' ? 'up' : 'down') + '">' + esc(i.state) + '</span>',
      esc(i.speedMbps ? i.speedMbps + ' Mbps' : '-'), esc(i.duplex || '-'), esc(i.mac),
      esc((i.addresses || []).join(', ')), i.isDefault ? '<span class="tag">默认出口</span>' : ''
    ])) + '</div>' +
    '<div class="card"><h3>网络概况</h3>' + table(['项目','结果'], [
      ['默认网关', esc(gw) + ' dev ' + esc(o.defaultDev || '-')],
      ['ARP 邻居（' + esc(arp.source || '-') + '）', (arp.total ?? '-') + ' 条，其中 REACHABLE ' + (arp.reachable ?? '-') + ' 条'],
      ['iptables 链（' + esc(fw.source || (fw.error ? '无权限' : '-')) + '）', fw.error ? ('<span class="down">' + esc(fw.error) + '</span>') : ((fw.chains ?? '-') + ' 条链，规则 ' + (fw.rules ?? '-') + ' 条')],
      ['TCP/UDP 连接（' + esc(ports.source || '-') + '）', (ports.total ?? '-') + ' 条，其中 TCP LISTEN ' + (ports.listen ?? '-') + ' · TCP ESTAB ' + (ports.estab ?? '-') + ' · UDP UNCONN ' + (ports.unconn ?? '-') + ' 条']
    ]) + '</div>';
}

// 网口页签：列表 + 详情面板。
async function loadInterfaces() {
  $('interfaces').innerHTML = loadingCard();
  try {
    DATA.interfaces = await api('api/interfaces');
    closeIface();
    renderInterfaces();
  } catch (e) {
    $('interfaces').innerHTML = errorCard('加载网口失败：' + e.message);
  }
}
function renderInterfaces() {
  const d = DATA.interfaces || {};
  const q = state.interfaces.q, all = d.interfaces || [];
  const es = all.filter(i => match([i.name, i.mac, (i.addresses || []).join(' '), (i.flags || []).join(' '), i.driver || ''].join(' '), q));
  $('interfaces').innerHTML = '<div class="card"><h3>网口（' + all.length + '）<span class="tag">ip addr + sysfs + ethtool</span></h3>' +
    searchBox('interfaces', '检索：网口 / MAC / IP / 驱动 / flags') +
    '<div class="count">显示 ' + es.length + ' / ' + all.length + ' 条 · 点网口名看该网口详情（速率/自协商/驱动/收发统计）</div>' +
    table(['网口','状态','链路','MTU','速率','双工','自协商','驱动','MAC','IP 地址','收/发流量','错误/丢弃'], es.map(i => {
      return [
        '<a href="javascript:void(0)" class="iface-link" data-iface="' + esc(i.name) + '" style="color:#60a5fa">' + esc(i.name) + '</a>',
        '<span class="' + (i.state === 'UP' ? 'up' : 'down') + '">' + esc(i.state) + '</span>',
        esc(i.link === 'yes' ? '有链路' : (i.link === 'no' ? '无链路' : '-')),
        i.mtu, esc(i.speedMbps ? i.speedMbps + ' Mbps' : '-'), esc(i.duplex || '-'),
        esc(i.autoneg || '-'), esc(i.driver || '-'), esc(i.mac), esc((i.addresses || []).join(', ')),
        '<span title="收 ' + esc(fmtBytes(i.rxBytes)) + ' / 发 ' + esc(fmtBytes(i.txBytes)) + '">' + esc(fmtBytes(i.rxBytes)) + ' / ' + esc(fmtBytes(i.txBytes)) + '</span>',
        '<span title="收错误 ' + esc(i.rxErrors || 0) + ' 收丢弃 ' + esc(i.rxDropped || 0) + ' 发错误 ' + esc(i.txErrors || 0) + ' 发丢弃 ' + esc(i.txDropped || 0) + ' 冲突 ' + esc(i.collisions || 0) + '">' +
          esc((Number(i.rxErrors || 0) + Number(i.rxDropped || 0) + Number(i.txErrors || 0) + Number(i.txDropped || 0))) + '</span>'
      ];
    }), '无匹配网口') + '</div>';
}
function closeIface() { const el = $('iface-detail'); if (el) el.innerHTML = ''; }
// ifaceTypeText 把 /sys/class/net/<if>/type 的 ARPHRD 类型号转为中文说明；
// 与 ethtool 的端口类型（PortType，如 MII/Twisted Pair）含义不同，不要混用。
function ifaceTypeText(t) {
  const map = {
    '1': '以太网（Ethernet）', '24': 'IEEE 802.11 无线', '512': 'PPP', '768': 'IPIP 隧道',
    '772': '回环（Loopback）', '776': 'IPv6 隧道', '778': 'GRE 隧道', '65534': '未指定（None）'
  };
  if (t === undefined || t === null || t === '') return '-';
  return map[String(t)] || ('ARPHRD 类型 ' + t);
}
function showIface(name) {
  const i = ((DATA.interfaces && DATA.interfaces.interfaces) || []).find(x => x.name === name) || {};
  const rows = [
    ['网口', name], ['ifindex', i.ifindex], ['状态 operstate', i.state],
    ['carrier 载波', i.carrier], ['链路 link', i.link === 'yes' ? '有链路' : (i.link === 'no' ? '无链路' : '-')],
    ['网口类型', ifaceTypeText(i.type)],
    ['MTU', i.mtu], ['速率', i.speedMbps ? i.speedMbps + ' Mbps' : '-'], ['双工', i.duplex || '-'],
    ['自协商', i.autoneg || '-'], ['端口类型', i.portType || '-'], ['驱动', i.driver || '-'],
    ['MAC', i.mac], ['IP 地址', (i.addresses || []).join(', ') || '-'], ['flags', (i.flags || []).join(',')],
    ['链路变化次数', i.carrierChanges || '-'],
    ['接收', fmtBytes(i.rxBytes) + '（' + (i.rxPackets || 0) + ' 包，错误 ' + (i.rxErrors || 0) + '，丢弃 ' + (i.rxDropped || 0) + '）'],
    ['发送', fmtBytes(i.txBytes) + '（' + (i.txPackets || 0) + ' 包，错误 ' + (i.txErrors || 0) + '，丢弃 ' + (i.txDropped || 0) + '）'],
    ['冲突 collisions', i.collisions || '0'],
    ['虚拟设备', (i.virtual || []).join(', ') || '否']
  ];
  $('iface-detail').innerHTML = '<div class="card"><div class="row" style="justify-content:space-between"><h3>网口详情：' + esc(name) + '</h3>' +
    '<button class="act" onclick="closeIface()">关闭</button></div>' +
    table(['属性','值'], rows.map(r => [esc(r[0]), esc(r[1])])) + '</div>';
}

// ARP 页签：状态分布、状态说明表 + 邻居表（含时间戳/计数/类型/来源）。
async function loadARP() {
  $('arp').innerHTML = loadingCard();
  try {
    DATA.arp = await api('api/arp');
    renderARP();
  } catch (e) {
    $('arp').innerHTML = errorCard('加载 ARP 失败：' + e.message);
  }
}
function renderARP() {
  const d = DATA.arp || {}, q = state.arp.q, sv = state.arp.stateVal, all = d.entries || [];
  const states = [...new Set(all.map(e => e.state || ''))].sort();
  const es = all.filter(e => (sv === 'all' || e.state === sv) &&
    match([e.ip, e.mac, e.dev, e.state, arpStateInfo(e.state).map(x => x.label + x.desc).join(' '), e.router ? 'router 路由器' : '', e.probes, e.refcnt].join(' '), q));
  const opts = '<select onchange="setFilter(\'arp\', \'stateVal\', this.value)"><option value="all">全部状态</option>' +
    states.map(s => '<option value="' + esc(s) + '"' + (s === sv ? ' selected' : '') + '>' + esc(s) + '（' + esc(arpStateInfo(s)[0].label) + '）</option>').join('') + '</select>';
  const counts = {};
  all.forEach(e => { counts[e.state || 'NONE'] = (counts[e.state || 'NONE'] || 0) + 1; });
  const chips = Object.keys(counts).sort().map(k => '<span class="tag ' + arpStateCls(k) + '" title="' + esc(arpStateInfo(k).map(x => x.code + '：' + x.desc).join('；')) + '">' +
    esc(k) + ' ' + counts[k] + '</span>').join(' ');
  const allStates = ['REACHABLE', 'STALE', 'DELAY', 'PROBE', 'INCOMPLETE', 'FAILED', 'PERMANENT', 'NOARP'];
  $('arp').innerHTML = '<div class="card"><h3>ARP / 邻居表（' + all.length + '）<span class="tag">' + esc(d.source || 'ip neigh') + '</span></h3>' +
    searchBox('arp', '检索：IP / MAC / 网口 / 状态 / 含义', opts) +
    '<div class="count">状态分布：' + (chips || '无') + ' · 显示 ' + es.length + ' / ' + all.length + ' 条</div>' +
    table(['状态','含义','说明'], allStates.map(st => {
      const info = arpStateInfo(st)[0];
      let c = 0; all.forEach(e => { if (String(e.state || '').split(',').map(x => x.trim()).includes(st)) c++; });
      return ['<span class="' + arpStateCls(st) + '">' + esc(st) + '</span>', esc(info.label), esc(info.desc) + (c ? '（当前 ' + c + ' 条）' : '')];
    })) + '</div>' +
    '<div class="card"><h3>邻居表</h3>' +
    table(['IP','MAC','网口','状态','已用(used)','已确认(confirmed)','更新(updated)','探测次数(probes)','引用(refcnt)','类型','来源'],
      es.map(e => [
        esc(e.ip), esc(e.mac || '-'), esc(e.dev),
        '<span class="' + arpStateCls(e.state) + '" title="' + esc(arpStateInfo(e.state).map(x => x.label + '：' + x.desc).join('；')) + '">' + esc(e.state) + '</span>',
        esc(fmtAgo(e.used)), esc(fmtAgo(e.confirmed)), esc(fmtAgo(e.updated)), esc(e.probes ?? '-'), esc(e.refcnt ?? '-'),
        e.router ? '<span class="tag">router</span>' : '-', esc(e.source || '-')
      ]), '无匹配 ARP 记录') + '</div>';
}

// 路由页签：概要统计、字段说明、路由表、策略路由规则与其他路由表条目。
async function loadRoutes() {
  $('routes').innerHTML = loadingCard();
  try {
    DATA.routes = await api('api/routes');
    renderRoutes();
  } catch (e) {
    $('routes').innerHTML = errorCard('加载路由失败：' + e.message);
  }
}
function renderRoutes() {
  const d = DATA.routes || {};
  const q = state.routes.q, fm = state.routes.family, all = d.entries || [];
  const rules = d.rules || [], extra = d.extraTables || [];
  const es = all.filter(r => (fm === 'all' || r.family === fm) &&
    match([r.family, r.dst, r.gateway, r.dev, r.proto, r.scope, r.type, r.prefsrc, (r.flags || []).join(' '),
      routeKind(r).proto, routeKind(r).scope, routeKind(r).type].join(' '), q));
  const opts = '<select onchange="setFilter(\'routes\', \'family\', this.value)"><option value="all">全部协议族</option>' +
    ['ipv4','ipv6'].map(f => '<option value="' + f + '"' + (f === fm ? ' selected' : '') + '>' + f + '</option>').join('') + '</select>';
  const def = all.find(r => r.dst === 'default' && r.family === 'ipv4') || {};
  const linkdown = all.filter(r => (r.flags || []).includes('linkdown')).length;
  const summary = '<div class="card"><div class="stats">' +
    '<div class="stat"><div class="v">' + esc(def.gateway || '-') + '</div><div class="k">默认网关</div></div>' +
    '<div class="stat"><div class="v">' + esc(def.dev || '-') + '</div><div class="k">默认出口网口</div></div>' +
    '<div class="stat"><div class="v">' + all.length + '</div><div class="k">路由条目</div></div>' +
    '<div class="stat"><div class="v">' + rules.length + '</div><div class="k">策略路由规则</div></div>' +
    '<div class="stat"><div class="v">' + extra.length + '</div><div class="k">其他路由表条目</div></div>' +
    '<div class="stat"><div class="v">' + linkdown + '</div><div class="k">linkdown 路由</div></div>' +
    '</div></div>';
  const legend = '<div class="card"><h3>字段说明</h3>' +
    table(['字段','含义'], [
      ['目标 dst', '目的网段或地址；default 表示所有未匹配到的流量走此路由（默认路由）'],
      ['网关 gateway', '下一跳地址；为空表示直连（本地链路）'],
      ['网口 dev', '从哪个网口发出'],
      ['协议 proto', '路由来源：static 静态配置、kernel 内核自动生成、ra IPv6 通告、dhcp DHCP、boot 启动配置等'],
      ['scope', '作用域：global 全局可达、link 仅本链路可达、host 仅本机'],
      ['metric', '优先级度量值，值越小越优先'],
      ['prefsrc', '选路后使用的源 IP 地址'],
      ['flags', '标记：linkdown 表示该网口当前无链路（路由不可用）；pervasive、dead 等'],
      ['type', '路由类型：unicast 单播、unreachable 不可达、blackhole 黑洞丢弃等'],
      ['策略路由规则', 'ip rule 决定查哪张路由表（按优先级从小到大的顺序匹配）；表中的条目来自非 main 表']
    ]) + '</div>';
  $('routes').innerHTML = summary + legend +
    '<div class="card"><h3>路由表（' + all.length + '）<span class="tag">ip -j -s -d route</span></h3>' +
    searchBox('routes', '检索：目标 / 网关 / 网口 / 协议 / 来源 / flags', opts) +
    '<div class="count">显示 ' + es.length + ' / ' + all.length + ' 条</div>' +
    table(['族','目标','网关','网口','类型','协议(来源)','scope','metric','prefsrc','flags'], es.map(r => {
      const k = routeKind(r);
      const flags = (r.flags || []).length ? (r.flags || []).map(f => '<span class="tag ' + (f === 'linkdown' ? 'down' : '') + '">' + esc(f) + '</span>').join(' ') : '-';
      return [
        esc(r.family), esc(r.dst), esc(r.gateway || '-'), esc(r.dev || '-'), esc(k.type),
        '<span title="' + esc(k.proto) + '">' + esc(r.proto || '-') + '</span>',
        '<span title="' + esc(k.scope) + '">' + esc(r.scope || '-') + '</span>',
        esc(r.metric || '-'), esc(r.prefsrc || '-'), flags
      ];
    }), '无匹配路由') + '</div>' +
    '<div class="card"><h3>策略路由规则（' + rules.length + '）<span class="tag">ip rule</span></h3>' +
    table(['优先级 / 规则'], rules.map(x => ['<code>' + esc(x) + '</code>'])) + '</div>' +
    '<div class="card"><h3>其他路由表条目（' + extra.length + '）<span class="tag">ip route show table all</span></h3>' +
    table(['条目'], extra.map(x => ['<code>' + esc(x) + '</code>'])) + '</div>';
}

// 防火墙页签：概要统计、字段说明、链/动作下拉筛选与规则中文说明。
async function loadFirewall() {
  $('firewall').innerHTML = loadingCard();
  try {
    DATA.firewall = await api('api/firewall');
    renderFirewall();
  } catch (e) {
    $('firewall').innerHTML = errorCard('加载防火墙失败：' + e.message);
  }
}
function renderFirewall() {
  const d = DATA.firewall || {}, q = state.firewall.q, chainSel = state.firewall.chain || 'all', actSel = state.firewall.action || 'all';
  const all = d.chains || [];
  const allRules = [];
  all.forEach(c => (c.rules || []).forEach(r => allRules.push(r)));
  const chainOpts = '<select onchange="setFilter(\'firewall\', \'chain\', this.value)"><option value="all">全部链</option>' +
    all.map(c => '<option value="' + esc(c.name) + '"' + (c.name === chainSel ? ' selected' : '') + '>' + esc(c.name) + '</option>').join('') + '</select>';
  const actions = [...new Set(allRules.map(r => r.action || '无动作'))].sort();
  const actOpts = '<select onchange="setFilter(\'firewall\', \'action\', this.value)"><option value="all">全部动作</option>' +
    actions.map(a => '<option value="' + esc(a) + '"' + (a === actSel ? ' selected' : '') + '>' + esc(a) + '</option>').join('') + '</select>';
  const builtin = all.filter(c => c.builtin).length;
  const actCount = {};
  allRules.forEach(r => { const a = r.action || '无动作'; actCount[a] = (actCount[a] || 0) + 1; });
  const actChips = Object.keys(actCount).sort().map(a => '<span class="tag ' + fwActionCls(a) + '">' + esc(a) + ' ' + actCount[a] + '</span>').join(' ');
  const summary = '<div class="card"><div class="stats">' +
    '<div class="stat"><div class="v">' + all.length + '</div><div class="k">链总数（内置 ' + builtin + '）</div></div>' +
    '<div class="stat"><div class="v">' + allRules.length + '</div><div class="k">规则总数</div></div>' +
    '<div class="stat"><div class="v">' + all.filter(c => c.policy === 'ACCEPT').length + ' / ' + all.filter(c => c.policy === 'DROP').length + '</div><div class="k">内置策略 ACCEPT / DROP</div></div>' +
    '</div><div class="row" style="margin-top:10px">动作分布：' + (actChips || '无') + '</div></div>';
  const legend = '<div class="card"><h3>字段说明</h3>' + table(['字段','含义'], [
    ['链 chain', 'iptables 规则链：INPUT 进入本机、FORWARD 转发经过本机、OUTPUT 本机发出；其余为自定义链（如 DOCKER）'],
    ['策略 policy', '内置链的默认动作：ACCEPT 放行、DROP 丢弃；自定义链无默认策略'],
    ['目标 target/动作', '匹配后动作：ACCEPT 放行、DROP 丢弃、REJECT 拒绝并回错误、LOG 记录日志、RETURN 返回上级链、跳转自定义链（如 -j DOCKER）'],
    ['协议 proto', '-p 匹配的协议（tcp/udp/icmp 等）'],
    ['端口 dport/sport', '--dport 目的端口、--sport 源端口'],
    ['地址 src/dst', '-s 源地址、-d 目的地址（网段或单个 IP）'],
    ['网口 in/out', '-i 入网口、-o 出网口'],
    ['其他匹配', '-m 模块（如 -m tcp/conntrack）、--state/--ctstate 连接状态等，见原始规则']
  ]) + '</div>';
  let totalRules = 0, matchedRules = 0, matchedChains = 0;
  let body = '';
  const hasFilter = chainSel !== 'all' || q !== '' || actSel !== 'all';
  all.forEach(c => {
    const rules = c.rules || [];
    totalRules += rules.length;
    if (chainSel !== 'all' && c.name !== chainSel) return;
    // chainHit 仅在搜索词非空时按链名/策略保留整链；空搜索词时不再作为「命中」依据。
    const chainHit = q !== '' && match(c.name + ' ' + (c.policy || ''), q);
    const shown = rules.filter(r => (actSel === 'all' || (r.action || '无动作') === actSel) &&
      (chainHit || match([c.name, r.rule, r.action, r.description, r.proto, r.dport, r.sport, r.src, r.dst, r.inIface, r.outIface].join(' '), q)));
    // 筛选后无匹配规则：
    // - 该链本身没有任何规则且未按链名命中 → 原逻辑隐藏该链；
    // - 该链有规则但筛选后 0 条 → 明确提示「筛选后无匹配规则」而不是「该链当前没有规则」。
    if (hasFilter && !shown.length && !rules.length && !chainHit) return;
    matchedChains++;
    matchedRules += shown.length;
    const policy = c.policy ? '<span class="tag ' + (c.policy === 'DROP' ? 'down' : 'up') + '">策略 ' + esc(c.policy) + '</span>' : '<span class="tag dim">自定义链</span>';
    const chainDesc = c.name === 'INPUT' ? '进入本机的流量' : c.name === 'FORWARD' ? '经过本机转发的流量' : c.name === 'OUTPUT' ? '本机发出的流量' : '自定义链';
    body += '<h4>' + esc(c.name) + ' <span class="dim" style="font-size:12px">（' + chainDesc + '）</span> ' + policy + ' <span class="dim" style="font-size:12px">规则 ' + shown.length + ' 条</span></h4>';
    if (shown.length) {
      body += table(['动作','中文说明','协议','端口','源地址','目的地址','网口','原始规则'], shown.map(r => {
        const port = r.dport || r.sport ? ((r.dport ? 'dport ' + r.dport : '') + (r.dport && r.sport ? ' ' : '') + (r.sport ? 'sport ' + r.sport : '')) : '-';
        const iface = (r.inIface || '-') + ' / ' + (r.outIface || '-');
        return [
          '<span class="' + fwActionCls(r.action) + '">' + esc(r.action || '-') + '</span>',
          esc(r.description || describeRule(r.rule, c.name, c.policy)),
          esc(r.proto || '-'), esc(port), esc(r.src || '-'), esc(r.dst || '-'), esc(iface), '<code>' + esc(r.rule) + '</code>'
        ];
      }));
    } else if (rules.length) {
      // 该链有规则，只是被当前筛选条件排除：如实提示，不误导为「该链当前没有规则」。
      body += '<div class="dim" style="margin:4px 0 10px">筛选后无匹配规则（该链共 ' + rules.length + ' 条规则，当前筛选条件未命中）</div>';
    } else {
      body += '<div class="dim" style="margin:4px 0 10px">无规则（该链当前没有规则' + (c.policy ? '，默认策略 ' + esc(c.policy) + '：' + (c.policy === 'ACCEPT' ? '放行' : '丢弃') : '') + '）</div>';
    }
  });
  if (!body) body = '<div class="dim">无匹配规则</div>';
  $('firewall').innerHTML = summary + legend +
    '<div class="card"><h3>iptables 规则（' + all.length + ' 条链）<span class="tag">' + esc(d.source || 'iptables -S') + '</span></h3>' +
    searchBox('firewall', '检索：链名 / 规则文本 / 动作 / 协议 / 端口 / 地址 / 中文说明', chainOpts + actOpts) +
    '<div class="count">显示 ' + matchedChains + ' 条链 · 规则 ' + matchedRules + ' / ' + totalRules + ' 条</div>' + body + '</div>';
}

// 端口/连接页签：概要统计、状态与缓冲区说明、TCP/UDP 监听与连接列表（CGroup 截断悬停）。
async function loadPorts() {
  $('ports').innerHTML = loadingCard();
  try {
    DATA.ports = await api('api/ports');
    renderPorts();
  } catch (e) {
    $('ports').innerHTML = errorCard('加载端口失败：' + e.message);
  }
}
function renderPorts() {
  const d = DATA.ports || {};
  const q = state.ports.q, pm = state.ports.proto, sv = state.ports.stateVal, all = d.entries || [];
  const protos = [...new Set(all.map(p => p.proto))].sort();
  const states = [...new Set(all.map(p => p.state))].sort();
  const es = all.filter(p => (pm === 'all' || p.proto === pm) && (sv === 'all' || p.state === sv) &&
    match([p.proto, p.state, p.local, p.peer, p.process, portStateInfo(p.state)[0], portStateInfo(p.state)[1], portProcess(p).name, portProcess(p).pid, parseAddrPort(p.local).port, p.cgroup, p.timer, p.tcpInfo].join(' '), q));
  const opts = '<select onchange="setFilter(\'ports\', \'proto\', this.value)"><option value="all">全部协议</option>' +
    protos.map(x => '<option value="' + esc(x) + '"' + (x === pm ? ' selected' : '') + '>' + esc(x) + '</option>').join('') + '</select>' +
    '<select onchange="setFilter(\'ports\', \'stateVal\', this.value)"><option value="all">全部状态</option>' +
    states.map(x => '<option value="' + esc(x) + '"' + (x === sv ? ' selected' : '') + '>' + esc(x) + '（' + esc(portStateInfo(x)[0]) + '）</option>').join('') + '</select>';
  const byState = {}, byProto = {};
  all.forEach(p => { byState[p.state] = (byState[p.state] || 0) + 1; byProto[p.proto] = (byProto[p.proto] || 0) + 1; });
  const procNames = new Set(all.map(p => portProcess(p).name).filter(Boolean));
  const summary = '<div class="card"><div class="stats">' +
    '<div class="stat"><div class="v">' + all.length + '</div><div class="k">总记录数</div></div>' +
    '<div class="stat"><div class="v">' + (byState['LISTEN'] || 0) + '</div><div class="k">TCP 监听 LISTEN</div></div>' +
    '<div class="stat"><div class="v">' + (byState['ESTAB'] || 0) + '</div><div class="k">已建立连接 ESTAB</div></div>' +
    '<div class="stat"><div class="v">' + (byState['UNCONN'] || 0) + '</div><div class="k">UDP 绑定 UNCONN</div></div>' +
    '<div class="stat"><div class="v">' + procNames.size + '</div><div class="k">关联进程数</div></div>' +
    '</div><div class="row" style="margin-top:10px">协议分布：' + Object.keys(byProto).sort().map(k => '<span class="tag">' + esc(k) + ' ' + byProto[k] + '</span>').join(' ') + '</div></div>';
  const legend = '<div class="card"><h3>状态说明</h3>' +
    table(['状态','含义','说明'], states.map(st => {
      const info = portStateInfo(st);
      return ['<span class="' + portClass(st) + '">' + esc(st) + '</span>', esc(info[0]), esc(info[1]) + '（' + (byState[st] || 0) + ' 条）'];
    })) + '</div>' +
    '<div class="card"><h3>缓冲区说明</h3>' +
    table(['字段','含义'], [
      ['Recv-Q', '接收队列当前积压的字节数（内核已收未读）'],
      ['Send-Q', '发送队列当前积压的字节数（已发未确认）'],
      ['skmem r / rb', '已分配的接收缓冲区内存 / 接收缓冲区上限或当前容量（字节）'],
      ['skmem t / tb', '已分配的发送缓冲区内存 / 发送缓冲区容量（字节）'],
      ['skmem f / w / o / bl / d', 'f 转发队列、w 写队列、o 孤儿队列、bl 发送积压、d 丢弃计数（字节）；一般 pending 数据时看 w/bl，丢包看 d'],
      ['观察方式', 'Recv-Q、Send-Q 长时间或持续增长说明应用处理/网络积压；d（dropped）大于 0 表示有丢弃'],
      ['CGroup', '套接字所属控制组（来自 ss --cgroup），通常是 systemd 服务路径，用于判断服务/容器归属']
    ]) + '</div>';
  $('ports').innerHTML = summary + legend +
    '<div class="card"><h3>TCP / UDP 监听与连接（' + all.length + '）<span class="tag">' + esc(d.source || 'ss -tunapieom --cgroup') + '</span></h3>' +
    searchBox('ports', '检索：端口 / 地址 / 进程名 / PID / 协议 / 状态 / 中文含义', opts) +
    '<div class="count">显示 ' + es.length + ' / ' + all.length + ' 条</div>' +
    table(['协议','状态','Recv-Q','Send-Q','接收缓冲','发送缓冲','丢弃','本地地址','对端地址','进程信息','CGroup'], es.map(p => {
      const sk = p.skmem || {};
      const fmtBuf = (used, max) => (used === undefined && max === undefined) ? '-'
        : fmtBytes(used || 0) + ' / ' + (max ? fmtBytes(max) : '-');
      return [
        '<span class="tag">' + esc(p.proto) + '</span>',
        '<span class="' + portClass(p.state) + '" title="' + esc(portStateInfo(p.state)[0]) + '：' + esc(portStateInfo(p.state)[1]) + '">' + esc(p.state) + '</span>',
        esc(p.recvq ?? '-'), esc(p.sendq ?? '-'),
        '<span title="skmem r=' + esc(sk.r ?? '-') + ' rb=' + esc(sk.rb ?? '-') + '">' + esc(fmtBuf(sk.r, sk.rb)) + '</span>',
        '<span title="skmem t=' + esc(sk.t ?? '-') + ' tb=' + esc(sk.tb ?? '-') + '">' + esc(fmtBuf(sk.t, sk.tb)) + '</span>',
        '<span class="' + ((sk.d || 0) > 0 ? 'down' : 'dim') + '" title="skmem w=' + esc(sk.w ?? '-') + ' bl=' + esc(sk.bl ?? '-') + ' o=' + esc(sk.o ?? '-') + ' f=' + esc(sk.f ?? '-') + '">' + esc(sk.d ?? 0) + '</span>',
        esc(p.local), esc(p.peer), '<code>' + esc(p.process || '-') + '</code>',
        (p.cgroup ? '<span class="cgroup" title="' + esc(p.cgroup) + '">' + esc(cgroupShort(p.cgroup)) + '</span>' : '-')
      ];
    }), '无匹配端口') + '</div>';
}

// ===== 诊断页签：工具下拉 + 动态表单 + 执行 =====

// loadHealth 拉取 /api/health 获取工具可用性并更新顶部状态徽标。
async function loadHealth() {
  try {
    DATA.health = await api('api/health');
    const badge = $('euid-badge');
    if (badge) {
      const t = DATA.health.tools || {};
      const missing = Object.keys(t).filter(k => !t[k]);
      badge.textContent = 'euid ' + DATA.health.euid + (missing.length ? ' · 缺少 ' + missing.join(',') : '');
    }
  } catch (e) {
    DATA.health = null;
  }
}
function toolById(id) { return TOOLS.find(t => t.id === id) || null; }
function toolCap(t) { return (t && t.ifaceCap) || '不支持指定网口'; }
function toolFields(id) { const t = toolById(id); return (t && t.fields) || ['target']; }

function renderToolSelect() {
  const sel = $('d-tool');
  if (!sel || sel.options.length) return;
  const tools = DATA.health && DATA.health.tools ? DATA.health.tools : {};
  sel.innerHTML = TOOLS.map(t => {
    const missing = DATA.health ? (tools[t.id] === false) : false;
    return '<option value="' + t.id + '">' + esc(t.name) + (missing ? '（未安装）' : '') + '</option>';
  }).join('');
}
function onToolChange() {
  const id = $('d-tool').value;
  const t = toolById(id) || {};
  const missing = DATA.health && DATA.health.tools && DATA.health.tools[id] === false;
  $('d-desc').innerHTML = '<b>' + esc(t.name || id) + '</b>：' + esc(t.desc || '') + ' · 网口能力：' + esc(toolCap(t)) +
    (missing ? ' · <span class="down">本机未安装，板端需随包提供</span>' : '');
  $('d-form').innerHTML = toolFields(id).map(fieldHTML).join('');
  if ($('f-iface')) ifaceOptions('f-iface');
}
// runSelected 执行当前选中的诊断工具：构造相对路径请求并把结果渲染为结果卡片。
async function runSelected() {
  const id = $('d-tool').value;
  const t = toolById(id) || {};
  const fields = toolFields(id);
  const val = n => $('f-' + n) ? $('f-' + n).value.trim() : '';
  const v = {}; fields.forEach(n => v[n] = val(n));
  if (fields.includes('target') && !v.target) { $('d-result').innerHTML = errorCard('请填写目标 IP / 域名'); return; }
  if (fields.includes('url') && !v.url) { $('d-result').innerHTML = errorCard('请填写 URL'); return; }
  if ((id === 'tcping' || id === 'nc') && !v.port) { $('d-result').innerHTML = errorCard('请填写端口'); return; }
  const q = ['tool=' + encodeURIComponent(id)];
  fields.forEach(n => { if (v[n]) q.push(n + '=' + encodeURIComponent(v[n])); });
  $('d-result').innerHTML = loadingCard();
  try {
    const res = await api('api/diagnose?' + q.join('&'));
    renderDiagnoseResult(t, res, v);
  } catch (e) {
    $('d-result').innerHTML = errorCard('诊断失败：' + e.message);
  }
}
// renderDiagnoseResult 渲染单工具诊断结果：工具名、通/不通、摘要、原始输出与结构化细节（ping/tcp）。
function renderDiagnoseResult(t, res, v) {
  const okCls = res.ok ? 'up' : 'down';
  const shownTarget = v.target || v.url || '';
  let html = '<div class="card"><h3>诊断结果：' + esc(t.name || res.tool) + (shownTarget ? ' · ' + esc(shownTarget) : '') + '</h3>' +
    '<div class="row"><b>' + esc(t.name || res.tool) + '</b><span class="' + okCls + '">' + (res.ok ? '通' : '不通') + '</span>' +
    '<span class="dim" style="font-size:12px">' + esc(res.summary || '') + '</span>' +
    (v.iface ? '<span class="tag">网口 ' + esc(v.iface) + '</span>' : '') +
    (res.latencyMs ? '<span class="tag">' + esc(res.latencyMs) + '</span>' : '') + '</div>';
  if (res.ping) {
    const p = res.ping;
    html += '<p>ping：' + (p.reachable ? '<span class="up">可达</span>' : '<span class="down">不可达</span>') +
      ' · 收到 ' + p.received + '/' + p.sent + ' · 丢包 ' + esc(p.loss) + '% · 延迟 ' + esc(p.latencyMs || '-') + '</p>';
  }
  if (res.tcp) {
    const tc = res.tcp;
    html += '<p>TCP ' + esc(v.port || '') + '：' + (tc.reachable ? '<span class="up">可连接</span>' : '<span class="down">连接失败</span>') +
      (tc.latencyMs ? ' · 延迟 ' + esc(tc.latencyMs) : '') + (tc.error ? ' · ' + esc(tc.error) : '') + '</p>';
  }
  if (res.error && !res.ok) html += '<p class="down">失败原因：' + esc(res.error) + '</p>';
  if (res.raw) html += '<h4>原始输出</h4><pre>' + esc(res.raw) + '</pre>';
  $('d-result').innerHTML = html + '</div>';
}

// ===== 页签切换与初始化 =====

// showTab 切换页签并按需加载数据（首次进入时拉取 API，后续使用缓存；interfaces 每次进入刷新以更新网口下拉）。
function showTab(id) {
  state.tab = id;
  // 网口详情面板位于 section 之外（网口页签内点击网口名打开），切换页签时清理，避免串到其他页签。
  if (id !== 'interfaces') closeIface();
  document.querySelectorAll('section').forEach(s => s.classList.toggle('hidden', s.id !== id));
  document.querySelectorAll('nav button').forEach(b => b.classList.toggle('active', b.dataset.tab === id));
  if (id === 'overview') { loadOverview(); }
  else if (id === 'interfaces') { loadInterfaces(); }
  else if (id === 'arp') { loadARP(); }
  else if (id === 'routes') { loadRoutes(); }
  else if (id === 'firewall') { loadFirewall(); }
  else if (id === 'ports') { loadPorts(); }
  else if (id === 'diagnose') { enterDiagnose(); }
}
// enterDiagnose 进入诊断页：确保健康状态与网口列表已加载，再渲染工具下拉与表单。
async function enterDiagnose() {
  if (!DATA.health) await loadHealth();
  if (!DATA.interfaces) {
    try { DATA.interfaces = await api('api/interfaces'); } catch (e) { DATA.interfaces = null; }
  }
  if (!DATA.tools) DATA.tools = TOOLS;
  renderToolSelect();
  onToolChange();
}

// Host Bridge：向 ffos 桌面请求上下文（v:1 消息，顶层字段）；非宿主环境（直接浏览器打开）忽略。
(function initBridge() {
  function send(type, fields) {
    if (!window.parent || window.parent === window) return;
    const msg = {type: type, v: 1, appId: 'com.ffos.net-tools'};
    if (fields) Object.keys(fields).forEach(k => { msg[k] = fields[k]; });
    window.parent.postMessage(msg, '*');
  }
  window.addEventListener('message', function (event) {
    const data = event.data;
    if (!data || data.v !== 1) return;
    if (data.type === 'ffos:context') {
      const user = data.user || {};
      const badge = $('euid-badge');
      if (badge && user.name) badge.title = '用户: ' + user.name + '（角色: ' + (user.role || '') + '）';
    }
  });
  send('ffos:context', {});
})();

// 初始化：绑定导航按钮并显示概览页签（首屏）。
(function init() {
  document.querySelectorAll('nav button').forEach(b => { b.onclick = () => showTab(b.dataset.tab); });
  // 网口名点击走事件委托（读取 data-iface），避免把网口名拼进内联 onclick 的 JS 字符串导致注入/语法破坏。
  const ifaceSec = $('interfaces');
  if (ifaceSec && ifaceSec.addEventListener) {
    ifaceSec.addEventListener('click', (ev) => {
      const t = ev && ev.target;
      if (t && t.dataset && t.dataset.iface !== undefined) showIface(t.dataset.iface);
    });
  }
  loadHealth();
  showTab('overview');
})();
