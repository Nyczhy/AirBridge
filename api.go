package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/skip2/go-qrcode"
)

type input struct {
	Name, Kind, To, Text, Code, Secret, Dir string
	Size                                    int64
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
func ok(w http.ResponseWriter, value any) { json.NewEncoder(w).Encode(value) }
func safeLabel(str string, limit int) bool {
	return strings.TrimSpace(str) != "" && utf8.RuneCountInString(str) <= limit &&
		strings.IndexFunc(str, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}
func (s *service) login(w http.ResponseWriter, r *http.Request, local bool, in input) {
	d := s.devices[host]
	token := in.Secret
	if local {
		if subtle.ConstantTimeCompare([]byte(s.secret), []byte(in.Secret)) != 1 {
			fail(w, 403, "请使用启动窗口中的本机链接")
			return
		}
	} else {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		now := time.Now()
		a := s.attempts[ip]
		if a.until.Before(now) {
			a = attempt{until: now.Add(2 * time.Minute)}
		}
		if a.count >= 5 {
			fail(w, 429, "尝试次数过多，请两分钟后再试")
			return
		}
		name := strings.TrimSpace(in.Name)
		if !safeLabel(name, 32) || (in.Kind != "phone" && in.Kind != "tablet" && in.Kind != "desktop") {
			fail(w, 400, "设备名称或类型无效")
			return
		}
		if s.code == "" || !now.Before(s.deadline) || subtle.ConstantTimeCompare([]byte(s.code), []byte(in.Code)) != 1 {
			a.count++
			s.attempts[ip] = a
			s.failures++
			if s.failures >= 5 {
				s.code = ""
			}
			fail(w, 403, "配对码错误或已失效，请在电脑上查看")
			return
		}
		if len(s.devices) >= 33 {
			fail(w, 409, "配对设备已达上限，请先移除旧设备")
			return
		}
		token = random(32)
		d = &session{Device: Device{ID: random(12), Name: name, Kind: in.Kind}, Hash: digest(token), Expires: now.Add(lifetime), stopped: make(chan struct{})}
		if s.persist("d"+d.ID, d) != nil {
			fail(w, 500, "无法保存设备")
			return
		}
		s.devices[d.ID] = d
		s.code = ""
		delete(s.attempts, ip)
	}
	d.seen = time.Now()
	http.SetCookie(w, &http.Cookie{Name: "airbridge", Value: d.ID + "." + token, Path: "/", MaxAge: int(lifetime.Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	ok(w, d.Device)
}
func (s *service) authenticate(r *http.Request, local bool) *session {
	c, err := r.Cookie("airbridge")
	if err != nil {
		return nil
	}
	id, key, found := strings.Cut(c.Value, ".")
	d := s.devices[id]
	if !found || (id == host) != local || d == nil || (id != host && time.Now().After(d.Expires)) ||
		subtle.ConstantTimeCompare([]byte(d.Hash), []byte(digest(key))) != 1 {
		return nil
	}
	d.seen = time.Now()
	return d
}

func (s *service) handler(origin string, local bool) http.Handler {
	u, _ := url.Parse(origin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		remote := net.ParseIP(ip)
		if !remote.IsLoopback() && (local || !remote.IsPrivate()) {
			http.Error(w, "Private network only", 403)
			return
		}
		if r.Host != u.Host {
			http.Error(w, "Invalid Host", 403)
			return
		}
		path := r.URL.Path
		if len(path) > 512 || len(r.URL.RawQuery) > 512 {
			http.Error(w, "URI too long", 414)
			return
		}
		if !strings.HasPrefix(path, "/api/") {
			if r.Method != "GET" || (path != "/" && strings.Contains(path[1:], "/")) {
				http.NotFound(w, r)
				return
			}
			if !local && path == "/" {
				s.Lock()
				s.lanPageSeen = true
				s.Unlock()
			}
			frontend.ServeHTTP(w, r)
			return
		}
		h.Set("Content-Type", "application/json; charset=utf-8")
		method := r.Method
		get := method == "GET" || method == "HEAD"
		parts := strings.Split(strings.TrimPrefix(path, "/api/"), "/")
		download := len(parts) == 3 && parts[0] == "items" && parts[2] == "file" && get
		site := r.Header.Get("Sec-Fetch-Site")
		orig := r.Header.Get("Origin")
		if (!download && r.Header.Get("X-AirBridge") != "1") ||
			(site != "" && site != "same-origin" && site != "none") ||
			(orig != origin && (!get || orig != "")) {
			fail(w, 403, "请求来源不受信任")
			return
		}
		var in input
		if method == "POST" {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
			if err != nil || (len(data) > 0 && json.Unmarshal(data, &in) != nil) {
				fail(w, 400, "请求内容不正确")
				return
			}
		}
		s.Lock()
		if path == "/api/login" && method == "POST" {
			defer s.Unlock()
			s.login(w, r, local, in)
			return
		}
		d := s.authenticate(r, local)
		if d == nil {
			s.Unlock()
			fail(w, 401, "请先配对")
			return
		}
		if len(parts) == 3 && parts[0] == "items" && (download || (parts[2] == "chunk" && method == "PUT")) {
			select {
			case s.streams <- struct{}{}:
				defer func() { <-s.streams }()
			default:
				s.Unlock()
				fail(w, 503, "传输繁忙，请重试")
				return
			}
			// Both streaming paths release the lock before network I/O.
			if download {
				s.download(w, r, d, parts[1])
			} else {
				s.upload(w, r, d, parts[1])
			}
			return
		}
		status, result := s.route(d.ID, method, path, parts, in)
		s.Unlock()
		if status != 200 {
			fail(w, status, result.(string))
			return
		}
		if data, isPNG := result.([]byte); isPNG {
			h.Set("Content-Type", "image/png")
			w.Write(data)
			return
		}
		ok(w, result)
	})
}
func (s *service) route(id, method, path string, p []string, in input) (int, any) {
	if method == "GET" && path == "/api/state" {
		return 200, s.state(id)
	}
	if id == host {
		switch method + " " + path {
		case "POST /api/code":
			num, err := rand.Int(rand.Reader, big.NewInt(1000000))
			if err != nil {
				return 500, "生成失败"
			}
			s.code = fmt.Sprintf("%06d", num)
			s.lanPageSeen = false
			s.failures = 0
			s.deadline = time.Now().Add(2 * time.Minute)
			return 200, s.state(id)
		case "GET /api/qr":
			data, err := qrcode.Encode(s.lan, qrcode.Medium, 320)
			if err != nil {
				return 500, "二维码生成失败"
			}
			return 200, data
		case "POST /api/directory":
			if s.setDir(in.Dir) != nil {
				return 400, "请选择已有、可写的本地绝对路径"
			}
			return 200, s.state(id)
		}
		if len(p) == 2 && p[0] == "devices" && method == "DELETE" && p[1] != host && s.devices[p[1]] != nil {
			if s.revoke(p[1]) != nil {
				return 500, "撤销失败"
			}
			return 200, true
		}
	}
	if method == "POST" && path == "/api/items" {
		return s.create(id, in)
	}
	if len(p) >= 2 && p[0] == "items" {
		t, found := s.items[p[1]]
		if !found || (t.From != id && t.To != id) || (t.Hidden && id != host) {
			return 404, "记录不存在"
		}
		if len(p) == 2 && method == "GET" {
			return 200, t.Transfer
		}
		if len(p) == 3 && p[2] == "cancel" && method == "POST" {
			if s.busy[t.ID] {
				return 409, "等待写入结束后重试"
			}
			if t.Status != "uploading" {
				return 409, "传输已结束"
			}
			if s.cancel(t) != nil {
				return 500, "清理未完成，请重试"
			}
			return 200, true
		}
		if len(p) == 2 && method == "DELETE" {
			if t.Status == "uploading" {
				return 409, "请先取消传输"
			}
			if id != host {
				t.Hidden = true
				if s.save(t) != nil {
					return 500, "清理失败"
				}
			} else {
				if s.remove(t) != nil {
					return 500, "清理失败，请确认文件未被占用且目录可访问"
				}
			}
			return 200, true
		}
	}
	return 404, "请求无效"
}
