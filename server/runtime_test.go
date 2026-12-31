package main

import (
	"os"
	"path/filepath"
	"testing"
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
