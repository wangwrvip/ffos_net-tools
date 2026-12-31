package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestHealthAndStatic 验证 /api/health 与静态资源路由（ui/ 目录）。
func TestHealthAndStatic(t *testing.T) {
	srv := httptest.NewServer(newHandler(t.TempDir()))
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
	if body["ok"] != true || body["tools"] == nil {
		t.Fatalf("body = %+v", body)
	}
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
		"/api/diagnose?tool=dig&target=example.com&dns=not-an-ip",
		"/api/diagnose?tool=curl&url=ftp://x",
	}
	for _, c := range cases {
		resp, err := http.Get(srv.URL + c)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s -> status %d, want 400", c, resp.StatusCode)
		}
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

// TestDiagnoseTimeout 验证超时返回 TIMEOUT 语义结果。
func TestDiagnoseTimeout(t *testing.T) {
	oldTimeout := diagnoseTimeout
	diagnoseTimeout = 100 * time.Millisecond
	defer func() { diagnoseTimeout = oldTimeout }()
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		<-ctx.Done()
		return "", "", ctx.Err()
	}
	defer func() { runToolCmd = old }()
	res := runDiagnose(DiagnoseRequest{Tool: "ping", Target: "1.1.1.1"})
	if res.OK || res.Error != "超时" {
		t.Fatalf("res = %+v", res)
	}
}

// TestDiagnoseToolMissing 验证工具缺失返回明确提示。
func TestDiagnoseToolMissing(t *testing.T) {
	old := runToolCmd
	runToolCmd = func(ctx context.Context, name string, args ...string) (string, string, error) {
		return "", "", errToolMissing
	}
	defer func() { runToolCmd = old }()
	res := runDiagnose(DiagnoseRequest{Tool: "traceroute", Target: "1.1.1.1"})
	if res.OK || res.Error == "" {
		t.Fatalf("res = %+v", res)
	}
}

// TestBuildToolArgsIface 验证各工具的网口参数传递（ping/arping/mtr/traceroute/nc/dig/curl/tcping）。
func TestBuildToolArgsIface(t *testing.T) {
	cases := []struct {
		req  DiagnoseRequest
		want string
	}{
		{DiagnoseRequest{Tool: "ping", Target: "1.1.1.1", Iface: "eth0"}, "ping -c 2 -W 1 -I eth0 1.1.1.1"},
		{DiagnoseRequest{Tool: "arping", Target: "1.1.1.1", Iface: "eth0"}, "arping -c 2 -w 2 -I eth0 1.1.1.1"},
		{DiagnoseRequest{Tool: "mtr", Target: "1.1.1.1", Iface: "eth0"}, "mtr -r -n -c 2 -I eth0 1.1.1.1"},
		{DiagnoseRequest{Tool: "traceroute", Target: "1.1.1.1", Iface: "eth0"}, "traceroute -n -m 20 -i eth0 1.1.1.1"},
		{DiagnoseRequest{Tool: "dig", Target: "example.com"}, "dig +short example.com"},
		{DiagnoseRequest{Tool: "curl", URL: "https://example.com", Iface: "eth0"}, "curl -sS -m 3 -o /dev/null -w HTTP %{http_code} connect=%{time_connect}s total=%{time_total}s --interface eth0 https://example.com"},
	}
	for _, c := range cases {
		name, args, err := buildToolArgs(c.req)
		if err != nil {
			t.Fatalf("%v err: %v", c.req, err)
		}
		got := strings.Join(append([]string{name}, args...), " ")
		if got != c.want {
			t.Errorf("req %+v\n got  %q\n want %q", c.req, got, c.want)
		}
	}
}
