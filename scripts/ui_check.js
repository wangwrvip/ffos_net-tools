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
  return {
    id, tagName: tagName || 'DIV', innerHTML: '', textContent: '', title: '', value: '',
    options: [], dataset: {},
    classList: {
      toggle(name, on) { if (on === undefined) { classes.has(name) ? classes.delete(name) : classes.add(name); } else if (on) { classes.add(name); } else { classes.delete(name); } },
      contains(name) { return classes.has(name); }
    },
    focus() {}, setSelectionRange() {},
    addEventListener() {}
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
    chains: [{ name: 'INPUT', policy: 'ACCEPT', builtin: true, rules: [{ chain: 'INPUT', rule: '-A INPUT -p tcp --dport 22 -j ACCEPT', action: 'ACCEPT', proto: 'tcp', dport: '22', sport: '', src: '', dst: '', inIface: '', outIface: '', description: '对进入本机的流量：协议 TCP，目的端口 22 → 放行（允许通过）' }] }]
  },
  'api/ports': {
    source: 'ss -tunapieom --cgroup',
    entries: [{ proto: 'tcp', state: 'LISTEN', recvq: 0, sendq: 128, local: '0.0.0.0:22', peer: '0.0.0.0:*', process: 'users:(("sshd",pid=1,fd=3))', uid: '0', ino: '1', sk: '1', cgroup: '/system.slice/sshd.service', timer: '', tcpInfo: '', skmem: { r: 0, rb: 212992, t: 0, tb: 212992, f: 0, w: 0, o: 0, bl: 0, d: 0 } }]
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

  if (failures) {
    console.error('\n汇总：' + failures + ' FAIL');
    process.exit(1);
  }
  console.log('\n汇总：全部通过');
}

main().catch(err => { console.error(err); process.exit(2); });
