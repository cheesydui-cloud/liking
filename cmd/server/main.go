package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	// The production image is FROM scratch: no /usr/share/zoneinfo.
	// Without the embedded tz database every time.LoadLocation call
	// fails there, which made PUT /api/settings reject every timezone
	// with 「时区无效」 (v0.14.1 fix). Host runs never saw it because
	// the host OS ships zoneinfo.
	_ "time/tzdata"

	"liking/internal/db"
	"liking/internal/server"
	"liking/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	var (
		addr, dbPath, bootstrapPw    string
		bootstrapPwFile              string
		resetAdminPw, resetAdminUser string
		resetAdminPwFile             string
	)
	fs := flag.NewFlagSet("liking-server", flag.ExitOnError)
	fs.StringVar(&addr, "addr", "127.0.0.1:8899", "panel HTTP address")
	fs.StringVar(&dbPath, "db", "data/panel.db", "SQLite database path")
	fs.StringVar(&bootstrapPw, "bootstrap-admin-password", "", "set admin password on first boot")
	fs.StringVar(&bootstrapPwFile, "bootstrap-admin-password-file", "", "read first-boot admin password from a file")
	fs.StringVar(&resetAdminPw, "reset-admin-password", "", "reset admin password and exit")
	fs.StringVar(&resetAdminPwFile, "reset-admin-password-file", "", "read admin reset password from a file and exit")
	fs.StringVar(&resetAdminUser, "reset-admin-username", "admin", "admin username for reset")
	showVer := fs.Bool("version", false, "print version")
	healthURL := fs.String("health", "", "GET a loopback /healthz URL and exit")
	dockerUpgrade := fs.Bool("docker-upgrade", false, "rebuild the panel image and recreate the container")
	dockerTarget := fs.String("docker-target", "", "container id to recreate")
	dockerRelease := fs.String("docker-release", "", "release tag to install")
	_ = fs.Parse(args)
	if *showVer {
		fmt.Println(version.Version)
		return 0
	}
	if *healthURL != "" {
		if err := server.CheckHealthURL(*healthURL); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	// 助手容器只负责下载、构建和替换，不能打开 panel.db。
	if *dockerUpgrade {
		if err := server.RunDockerUpgrade(*dockerTarget, *dockerRelease); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if bootstrapPw != "" && bootstrapPwFile != "" {
		fmt.Fprintln(os.Stderr, "bootstrap password and password file cannot be used together")
		return 2
	}
	if bootstrapPwFile != "" {
		b, err := os.ReadFile(bootstrapPwFile)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(os.Stderr, "read bootstrap password:", err)
				return 1
			}
		} else {
			bootstrapPw = strings.TrimRight(string(b), "\r\n")
			for i := range b {
				b[i] = 0
			}
			if bootstrapPw == "" {
				fmt.Fprintln(os.Stderr, "bootstrap password file is empty")
				return 1
			}
		}
	}

	if resetAdminPw != "" && resetAdminPwFile != "" {
		fmt.Fprintln(os.Stderr, "reset password and password file cannot be used together")
		return 2
	}
	if resetAdminPwFile != "" {
		b, err := os.ReadFile(resetAdminPwFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "read reset password:", err)
			return 1
		}
		resetAdminPw = strings.TrimRight(string(b), "\r\n")
		for i := range b {
			b[i] = 0
		}
		if resetAdminPw == "" {
			fmt.Fprintln(os.Stderr, "reset password file is empty")
			return 1
		}
	}

	if resetAdminPw != "" {
		d, err := db.Open(dbPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer d.Close()
		msg, err := server.ResetAdminPassword(d, resetAdminUser, resetAdminPw)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(msg)
		return 0
	}

	d, err := db.Open(dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer d.Close()
	if err := bootstrap(d, bootstrapPw); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}

	srv, err := server.New(d)
	if err != nil {
		log.Fatalf("server: %v", err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	wrapped, err := srv.WrapListener(ln)
	if err != nil {
		_ = ln.Close()
		log.Fatalf("panel TLS: %v", err)
	}
	ln = wrapped
	httpSrv := &http.Server{
		Handler:           srv.Router(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	go func() {
		log.Printf("liking-server %s listening on %s", version.Version, addr)
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	return 0
}

func bootstrap(d *sql.DB, pw string) error {
	n, err := db.CountUsers(d)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	generated := pw == ""
	if generated {
		pw, err = db.RandomHex(16)
		if err != nil {
			return err
		}
	}
	hash, err := server.HashPassword(pw)
	if err != nil {
		return err
	}
	if _, err := db.CreateUser(d, "admin", hash, "admin", ""); err != nil {
		return err
	}
	_ = db.SetSetting(d, "panel_name", "liking")
	fmt.Println("================================================")
	fmt.Println(" 首次启动 - 已创建管理员账号")
	fmt.Println(" 用户名: admin")
	if generated {
		fmt.Println(" 密  码:", pw)
		fmt.Println(" 请妥善保存。可通过 --bootstrap-admin-password 自定义。")
	} else {
		fmt.Println(" 密码已按指定值设置（为安全起见不写入日志）")
	}
	fmt.Println("================================================")
	return nil
}
