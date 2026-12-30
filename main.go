// AirBridge is a local two-endpoint server. Only loopback accepts the host capability.
package main

import (
	"context"
	"crypto/tls"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

//go:embed web
var assets embed.FS
var frontend = func() http.Handler {
	f, _ := fs.Sub(assets, "web")
	return http.FileServerFS(f)
}()

func chooseIP(arg string, ips []string) (string, error) {
	if len(ips) == 0 {
		return "", fmt.Errorf("no private IPv4 found; connect to your local network")
	}
	if arg == "" {
		return ips[0], nil
	}
	for _, ip := range ips {
		if ip == arg {
			return ip, nil
		}
	}
	return "", fmt.Errorf("-ip must be one of %s", strings.Join(ips, ", "))
}

func main() {
	if err := run(); err != nil {
		reportError(err)
		os.Exit(1)
	}
}

func run() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	ip := flag.String("ip", "", "one local private IPv4")
	pick := flag.Bool("pick", false, "choose a LAN interface by number or matching the phone Wi-Fi IPv4")
	port := flag.Int("port", 8765, "port for LAN and loopback")
	data := flag.String("data", filepath.Join(config, "AirBridge"), "local database directory")
	dir := flag.String("dir", "", "absolute receive directory (saved)")
	quota := flag.Int64("quota", 20, "maximum retained and reserved GiB")
	cert := flag.String("cert", "", "LAN TLS certificate chain PEM")
	key := flag.String("key", "", "LAN TLS private key PEM")
	noOpen := flag.Bool("no-open", false, "do not launch Windows browser")
	flag.Parse()
	if alreadyRunning(*pick) {
		return nil
	}
	selected, err := chooseNetwork(*ip, *pick)
	if err != nil || selected == "" {
		return err
	}
	if *port < 1 || *port > 65535 || *quota < 1 || *quota > 8192 {
		return fmt.Errorf("端口应在 1 至 65535 之间，配额应在 1 至 8192 GiB 之间")
	}
	lanAddr := fmt.Sprintf("%s:%d", selected, *port)
	localAddr := fmt.Sprintf("127.0.0.1:%d", *port)
	lan, err := net.Listen("tcp4", lanAddr)
	if err != nil {
		return fmt.Errorf("无法启动局域网服务。若旧版仍在运行，请先在旧窗口按 Ctrl+C 退出。\n%w", err)
	}
	defer lan.Close()
	local, err := net.Listen("tcp4", localAddr)
	if err != nil {
		return fmt.Errorf("本机端口可能已被占用，请先退出旧版随传。\n%w", err)
	}
	defer local.Close()
	scheme := "http"
	if *cert != "" || *key != "" {
		pair, err := tls.LoadX509KeyPair(*cert, *key)
		if err != nil {
			return err
		}
		lan = tls.NewListener(lan, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
		scheme = "https"
	}
	s, err := openStore(*data, filepath.Join(home, "Downloads", "AirBridge"), *quota<<30)
	if err != nil {
		return fmt.Errorf("无法打开数据库，请先退出其他随传进程。\n%w", err)
	}
	defer s.db.Close()
	if *dir != "" {
		if err := s.setDir(*dir); err != nil {
			return err
		}
	}
	s.lan = scheme + "://" + lanAddr
	hostURL := "http://" + localAddr
	if *port == 80 {
		hostURL = "http://127.0.0.1"
	}
	if *port == 80 && scheme == "http" || *port == 443 && scheme == "https" {
		s.lan = scheme + "://" + selected
	}
	launch := hostURL + "/#host=" + s.secret
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var servers []*http.Server
	serveErrors := make(chan error, 2)
	for _, ln := range []net.Listener{lan, local} {
		isLocal := ln == local
		origin := s.lan
		if isLocal {
			origin = hostURL
		}
		srv := &http.Server{Handler: s.handler(origin, isLocal), ReadHeaderTimeout: 8 * time.Second,
			ReadTimeout: 2 * time.Minute, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16384}
		servers = append(servers, srv)
		go func() {
			if err := srv.Serve(ln); err != http.ErrServerClosed {
				serveErrors <- err
				stop()
			}
		}()
	}
	expired := make(chan struct{})
	go func() {
		defer close(expired)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.expire()
			case <-ctx.Done():
				return
			}
		}
	}()
	// The desktop message loop must stay on the main COM apartment thread.
	uiErr := runFrontend(ctx, s, launch, *noOpen)
	stop()
	timeout, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	for _, srv := range servers {
		if srv.Shutdown(timeout) != nil {
			srv.Close()
		}
	}
	<-expired
	select {
	case err := <-serveErrors:
		return err
	default:
		return uiErr
	}
}
