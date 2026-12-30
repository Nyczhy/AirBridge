package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Discover candidates locally, without contacting a DNS server or external service.
type adapterInfo struct {
	description   string
	wifi, gateway bool
}
type lanChoice struct {
	name   string
	ip     string
	subnet *net.IPNet
	info   adapterInfo
	tunnel bool
}

func (c lanChoice) rank() int {
	name := strings.ToLower(c.name + " " + c.info.description)
	for _, token := range []string{"virtualbox", "vmware", "vethernet", "hyper-v", "wsl", "docker", "vpn", "tailscale", "wireguard", "zerotier", "hamachi", "loopback", "wintun", "tun adapter", "tap-windows", "wi-fi direct", "虚拟"} {
		if strings.Contains(name, token) {
			return -1
		}
	}
	if c.tunnel {
		return -1
	}
	rank := 0
	if c.info.gateway {
		rank += 4
	}
	if c.info.wifi || strings.Contains(name, "wi-fi") || strings.Contains(name, "wlan") || strings.Contains(name, "无线局域网") {
		rank += 2
	}
	if strings.Contains(name, "ethernet") || strings.Contains(name, "以太网") {
		rank++
	}
	return rank
}

func interfaces() []lanChoice {
	cards, _ := net.Interfaces()
	meta := adapterMetadata()
	var candidates []lanChoice
	for _, card := range cards {
		if card.Flags&net.FlagUp == 0 || card.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := card.Addrs()
		for _, addr := range addrs {
			ip, subnet, err := net.ParseCIDR(addr.String())
			if err != nil || ip.To4() == nil || !ip.IsPrivate() {
				continue
			}
			candidates = append(candidates, lanChoice{name: card.Name, ip: ip.String(), subnet: subnet, info: meta[card.Index], tunnel: card.Flags&net.FlagPointToPoint != 0})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].rank() > candidates[j].rank() })
	return candidates
}

func selectInterface(options []lanChoice, answer string) (string, error) {
	if len(options) == 0 {
		return "", fmt.Errorf("没有可用的私网 IPv4，请先连接 Wi-Fi 或以太网")
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return options[0].ip, nil
	}
	if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(options) {
		return options[n-1].ip, nil
	}
	ip := net.ParseIP(answer)
	if ip == nil || ip.To4() == nil || !ip.IsPrivate() {
		return "", fmt.Errorf("请输入列表中的序号，或手机 Wi-Fi 设置里的私网 IPv4 地址")
	}
	var matched []string
	for _, c := range options {
		if ip.String() == c.ip {
			return "", fmt.Errorf("这是电脑的地址，请直接输入对应网卡的序号")
		}
		// A broad virtual default route cannot tell which network the phone is on.
		ones, _ := c.subnet.Mask.Size()
		if ones > 0 && c.subnet.Contains(ip) {
			matched = append(matched, c.ip)
		}
	}
	if len(matched) == 1 {
		return matched[0], nil
	}
	if len(matched) > 1 {
		return "", fmt.Errorf("多张网卡匹配，请按名称输入序号")
	}
	return "", fmt.Errorf("没有匹配的子网，请确认手机和电脑连在同一路由器上，或直接选择网卡序号")
}

func promptNetwork(in io.Reader, out io.Writer, options []lanChoice) (string, error) {
	if len(options) == 0 {
		return selectInterface(options, "")
	}
	reader := bufio.NewScanner(in)
	for {
		fmt.Fprint(out, "\n请输入手机 Wi-Fi 设置里的 IPv4 地址，或输入电脑网卡序号。直接回车使用第一项。\n> ")
		if !reader.Scan() {
			return "", fmt.Errorf("未选择网卡")
		}
		ip, err := selectInterface(options, reader.Text())
		if err == nil {
			return ip, nil
		}
		fmt.Fprintln(out, err)
	}
}

func startupIP(address string, pick bool) (string, error) {
	options := interfaces()
	var ips []string
	fmt.Println("电脑上可用的局域网地址")
	for i, c := range options {
		ips = append(ips, c.ip)
		fmt.Printf("  [%d] %s   %s\n", i+1, c.name, c.ip)
	}
	if pick && address == "" {
		selected, err := promptNetwork(os.Stdin, os.Stdout, options)
		if err != nil {
			return "", err
		}
		address = selected
	}
	return chooseIP(address, ips)
}
