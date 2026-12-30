//go:build windows && desktop

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/lxn/win"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const title = "AirBridge 随传"
const className = "AirBridge.LocalDesktop.Window"

// Optional first-run hint, supplied only for a private build. It is never a
// substitute for a currently assigned private address or an explicit preference.
var initialLAN string

func wide(s string) *uint16 { return windows.StringToUTF16Ptr(s) }

func reportError(err error) {
	win.MessageBox(0, wide(err.Error()), wide(title), win.MB_OK|win.MB_ICONERROR)
}

func alreadyRunning(pick bool) bool {
	h := win.FindWindow(wide(className), nil)
	if h == 0 {
		return false
	}
	if win.IsIconic(h) {
		win.ShowWindow(h, win.SW_RESTORE)
	}
	win.SetForegroundWindow(h)
	if pick {
		win.MessageBox(h, wide("请先关闭随传主窗口，再从开始菜单打开「AirBridge 选择网卡」。"), wide(title), win.MB_OK)
	}
	return true
}

func chooseNetwork(address string, pick bool) (string, error) {
	version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil || version == "" {
		return "", fmt.Errorf("未检测到 Microsoft Edge WebView2 运行时。请在微软官网下载并安装 Evergreen WebView2 Runtime (x64)，再双击桌面图标。\nhttps://developer.microsoft.com/microsoft-edge/webview2/")
	}
	local, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	options := interfaces()
	if len(options) == 0 {
		return selectInterface(options, "")
	}
	if address != "" {
		var ips []string
		for _, c := range options {
			ips = append(ips, c.ip)
		}
		return chooseIP(address, ips)
	}
	path := filepath.Join(local, "AirBridge", "adapter.json")
	saved := loadPreference(path, initialLAN)
	selected := saved.match(options)
	// A disappearing adapter must not silently switch to a different network.
	if pick || (selected == "" && (saved.Name != "" || len(options) > 1 || options[0].rank() < 0)) {
		selected = ""
		for i := 0; selected == ""; i = (i + 1) % len(options) {
			c := options[i]
			prompt := fmt.Sprintf("使用这张网卡连接手机吗？（%d / %d）\n\n%s\n%s\n\n选「是」记住网卡，选「否」查看下一张。\n请仅使用可信的专用网络。", i+1, len(options), c.name, c.ip)
			switch win.MessageBox(0, wide(prompt), wide("AirBridge 选择网卡"), win.MB_YESNOCANCEL) {
			case win.IDYES:
				selected = c.ip
			case win.IDNO:
				continue
			default:
				return "", nil
			}
		}
	}
	if selected == "" {
		selected = options[0].ip
	}
	for _, c := range options {
		if c.ip == selected {
			p := networkPreference{Name: c.name, IP: selected}
			if p != saved {
				if err := p.save(path); err != nil {
					return "", fmt.Errorf("无法保存网卡选择。\n%w", err)
				}
			}
			return selected, nil
		}
	}
	return "", fmt.Errorf("网卡已断开，请检查网络后重试")
}

func centerWindow(h win.HWND) {
	var monitor win.MONITORINFO
	monitor.CbSize = uint32(unsafe.Sizeof(monitor))
	if !win.GetMonitorInfo(win.MonitorFromWindow(h, win.MONITOR_DEFAULTTOPRIMARY), &monitor) {
		return
	}
	r := monitor.RcWork
	dpi := int32(win.GetDpiForWindow(h))
	w := min(1180*dpi/96, r.Right-r.Left)
	height := min(860*dpi/96, r.Bottom-r.Top)
	win.SetWindowPos(h, 0, r.Left+(r.Right-r.Left-w)/2, r.Top+(r.Bottom-r.Top-height)/2, w, height, win.SWP_NOZORDER|win.SWP_NOACTIVATE)
}

func runFrontend(ctx context.Context, s *service, launch string, _ bool) error {
	// edge initializes a single-threaded COM apartment on the startup thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	local, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	view := edge.NewChromium()
	view.DataPath = filepath.Join(local, "AirBridge", "WebView2")
	view.SetErrorCallback(func(err error) {
		reportError(fmt.Errorf("无法初始化桌面窗口，请检查 WebView2 运行时。\n%w", err))
		os.Exit(1)
	})
	ready := false
	wndproc := func(h win.HWND, msg uint32, wp, lp uintptr) uintptr {
		switch msg {
		case win.WM_SIZE:
			if ready && !win.IsIconic(h) {
				view.Resize()
			}
		case win.WM_MOVE:
			if ready {
				_ = view.NotifyParentWindowPositionChanged()
			}
		case win.WM_SETFOCUS:
			if ready {
				view.Focus()
			}
		case win.WM_CLOSE:
			if ready && ctx.Err() == nil && len(s.streams) > 0 {
				if win.MessageBox(h, wide("文件正在传输。关闭随传会中断连接，确定退出吗？"), wide(title), win.MB_YESNO|win.MB_DEFBUTTON2) != win.IDYES {
					return 0
				}
			}
			ready = false
			view.ShuttingDown()
			win.DestroyWindow(h)
			return 0
		case win.WM_DESTROY:
			win.PostQuitMessage(0)
			return 0
		}
		return win.DefWindowProc(h, msg, wp, lp)
	}
	instance := win.GetModuleHandle(nil)
	icon := win.LoadIcon(instance, win.MAKEINTRESOURCE(1))
	wc := win.WNDCLASSEX{
		HInstance: instance, LpszClassName: wide(className),
		LpfnWndProc: windows.NewCallback(wndproc),
		HCursor:     win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_ARROW)),
		HIcon:       icon, HIconSm: icon,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		return fmt.Errorf("无法注册随传窗口")
	}
	h := win.CreateWindowEx(0, wc.LpszClassName, wide(title), win.WS_OVERLAPPEDWINDOW|win.WS_CLIPCHILDREN, 0, 0, 1000, 720, 0, 0, instance, nil)
	if h == 0 {
		return fmt.Errorf("无法创建随传窗口")
	}
	centerWindow(h)
	if !view.Embed(uintptr(h)) {
		return fmt.Errorf("无法加载 WebView2 运行时")
	}
	settings, err := view.GetSettings()
	if err != nil {
		return err
	}
	if err := settings.PutAreDevToolsEnabled(false); err != nil {
		return err
	}
	if err := settings.PutAreDefaultContextMenusEnabled(false); err != nil {
		return err
	}
	if err := settings.PutAreHostObjectsAllowed(false); err != nil {
		return err
	}
	if err := settings.PutIsWebMessageEnabled(false); err != nil {
		return err
	}
	if err := settings.PutIsStatusBarEnabled(false); err != nil {
		return err
	}
	view.Init("window.airBridgeDesktop = true;")
	// No host objects, RPC or clipboard-read grants. The loopback server still
	// checks origin, session and file ownership exactly as for a browser host.
	view.Resize()
	if err := view.Show(); err != nil {
		return err
	}
	view.Navigate(launch)
	ready = true
	win.ShowWindow(h, win.SW_SHOWNORMAL)
	win.UpdateWindow(h)
	// The HTTP goroutines may request shutdown, but all window and COM calls
	// except for posting the close message stay on this thread.
	unwatch := context.AfterFunc(ctx, func() { win.PostMessage(h, win.WM_CLOSE, 0, 0) })
	defer unwatch()
	var msg win.MSG
	for {
		switch win.GetMessage(&msg, 0, 0, 0) {
		case 0:
			return nil
		case -1:
			return fmt.Errorf("Windows 消息循环中断")
		}
		win.TranslateMessage(&msg)
		win.DispatchMessage(&msg)
	}
}
