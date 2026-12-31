package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// errToolMissing 表示所需外部命令（随包二进制与系统 PATH 均）不存在。
var errToolMissing = errors.New("tool missing")

// bundledBinDir 与 bundledLibDir 是随包运行时相对应用工作目录（安装根目录）的目录名。
// 常量而非可配置项：应用契约要求服务以应用根目录为工作目录启动，bin/ 与 lib/ 均在该目录下。
const (
	bundledBinDir = "bin"
	bundledLibDir = "lib"
)

// bundledLibPath 返回随包依赖库目录（相对应用工作目录的 ./lib）。
func bundledLibPath() string {
	return filepath.Join(".", bundledLibDir)
}

// resolveTool 定位外部命令：
// 1) 优先使用随包二进制 bin/<name>（相对应用工作目录，要求可执行）；
// 2) 否则回退系统 PATH。
// 返回命令路径与是否为随包二进制（随包二进制执行时需要追加 LD_LIBRARY_PATH）。
func resolveTool(name string) (string, bool) {
	p := filepath.Join(".", bundledBinDir, name)
	if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
		return p, true
	}
	if lp, err := exec.LookPath(name); err == nil {
		return lp, false
	}
	return "", false
}

// toolAvailable 判断外部命令是否可用（随包或系统 PATH）。
func toolAvailable(name string) bool {
	p, _ := resolveTool(name)
	return p != ""
}

// toolEnv 构造子进程环境变量：随包二进制追加 LD_LIBRARY_PATH 指向随包 lib/，
// 系统二进制沿用当前环境。
func toolEnv(bundled bool) []string {
	env := os.Environ()
	if !bundled {
		return env
	}
	libDir := bundledLibPath()
	if abs, err := filepath.Abs(libDir); err == nil {
		libDir = abs
	}
	// 移除已有 LD_LIBRARY_PATH 后写入随包 lib 目录（其优先于系统库），确保随包二进制能加载随包依赖库。
	merged := make([]string, 0, len(env)+1)
	old := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "LD_LIBRARY_PATH=") {
			old = strings.TrimPrefix(kv, "LD_LIBRARY_PATH=")
			continue
		}
		merged = append(merged, kv)
	}
	if old != "" {
		libDir = libDir + ":" + old
	}
	return append(merged, "LD_LIBRARY_PATH="+libDir)
}

// runnerFunc 是执行外部命令的可替换实现（测试时注入桩）。
// 返回 stdout、stderr 与执行错误。
type runnerFunc func(ctx context.Context, name string, args ...string) (string, string, error)

// runToolCmd 执行外部命令：使用 resolveTool 定位路径，不走 shell（argv 直传防注入）。
var runToolCmd runnerFunc = defaultRun

// toolWaitDelay 是命令退出后等待残留输出管道关闭的最长时间（避免孙进程持有管道时 cmd.Run 无限阻塞）。
const toolWaitDelay = 500 * time.Millisecond

// defaultRun 默认的外部命令执行实现。
// 子进程放入独立进程组（Setpgid）；ctx 取消/超时不仅杀直接子进程，还向整个进程组发 SIGKILL，
// 并通过 WaitDelay 兜底：若孙进程继承管道导致等待阻塞，最多 500ms 后强制关闭管道返回。
func defaultRun(ctx context.Context, name string, args ...string) (string, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	path, bundled := resolveTool(name)
	if path == "" {
		return "", "", errToolMissing
	}
	cmd, out, errb := newToolCmd(ctx, path, bundled, args...)
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// newToolCmd 构造执行外部命令的 *exec.Cmd：独立进程组、ctx 取消时杀整个进程组（含孙进程）、
// WaitDelay 兜底管道阻塞，并设置 stdio 缓冲与环境变量。供 defaultRun 使用（也是测试可观察的构造点）。
func newToolCmd(ctx context.Context, path string, bundled bool, args ...string) (*exec.Cmd, *bytes.Buffer, *bytes.Buffer) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = toolEnv(bundled)
	// 独立进程组：ctx 取消时由 Cancel 杀整个组，避免只杀直接子进程而孙进程继续运行/占管道。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// 负 pid 表示向进程组发信号；进程组已不存在时忽略 ESRCH。
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	cmd.WaitDelay = toolWaitDelay
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	return cmd, &out, &errb
}
