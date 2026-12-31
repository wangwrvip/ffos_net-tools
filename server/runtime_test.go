package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestResolveToolFallback 验证 resolveTool 优先随包 bin/，缺失时回退系统 PATH。
func TestResolveToolFallback(t *testing.T) {
	// 工作目录为 server/，bin/ 在项目根；切换到临时目录隔离随包路径。
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	// 无随包 bin/，回退系统 PATH（把 PATH 指向临时目录并放一个假命令）。
	binDir := filepath.Join(dir, "sysbin")
	_ = os.MkdirAll(binDir, 0o755)
	if err := os.WriteFile(filepath.Join(binDir, "fakecmd"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if p, bundled := resolveTool("fakecmd"); p == "" || bundled {
		t.Fatalf("expected system fallback, got %q bundled=%v", p, bundled)
	}
	if !toolAvailable("fakecmd") || toolAvailable("no-such-cmd") {
		t.Fatal("toolAvailable 判断异常")
	}
}

// TestDefaultRunKillsProcessGroup 验证 P3-8：命令派生孙进程且孙进程持有输出管道时，
// ctx 超时后 defaultRun 按进程组终止并借助 WaitDelay 及时返回，不阻塞到孙进程自然退出。
func TestDefaultRunKillsProcessGroup(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("需要 /bin/sh")
	}
	t.Setenv("PATH", "/bin:/usr/bin")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	// 子进程再启动孙进程 sleep 10，并让孙进程继承 stdout/stderr 管道。
	out, _, err := defaultRun(ctx, "sh", "-c", "sleep 10 & echo started; sleep 10")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("超时应返回错误，out=%q", out)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("孙进程持有管道导致阻塞 %v（期望 < 3s）", elapsed)
	}
	if !strings.Contains(out, "started") {
		t.Fatalf("out = %q", out)
	}
}
