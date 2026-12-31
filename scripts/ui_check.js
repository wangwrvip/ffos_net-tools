#!/usr/bin/env node
'use strict';
// 前端自检脚本（零第三方依赖，仅用 Node 内置模块）：在最小 DOM 桩里加载 ui/app.js，
// 用固定的 API 夹具驱动 7 个页签渲染与诊断动态表单，并检查硬约束。
// 用法：node scripts/ui_check.js   （由 make test 调用；无 node 时 make test 会跳过并提示）
// 退出码：0 全部通过；1 有断言失败；2 脚本自身运行异常（如找不到 ui/app.js）。

const fs = require('fs');
const path = require('path');
const vm = require('vm');

const ROOT = path.resolve(__dirname, '..');
const APP_JS = path.join(ROOT, 'ui', 'app.js');
const INDEX_HTML = path.join(ROOT, 'ui', 'index.html');

// 断言失败计数：单条失败继续跑完，最后统一汇总，便于一次看到全部问题。
let failures = 0;
function ok(cond, msg) {
  if (!cond) { failures++; console.error('[FAIL] ' + msg); }
  else { console.log('[PASS] ' + msg); }
}

// ===== 最小 DOM 桩 =====
// 元素对象按 id 懒创建；innerHTML 存字符串，value 由测试按需设置。
function makeElement(id, tagName) {
  const classes = new Set();
  const listeners = {};
  return {
    id, tagName: tagName || 'DIV', innerHTML: '', textContent: '', title: '', value: '',
    options: [], dataset: {}, listeners,
    classList: {
      toggle(name, on) { if (on === undefined) { classes.has(name) ? classes.delete(name) : classes.add(name); } else if (on) { classes.add(name); } else { classes.delete(name); } },
      contains(name) { return classes.has(name); }
    },
    focus() {}, setSelectionRange() {},
    // 记录监听器，便于 ui_check 手动触发事件（如事件委托的网口名点击）。
    addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); }
  };
}

// 固定 API 夹具：字段与 server 实际返回结构一致（含 iface.type / overview 顶层独立字段）。
const FIXTURES = {
  'api/health': { ok: true, euid: 0, tools: { ss: true, ethtool: true, ping: true, arping: true, mtr: true, tracepath: true, traceroute: false, nc: true, dig: true, curl: true, ip: true, arp: true, iptables: true }, time: '2026-12-31T10:00:00+08:00' },
  'api/overview': {
    defaultDev: 'eth0', defaultGateway: '10.0.0.1',
    interfaces: [{ name: 'eth0', state: 'UP', speedMbps: '1000', duplex: 'Full', mac: 'aa:bb:cc:dd:ee:ff', addresses: ['10.0.0.5/24'], isDefault: true }],
    arp: { source: 'ip neigh', total: 2, reachable: 1 }, routes: { total: 3, rules: 2 },
    firewall: { source: 'iptables -S', chains: 2, rules: 1 },
    ports: { source: 'ss -tunapieom --cgroup', total: 3, listen: 1, estab: 1, unconn: 1 }
  },
  'api/interfaces': {
    defaultDev: 'eth0',
    interfaces: [{
      name: 'eth0', ifindex: 2, state: 'UP', flags: ['BROADCAST', 'UP'], mtu: 1500, mac: 'aa:bb:cc:dd:ee:ff',
      type: '1', addresses: ['10.0.0.5/24'], speedMbps: '1000', duplex: 'Full', autoneg: 'on',
      portType: 'Twisted Pair', driver: 'e1000e', link: 'yes', carrier: '1', carrierChanges: '3',
      rxBytes: '1048576', rxPackets: '100', rxErrors: '0', rxDropped: '0', txBytes: '2048', txPackets: '20',
      txErrors: '0', txDropped: '0', collisions: '0', virtual: [], isDefault: true
    }]
  },
  'api/arp': {
    source: 'ip neigh',
    entries: [{ ip: '10.0.0.1', mac: 'aa:bb:cc:dd:ee:01', dev: 'eth0', state: 'REACHABLE', source: 'ip neigh', used: 10, confirmed: 9, updated: 8, probes: 1, refcnt: 2, router: true }]
  },
  'api/routes': {
    entries: [{ family: 'ipv4', dst: 'default', gateway: '10.0.0.1', dev: 'eth0', type: 'unicast', proto: 'static', scope: 'global', metric: '100', prefsrc: '', flags: [], used: 1, expires: 2, mtu: null, table: 'main' }],
    rules: ['0:\tfrom all lookup local', '32766:\tfrom all lookup main'],
    extraTables: ['10.0.0.0/24 dev eth0 table 100 ']
  },
  'api/firewall': {
    source: 'iptables -S',
    chains: [
      { name: 'INPUT', policy: 'ACCEPT', builtin: true, rules: [{ chain: 'INPUT', rule: '-A INPUT -p tcp --dport 22 -j ACCEPT', action: 'ACCEPT', proto: 'tcp', dport: '22', sport: '', src: '', dst: '', inIface: '', outIface: '', description: '对进入本机的流量：协议 TCP，目的端口 22 → 放行（允许通过）' }] },
      // FORWARD 仅有 DROP 规则：按动作 ACCEPT 筛选时应显示「筛选后无匹配规则」，不能显示「该链当前没有规则」。
      { name: 'FORWARD', policy: 'DROP', builtin: true, rules: [{ chain: 'FORWARD', rule: '-A FORWARD -s 10.9.0.0/16 -j DROP', action: 'DROP', proto: '', dport: '', sport: '', src: '10.9.0.0/16', dst: '', inIface: '', outIface: '', description: '对经过本机转发的流量：源地址 10.9.0.0/16 → 丢弃（静默丢弃，不回复）' }] },
      // EMPTY 链没有任何规则（未筛选时提示「该链当前没有规则」）。
      { name: 'EMPTY', policy: '', builtin: false, rules: [] }
    ]
  },
  'api/ports': {
    source: 'ss -tunapieom --cgroup',
    entries: [
      { proto: 'tcp', state: 'LISTEN', recvq: 0, sendq: 128, local: '0.0.0.0:22', peer: '0.0.0.0:*', process: 'users:(("sshd",pid=1,fd=3))', uid: '0', ino: '1', sk: '1', cgroup: '/system.slice/sshd.service', timer: '', tcpInfo: '', skmem: { r: 0, rb: 212992, t: 0, tb: 212992, f: 0, w: 0, o: 0, bl: 0, d: 0 } },
      { proto: 'udp', state: 'UNCONN', recvq: 0, sendq: 0, local: '127.0.0.53:53', peer: '0.0.0.0:*', process: 'users:(("systemd-resolve",pid=777,fd=12))', uid: '101', ino: '2', sk: '2', cgroup: '/system.slice/systemd-resolved.service', timer: '', tcpInfo: '', skmem: { r: 0, rb: 212992, t: 0, tb: 212992, f: 0, w: 0, o: 0, bl: 0, d: 0 } }
    ]
  },
  'api/diagnose': { tool: 'ping', ok: true, summary: 'ping 可达', raw: '2 packets transmitted, 2 received, 0% packet loss', ping: { reachable: true, latencyMs: '0.2 ms', sent: 2, received: 2, loss: '0', raw: '' } }
};

// 记录前端实际请求的 URL，用于断言全部为相对路径且刷新按钮确实重拉。
const fetchCalls = [];
function installGlobals() {
  const elements = new Map();
  const sections = ['overview', 'diagnose', 'interfaces', 'arp', 'routes', 'firewall', 'ports'].map(id => makeElement(id, 'SECTION'));
  const navButtons = ['overview', 'diagnose', 'interfaces', 'arp', 'routes', 'firewall', 'ports'].map(id => {
    const b = makeElement('nav-' + id, 'BUTTON'); b.dataset.tab = id; return b;
  });
  const document = {
    getElementById(id) {
      if (!elements.has(id)) {
        // 诊断表单里的 f-target/f-port/f-dns/f-url 是 input，f-iface 与 d-tool 是 select；
        // 标签类型影响 ifaceOptions 是否填充网口下拉。
        const isSelect = id === 'd-tool' || id === 'f-iface';
        elements.set(id, makeElement(id, isSelect ? 'SELECT' : 'DIV'));
      }
      return elements.get(id);
    },
    querySelectorAll(sel) {
      if (sel === 'section') return sections;
      if (sel === 'nav button') return navButtons;
      return [];
    }
  };
  const window = {
    parent: null,
    addEventListener() {},
    postMessage() {}
  };
  window.parent = window; // 直接浏览器打开：无宿主父窗口，initBridge 的 postMessage 会被跳过
  const sandbox = {
    document, window, console, setTimeout, clearTimeout,
    Date, Number, String, Object, Array, Set, Math, JSON, RegExp, Error, Promise, encodeURIComponent,
    fetch: async (url) => {
      fetchCalls.push(url);
      const key = String(url).split('?')[0];
      const data = FIXTURES[key] !== undefined ? FIXTURES[key] : null;
      return { ok: data !== null, status: data !== null ? 200 : 404, json: async () => data };
    }
  };
  return { sandbox, elements, sections, navButtons, document };
}

// tick 让 await fetch 的微任务与渲染链跑完（api() 是 async，调用链路较长）。
function tick() { return new Promise(resolve => setImmediate(resolve)); }
async function settle(n) { for (let i = 0; i < (n || 8); i++) await tick(); }

async function main() {
  const code = fs.readFileSync(APP_JS, 'utf8');
  const html = fs.readFileSync(INDEX_HTML, 'utf8');
  const { sandbox, elements, document } = installGlobals();
  const ctx = vm.createContext(sandbox);

  console.log('== 静态约束检查 ==');
  ok(!/\b(alert|confirm|prompt)\s*\(/.test(code), 'ui/app.js 无 alert/confirm/prompt 调用');
  ok(!/['"`]\/api\//.test(code), 'ui/app.js 无以 / 开头的绝对 API 路径');
  ok(/api\/interfaces/.test(code) && /api\/diagnose/.test(code), 'ui/app.js 使用相对路径 api/...');
  ok(/src="\.\/app\.js"/.test(html), 'ui/index.html 以相对路径加载 ./app.js');
  const tabCount = (html.match(/data-tab="/g) || []).length;
  ok(tabCount === 7, 'ui/index.html 有 7 个页签按钮（实际 ' + tabCount + '）');

  console.log('== 加载 ui/app.js 到 DOM 桩 ==');
  vm.runInContext(code, ctx, { filename: 'ui/app.js' });
  await settle();
  ok(elements.get('overview').innerHTML.includes('默认出口网口'), '概览页签渲染出「默认出口网口」');
  ok(elements.get('overview').innerHTML.includes('网口概览'), '概览页签渲染出「网口概览」');
  ok(fetchCalls.some(u => u === 'api/overview'), '初始化拉取了 api/overview');

  console.log('== 逐页签渲染 ==');
  const checks = [
    ['interfaces', ['网口（', '显示 1 / 1 条']],
    ['arp', ['邻居表', '状态分布', 'REACHABLE']],
    ['routes', ['路由表', '策略路由规则', '其他路由表条目']],
    ['firewall', ['iptables 规则', '对进入本机的流量']],
    ['ports', ['TCP / UDP 监听与连接', 'CGroup', 'system.slice']]
  ];
  for (const [tab, needles] of checks) {
    vm.runInContext("showTab('" + tab + "')", ctx);
    await settle();
    const htmlOut = elements.get(tab).innerHTML;
    for (const n of needles) ok(htmlOut.includes(n), tab + ' 页签渲染包含「' + n + '」');
  }

  console.log('== 网口详情与网口类型 ==');
  vm.runInContext("showTab('interfaces')", ctx);
  await settle();
  vm.runInContext("showIface('eth0')", ctx);
  const detail = elements.get('iface-detail').innerHTML;
  ok(detail.includes('网口类型') && detail.includes('以太网'), '网口详情把 type=1 显示为以太网');
  ok(detail.includes('端口类型') && detail.includes('Twisted Pair'), '网口详情同时显示端口类型（portType）');
  vm.runInContext("showTab('arp')", ctx);
  ok(elements.get('iface-detail').innerHTML === '', '切换到非网口页签时清理网口详情面板');

  console.log('== 刷新按钮 ==');
  const before = fetchCalls.length;
  vm.runInContext("refreshTab('overview')", ctx);
  await settle();
  ok(fetchCalls.length > before && fetchCalls[fetchCalls.length - 1] === 'api/overview', 'refreshTab(overview) 重新请求 api/overview');
  for (const tab of ['interfaces', 'arp', 'routes', 'firewall', 'ports']) {
    const b = fetchCalls.length;
    vm.runInContext("refreshTab('" + tab + "')", ctx);
    await settle();
    ok(fetchCalls.length > b && fetchCalls.indexOf('api/' + tab, b) >= 0, 'refreshTab(' + tab + ') 重新请求 api/' + tab);
  }

  console.log('== 诊断工具下拉与动态表单 ==');
  vm.runInContext("showTab('diagnose')", ctx);
  await settle();
  const sel = document.getElementById('d-tool');
  ok(sel.innerHTML.includes('value="dig"'), '诊断下拉包含 dig');
  ok(sel.innerHTML.includes('Traceroute（未安装）'), '未安装工具在下拉中标注（未安装）');
  // 逐个工具检查动态表单字段：dig 必须出现网口下拉（P1-2 dig -b 实现后端后前端同步）。
  const expectFields = {
    ping: ['f-target', 'f-iface'], arping: ['f-target', 'f-iface'], mtr: ['f-target', 'f-iface'],
    tracepath: ['f-target'], traceroute: ['f-target', 'f-iface'],
    tcping: ['f-target', 'f-port', 'f-iface'], nc: ['f-target', 'f-port', 'f-iface'],
    dig: ['f-target', 'f-dns', 'f-iface'], curl: ['f-url', 'f-iface']
  };
  for (const [tool, fields] of Object.entries(expectFields)) {
    sel.value = tool;
    vm.runInContext('onToolChange()', ctx);
    const form = document.getElementById('d-form').innerHTML;
    for (const f of fields) ok(form.includes('id="' + f + '"'), '工具 ' + tool + ' 表单含 ' + f);
    ok(document.getElementById('d-desc').innerHTML.includes('网口能力'), '工具 ' + tool + ' 显示网口能力说明');
  }
  // 运行一次诊断，检查结果卡片渲染。
  sel.value = 'ping';
  vm.runInContext('onToolChange()', ctx);
  // 表单 HTML 以字符串返回，这里按 id 懒创建元素桩用于设置输入值（与浏览器解析后的行为等价）。
  document.getElementById('f-target').value = '10.0.0.1';
  // f-iface 由 onToolChange -> ifaceOptions('f-iface') 填充网口下拉（需 tagName 为 SELECT）。
  ok(document.getElementById('f-iface').tagName === 'SELECT' && document.getElementById('f-iface').innerHTML.includes('eth0'), '诊断表单网口下拉填充了已加载网口列表');
  document.getElementById('f-iface').value = '';
  vm.runInContext('runSelected()', ctx);
  await settle();
  const res = document.getElementById('d-result').innerHTML;
  ok(res.includes('诊断结果：Ping') && res.includes('可达') && res.includes('原始输出'), '诊断结果卡片渲染工具名/结论/原始输出');
  ok(fetchCalls.some(u => u.startsWith('api/diagnose?tool=ping')), '诊断请求为相对路径 api/diagnose?...');
  // 所有请求必须相对路径。
  ok(fetchCalls.every(u => !u.startsWith('/')), '全部请求均为相对路径（共 ' + fetchCalls.length + ' 次）');

  console.log('== 网口页：检索 / 网口名点击事件委托（P2-8）==');
  vm.runInContext("showTab('interfaces')", ctx);
  await settle();
  const ifaceHtml0 = elements.get('interfaces').innerHTML;
  // 网口名链接改为 data-iface 属性，不再使用内联 onclick 拼接 JS 字符串。
  ok(ifaceHtml0.includes('data-iface="eth0"') && !/onclick="showIface\(/.test(ifaceHtml0), '网口名链接使用 data-iface 而非内联 onclick 拼接');
  // 事件委托：触发 interfaces 区块的 click 监听器，target.dataset.iface=eth0 应打开详情。
  const ifaceSec = elements.get('interfaces');
  ok(Array.isArray(ifaceSec.listeners.click) && ifaceSec.listeners.click.length > 0, 'interfaces 区块注册了 click 事件委托');
  ifaceSec.listeners.click.forEach(fn => fn({ target: { dataset: { iface: 'eth0' } } }));
  ok(elements.get('iface-detail').innerHTML.includes('网口详情：eth0'), '事件委托点击 data-iface 打开网口详情');
  // 检索过滤生效：不匹配词显示 0 / 1。
  vm.runInContext("setQ('interfaces', 'ZZZ_NO_MATCH')", ctx);
  ok(elements.get('interfaces').innerHTML.includes('显示 0 / 1 条'), '网口页检索不匹配时显示 0 / 1 条');
  vm.runInContext("setQ('interfaces', 'e1000e')", ctx);
  ok(elements.get('interfaces').innerHTML.includes('显示 1 / 1 条'), '网口页按驱动名检索命中 1 条');
  vm.runInContext("setQ('interfaces', '')", ctx);

  console.log('== 端口页：检索与协议/状态筛选（P2-1）==');
  vm.runInContext("showTab('ports')", ctx);
  await settle();
  ok(elements.get('ports').innerHTML.includes('显示 2 / 2 条'), '端口页初始显示 2 / 2 条');
  // P2-1 回归：搜索词不应因自身出现在匹配数组而恒命中。
  vm.runInContext("setQ('ports', 'ZZZ_NO_MATCH')", ctx);
  const portsNoMatch = elements.get('ports').innerHTML;
  ok(portsNoMatch.includes('显示 0 / 2 条') && !portsNoMatch.includes('sshd'), '端口页不匹配搜索词显示 0 / 2 条（P2-1 不再恒命中）');
  vm.runInContext("setQ('ports', 'sshd')", ctx);
  ok(elements.get('ports').innerHTML.includes('显示 1 / 2 条'), '端口页按进程名检索命中 1 条');
  vm.runInContext("setQ('ports', '53')", ctx);
  ok(elements.get('ports').innerHTML.includes('显示 1 / 2 条') && elements.get('ports').innerHTML.includes('systemd-resolve'), '端口页按端口号检索命中 1 条');
  vm.runInContext("setQ('ports', '监听中')", ctx);
  ok(elements.get('ports').innerHTML.includes('显示 1 / 2 条'), '端口页按中文状态含义检索命中 1 条');
  vm.runInContext("setQ('ports', '')", ctx);
  vm.runInContext("setFilter('ports', 'proto', 'udp')", ctx);
  ok(elements.get('ports').innerHTML.includes('显示 1 / 2 条') && elements.get('ports').innerHTML.includes('UNCONN'), '端口页协议筛选 udp 命中 1 条');
  vm.runInContext("setFilter('ports', 'proto', 'all')", ctx);
  vm.runInContext("setFilter('ports', 'stateVal', 'LISTEN')", ctx);
  ok(elements.get('ports').innerHTML.includes('显示 1 / 2 条'), '端口页状态筛选 LISTEN 命中 1 条');
  vm.runInContext("setFilter('ports', 'stateVal', 'all')", ctx);

  console.log('== 防火墙页：筛选语义（P2-2）==');
  vm.runInContext("showTab('firewall')", ctx);
  await settle();
  const fwAll = elements.get('firewall').innerHTML;
  // 未筛选：EMPTY 链提示「该链当前没有规则」，有规则的 FORWARD 链正常显示规则。
  ok(fwAll.includes('无规则（该链当前没有规则'), '未筛选时 EMTPY 链显示「该链当前没有规则」');
  ok(fwAll.includes('规则 2 / 2 条') && fwAll.includes('10.9.0.0/16'), '未筛选时显示 2 条规则');
  // 按动作 ACCEPT 筛选：INPUT 命中 1 条；FORWARD 有规则但无匹配 → 提示「筛选后无匹配规则」，不得提示「该链当前没有规则」。
  vm.runInContext("setFilter('firewall', 'action', 'ACCEPT')", ctx);
  const fwAccept = elements.get('firewall').innerHTML;
  ok(fwAccept.includes('规则 1 / 2 条'), '动作筛选 ACCEPT 后显示规则 1 / 2 条');
  ok(fwAccept.includes('筛选后无匹配规则（该链共 1 条规则'), '有规则但被筛选排除的链提示「筛选后无匹配规则」');
  ok(!fwAccept.includes('无规则（该链当前没有规则'), '动作筛选时不把有规则的链误报为「该链当前没有规则」');
  // 链名检索命中 FORWARD 时应保留整条链及其规则。
  vm.runInContext("setFilter('firewall', 'action', 'all')", ctx);
  vm.runInContext("setQ('firewall', 'FORWARD')", ctx);
  ok(elements.get('firewall').innerHTML.includes('10.9.0.0/16') && elements.get('firewall').innerHTML.includes('规则 1 / 2 条'), '按链名检索 FORWARD 保留整链规则');
  // 规则文本检索：命中的链显示 1 条，未命中的链不显示。
  vm.runInContext("setQ('firewall', '22')", ctx);
  const fwQ = elements.get('firewall').innerHTML;
  ok(fwQ.includes('规则 1 / 2 条') && fwQ.includes('--dport 22') && !fwQ.includes('10.9.0.0/16'), '按规则文本检索只显示命中链');
  vm.runInContext("setQ('firewall', '')", ctx);

  console.log('== HTML 转义与 describeRule 兜底（P2-8 / P3-4）==');
  // esc 转义单引号；网口名含单引号/括号不再破坏 data-iface 属性或执行脚本。
  ok(vm.runInContext("esc(\"a'b\")", ctx) === 'a&#39;b', 'esc 转义单引号为 &#39;');
  ok(vm.runInContext("esc('<img src=x onerror=1>')", ctx) === '&lt;img src=x onerror=1&gt;', 'esc 转义尖括号');
  // 注入样例：在 DATA.interfaces 追加恶意网口名，渲染后属性值被 HTML 转义且不含原始引号/事件代码。
  vm.runInContext("DATA.interfaces.interfaces.push({name:\"a');alert(1)//\", state:'UP', flags:[], addresses:[]}); renderInterfaces()", ctx);
  const evilHtml = elements.get('interfaces').innerHTML;
  ok(!evilHtml.includes("onclick=\"showIface('a'"), '恶意网口名不进入内联 onclick');
  ok(evilHtml.includes('data-iface="a&#39;);alert(1)//"'), '恶意网口名在 data-iface 中被转义（单引号变 &#39;）');
  vm.runInContext("DATA.interfaces.interfaces.pop(); renderInterfaces()", ctx);
  // describeRule 兜底与后端一致：-m 模块跳过、--ctstate 正确、-P 策略带链名。
  const dr1 = vm.runInContext("describeRule('-A DOCKER -d 172.19.0.7/32 ! -i br0 -o br0 -p tcp -m tcp --dport 8080 -j ACCEPT', 'DOCKER')", ctx);
  ok(dr1 === '对自定义链 DOCKER：发往 172.19.0.7/32，不是从网口 br0 进入，从网口 br0 发出，协议 TCP，目的端口 8080 → 放行（允许通过）', 'describeRule 兜底与后端 description 一致');
  const dr2 = vm.runInContext("describeRule('-A INPUT -m conntrack --ctstate ESTABLISHED -j ACCEPT', 'INPUT')", ctx);
  ok(dr2.includes('连接状态 ESTABLISHED') && !dr2.includes('--ctstate'), 'describeRule 解析 -m conntrack --ctstate（去除重复不可达分支后仍生效）');
  const dr3 = vm.runInContext("describeRule('-P INPUT DROP', 'INPUT')", ctx);
  ok(dr3 === '链 INPUT 的默认策略：默认丢弃（静默丢弃，不回复）（INPUT）', 'describeRule 处理 -P 默认策略（与后端一致）');
  // portStateInfo 去重后 UNCONN 仍返回中文说明。
  const ps = vm.runInContext("portStateInfo('UNCONN')", ctx);
  ok(ps[0] === '未连接' && ps[1].includes('UDP'), 'portStateInfo UNCONN 中文说明保留');

  if (failures) {
    console.error('\n汇总：' + failures + ' FAIL');
    process.exit(1);
  }
  console.log('\n汇总：全部通过');
}

main().catch(err => { console.error(err); process.exit(2); });
