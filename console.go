//go:build !windows || !desktop

package main

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"strings"
)

func reportError(err error)         { log.Print(err) }
func alreadyRunning(pick bool) bool { return false }

func chooseNetwork(address string, pick bool) (string, error) {
	return startupIP(address, pick)
}

func runFrontend(ctx context.Context, s *service, launch string, noOpen bool) error {
	fmt.Println("Receive:", s.dir)
	fmt.Println("LAN:", s.lan)
	fmt.Println("请在手机系统浏览器打开上方 LAN 地址。如果扫码无法连接，请退出后使用 Connect-AirBridge.cmd 选网卡。")
	if strings.HasPrefix(s.lan, "http://") {
		fmt.Println("HTTP is unencrypted. Use only on a trusted private network.")
	}
	fmt.Println("Host only - keep private:", launch)
	fmt.Println("Press Ctrl+C to stop.")
	if !noOpen && runtime.GOOS == "windows" {
		if err := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", launch).Start(); err != nil {
			log.Println(err)
		}
	}
	<-ctx.Done()
	return nil
}
