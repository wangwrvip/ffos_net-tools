package main

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// defaultPort 是本地直接运行且未设置 FFOS_APP_SOCKET/FFOS_APP_PORT 时的默认端口。
const defaultPort = "18090"

// apiError 构造错误信封 {"error":{"code","message"}}。
func apiError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// writeJSON 写 JSON 响应（禁止缓存：接口均为实时网络状态，避免宿主/浏览器缓存旧数据）。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// toolStatus 返回各诊断工具/外部命令在运行时的可用性。
func toolStatus() map[string]bool {
	m := map[string]bool{}
	for _, name := range []string{"ss", "ethtool", "ping", "arping", "mtr", "tracepath", "traceroute", "nc", "dig", "curl", "ip", "arp", "iptables"} {
		m[name] = toolAvailable(name)
	}
	return m
}

// newHandler 构建服务应用的 HTTP 处理器：只读网络状态 API、诊断 API 与静态前端。
func newHandler(uiDir string) http.Handler {
	mux := http.NewServeMux()
	// 并发诊断信号量：每个 handler 一个，限制同时执行的诊断数，避免并发请求堆积 10s 子进程。
	diagnoseSem := make(chan struct{}, diagnoseConcurrency)
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "euid": os.Geteuid(), "tools": toolStatus(), "time": time.Now().Format(time.RFC3339)})
	})
	mux.HandleFunc("/api/overview", func(w http.ResponseWriter, r *http.Request) {
		ifaces, defaultDev, err := collectInterfaces()
		if err != nil {
			apiError(w, 500, "UPSTREAM_ERROR", err.Error())
			return
		}
		// 概览摘要：ARP/路由/防火墙/端口的来源与计数（权限受限的防火墙给 warn，不阻断其余）。
		out := map[string]any{"defaultDev": defaultDev}
		defGw := ""
		// 路由只采集一次，同时用于默认网关与路由计数，避免两次采集耗时翻倍且结果可能不一致。
		if rts, rerr := collectRoutes(); rerr == nil {
			for _, e := range rts.Entries {
				if e.Family == "ipv4" && e.Dst == "default" && e.Gateway != "" {
					defGw = e.Gateway
					break
				}
			}
			out["routes"] = map[string]any{"total": len(rts.Entries), "rules": len(rts.Rules)}
		}
		out["defaultGateway"] = defGw
		out["interfaces"] = ifaces
		if arp, src, aerr := collectARP(); aerr == nil {
			reach := 0
			for _, e := range arp {
				if strings.Contains(e.State, "REACHABLE") {
					reach++
				}
			}
			out["arp"] = map[string]any{"source": src, "total": len(arp), "reachable": reach}
		}
		if fw, ferr := collectFirewall(); ferr == nil {
			rules := 0
			for _, c := range fw.Chains {
				rules += len(c.Rules)
			}
			out["firewall"] = map[string]any{"source": fw.Source, "chains": len(fw.Chains), "rules": rules}
		} else {
			out["firewall"] = map[string]any{"error": ferr.Error()}
		}
		if ports, perr := collectPorts(); perr == nil {
			listen, estab, unconn := 0, 0, 0
			for _, p := range ports.Entries {
				switch p.State {
				case "LISTEN":
					listen++
				case "ESTAB":
					estab++
				case "UNCONN":
					unconn++
				}
			}
			out["ports"] = map[string]any{"source": ports.Source, "total": len(ports.Entries), "listen": listen, "estab": estab, "unconn": unconn}
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("/api/interfaces", func(w http.ResponseWriter, r *http.Request) {
		ifaces, defaultDev, err := collectInterfaces()
		if err != nil {
			apiError(w, 500, "UPSTREAM_ERROR", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"defaultDev": defaultDev, "interfaces": ifaces})
	})
	mux.HandleFunc("/api/arp", func(w http.ResponseWriter, r *http.Request) {
		entries, source, err := collectARP()
		if err != nil {
			apiError(w, 500, "UPSTREAM_ERROR", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"source": source, "entries": entries})
	})
	mux.HandleFunc("/api/routes", func(w http.ResponseWriter, r *http.Request) {
		res, err := collectRoutes()
		if err != nil {
			apiError(w, 500, "UPSTREAM_ERROR", err.Error())
			return
		}
		writeJSON(w, 200, res)
	})
	mux.HandleFunc("/api/firewall", func(w http.ResponseWriter, r *http.Request) {
		res, err := collectFirewall()
		if err != nil {
			apiError(w, 500, "PERMISSION_DENIED", err.Error()+"（读取 iptables 规则需要 root 权限）")
			return
		}
		writeJSON(w, 200, res)
	})
	mux.HandleFunc("/api/ports", func(w http.ResponseWriter, r *http.Request) {
		res, err := collectPorts()
		if err != nil {
			apiError(w, 500, "UPSTREAM_ERROR", err.Error())
			return
		}
		writeJSON(w, 200, res)
	})
	mux.HandleFunc("/api/diagnose", func(w http.ResponseWriter, r *http.Request) {
		// 目标网口名校验依赖当前网口列表；采集失败时仅做格式校验（不阻断诊断）。
		known := map[string]bool{}
		if ifaces, _, err := collectInterfaces(); err == nil {
			for _, i := range ifaces {
				known[i.Name] = true
			}
		} else {
			known = nil
		}
		req, verr := validateDiagnose(r.URL.Query(), known)
		if verr != nil {
			apiError(w, 400, "INVALID_REQUEST", verr.Error())
			return
		}
		// 限制并发诊断数：诊断单次最长约 10s，并发过多会堆积子进程；超出直接返回 429 BUSY。
		select {
		case diagnoseSem <- struct{}{}:
			defer func() { <-diagnoseSem }()
		default:
			apiError(w, 429, "BUSY", "诊断请求过多，请稍后重试")
			return
		}
		// 透传请求上下文：客户端断开/取消时立即终止诊断子进程或 TCP 拨号。
		res := runDiagnose(r.Context(), req)
		writeJSON(w, 200, res)
	})
	mux.Handle("/", http.FileServer(http.Dir(uiDir)))
	return mux
}

// diagnoseConcurrency 是同时执行的诊断请求上限（包级变量，仅单测可覆盖；在 newHandler 时创建信号量）。
var diagnoseConcurrency = 4

// newHTTPServer 构造带超时配置的 HTTP 服务（ReadHeaderTimeout 防慢速请求头占用连接；IdleTimeout 限制空闲连接）。
func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

// openListener 按 ffos 应用契约创建监听：
// 优先 FFOS_APP_SOCKET 指定的 Unix socket（父目录自动创建、旧 socket 删除、权限收紧为 0600）；
// 否则监听 127.0.0.1:$FFOS_APP_PORT（未设置时用 defaultPort）。禁止绑定公网地址。
func openListener() (net.Listener, error) {
	if socket := os.Getenv("FFOS_APP_SOCKET"); socket != "" {
		_ = os.MkdirAll(filepath.Dir(socket), 0o755)
		_ = os.Remove(socket)
		ln, err := net.Listen("unix", socket)
		if err != nil {
			return nil, err
		}
		// 收紧 socket 权限为 0600（仅本机 ffos 网关访问）。
		if err := os.Chmod(socket, 0o600); err != nil {
			_ = ln.Close()
			return nil, err
		}
		return ln, nil
	}
	port := os.Getenv("FFOS_APP_PORT")
	if port == "" {
		port = defaultPort
	}
	return net.Listen("tcp", "127.0.0.1:"+port)
}

// main 根据 ffos 注入的环境变量监听 Unix socket 或 127.0.0.1 端口并启动 HTTP 服务。
func main() {
	handler := newHandler(filepath.Join(".", "ui"))
	ln, err := openListener()
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}
	log.Printf("ffos net-tools listening on %s", ln.Addr())
	if err := newHTTPServer(handler).Serve(ln); err != nil {
		log.Fatalf("serve failed: %v", err)
	}
}
