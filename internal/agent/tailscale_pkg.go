package agent

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// Tailscale package management (v0.15.0), mirroring wireguard_pkg.go:
// test seams are package vars, failures are explicit errors, never
// silent. Tailscale is not in most distro repos; the vendor's install
// script is the documented route (it wires up the official package
// source for apt/dnf/yum/apk/pacman systems and installs tailscale +
// tailscaled).

var (
	installTS = defaultInstallTS
	haveTS    = defaultHaveTS
	tsGOOS    = runtime.GOOS
	tsRunCmd  = defaultTSRunCmd
)

func defaultHaveTS() bool {
	return lookBin("tailscale") != "" && lookBin("tailscaled") != ""
}

func defaultTSRunCmd(ctx context.Context, bin string, args ...string) (string, error) {
	return runLimited(ctx, bin, args...)
}

func defaultInstallTS() error {
	if haveTS() {
		return nil
	}
	if tsGOOS != "linux" {
		return fmt.Errorf("需要 Linux 才能安装 Tailscale")
	}
	sh := lookBin("sh", "bash")
	if sh == "" {
		return fmt.Errorf("找不到 shell，无法安装 Tailscale")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := tsRunCmd(ctx, sh, "-c", "curl -fsSL https://tailscale.com/install.sh | sh")
	if err != nil {
		return fmt.Errorf("安装 Tailscale: %s", clipCmd([]byte(out), err))
	}
	if !haveTS() {
		return fmt.Errorf("安装后仍找不到 tailscale/tailscaled: %s", clipCmd([]byte(out), nil))
	}
	return nil
}

// tsService runs one service-management command for tailscaled,
// preferring systemctl and falling back to the SysV service wrapper.
// It is a seam so tests can record instead of touching the host.
var tsService = defaultTSService

func defaultTSService(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if bin := lookBin("systemctl"); bin != "" {
		out, err := tsRunCmd(ctx, bin, args...)
		if err != nil {
			return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), clipCmd([]byte(out), err))
		}
		return nil
	}
	if bin := lookBin("service"); bin != "" {
		// service <name> <action>: translate the systemctl verbs used
		// by the caller (enable --now → start; restart stays restart).
		action := args[len(args)-1]
		if action == "tailscaled" || action == "--now" {
			action = "start"
		}
		out, err := tsRunCmd(ctx, bin, "tailscaled", action)
		if err != nil {
			return fmt.Errorf("service tailscaled %s: %s", action, clipCmd([]byte(out), err))
		}
		return nil
	}
	if bin := lookBin("rc-service"); bin != "" {
		out, err := tsRunCmd(ctx, bin, "tailscaled", "start")
		if err != nil {
			return fmt.Errorf("rc-service tailscaled start: %s", clipCmd([]byte(out), err))
		}
		return nil
	}
	return fmt.Errorf("找不到 systemctl/service，无法管理 tailscaled 服务")
}
