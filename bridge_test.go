package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type client struct {
	t      *testing.T
	url    string
	cookie *http.Cookie
}

func (c *client) call(method, path string, payload any, status int, headers ...string) []byte {
	c.t.Helper()
	var data []byte
	switch v := payload.(type) {
	case []byte:
		data = v
	case nil:
	default:
		data, _ = json.Marshal(v)
	}
	req, _ := http.NewRequest(method, c.url+"/api/"+path, bytes.NewReader(data))
	req.Header.Set("Origin", c.url)
	req.Header.Set("X-AirBridge", "1")
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if res.StatusCode != status {
		c.t.Fatalf("%s %s: got %d, want %d: %.160s", method, path, res.StatusCode, status, b)
	}
	if cookies := res.Cookies(); len(cookies) > 0 {
		c.cookie = cookies[0]
	}
	return b
}
func value(b []byte, key string) string {
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	dec.Decode(&obj)
	return fmt.Sprint(obj[key])
}
func start(t *testing.T, folder string) (*service, *client, *client, func()) {
	t.Helper()
	s, err := openStore(folder, filepath.Join(folder, "files"), 5<<30)
	if err != nil {
		t.Fatal(err)
	}
	serve := func(local bool) (*client, *httptest.Server) {
		srv := httptest.NewUnstartedServer(nil)
		addr := "http://" + srv.Listener.Addr().String()
		if !local {
			s.lan = addr
		}
		srv.Config.Handler = s.handler(addr, local)
		srv.Start()
		return &client{t, addr, nil}, srv
	}
	h, a := serve(true)
	p, b := serve(false)
	h.call("POST", "login", input{Secret: s.secret}, 200)
	return s, h, p, func() { a.Close(); b.Close(); s.db.Close() }
}
func pair(h, p *client) string {
	code := value(h.call("POST", "code", nil, 200), "code")
	return value(p.call("POST", "login", input{Name: "iPhone", Kind: "phone", Code: code}, 200), "id")
}
func (c *client) chunk(id string, offset int, b []byte, status int) []byte {
	c.t.Helper()
	return c.call("PUT", fmt.Sprintf("items/%s/chunk?offset=%d", id, offset), b, status, "X-Chunk-SHA256", fmt.Sprintf("%x", sha256.Sum256(b)))
}

func TestPairAndRoundTrip(t *testing.T) {
	_, h, p, stop := start(t, t.TempDir())
	defer stop()
	p.call("GET", "state", nil, 401)
	code := value(h.call("POST", "code", nil, 200), "code")
	login := input{Name: "小张", Kind: "phone", Code: code}
	id := value(p.call("POST", "login", login, 200), "id")
	other := &client{t, p.url, nil}
	other.call("POST", "login", login, 403)
	pair(h, other)
	p.call("POST", "code", nil, 404)
	p.call("POST", "items", input{To: id, Kind: "text", Text: "test"}, 403)
	msg := p.call("POST", "items", input{To: host, Kind: "text", Text: "你好 AirBridge 🌊"}, 200)
	if !bytes.Contains(h.call("GET", "state", nil, 200), []byte("你好")) {
		t.Fatal("missing text")
	}
	other.call("GET", "items/"+value(msg, "id"), nil, 404)
	for _, dir := range []struct {
		src, dst *client
		to       string
	}{{h, p, id}, {p, h, host}} {
		data := []byte("中文 binary\x00\xff\x02")
		row := dir.src.call("POST", "items", input{To: dir.to, Kind: "file", Name: "旅行.jpg", Size: int64(len(data))}, 200)
		key := value(row, "id")
		other.chunk(key, 0, data, 404)
		dir.dst.chunk(key, 0, data, 404)
		info := dir.src.chunk(key, 0, data, 200)
		if value(info, "sha256") != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal("hash")
		}
		if !bytes.Equal(data, dir.dst.call("GET", "items/"+key+"/file", nil, 200)) {
			t.Fatal("bytes")
		}
		other.call("GET", "items/"+key+"/file", nil, 404)
		other.call("DELETE", "items/"+key, nil, 404)
	}
	h.call("DELETE", "devices/"+id, nil, 200)
	p.call("GET", "state", nil, 401)
}

func TestRecoveryAndRange(t *testing.T) {
	folder := t.TempDir()
	s, h, p, stop := start(t, folder)
	pair(h, p)
	data := bytes.Repeat([]byte("0123456789ABCDEF"), chunkSize/16+1234)
	row := p.call("POST", "items", input{To: host, Kind: "file", Name: "续传.mov", Size: int64(len(data))}, 200)
	id := value(row, "id")
	path := "items/" + id
	p.chunk(id, 900, data[:chunkSize], 409)
	p.chunk(id, 0, data[:42], 400)
	p.call("PUT", path+"/chunk?offset=0", data[:chunkSize], 422, "X-Chunk-SHA256", strings.Repeat("0", 64))
	if value(p.call("GET", path, nil, 200), "offset") != "0" {
		t.Fatal("bad chunk was committed")
	}
	p.chunk(id, 0, data[:chunkSize], 200)
	h.call("GET", path+"/file", nil, 404)
	stop()
	// Simulate a crashed process with durable data past its committed offset.
	f, err := os.OpenFile(filepath.Join(s.dir, s.items[id].part()), os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("uncommitted"))
	f.Close()
	_, h, p2, stop := start(t, folder)
	defer stop()
	p2.cookie = p.cookie
	if value(p2.call("GET", path, nil, 200), "offset") != fmt.Sprint(chunkSize) {
		t.Fatal("lost progress")
	}
	p2.chunk(id, 0, data[:chunkSize], 409)
	p2.chunk(id, chunkSize, data[chunkSize:], 200)
	if !bytes.Equal(h.call("GET", path+"/file", nil, 200), data) {
		t.Fatal("recovery mismatch")
	}
	if !bytes.Equal(h.call("GET", path+"/file", nil, 206, "Range", "bytes=30-180"), data[30:181]) {
		t.Fatal("range")
	}
	p2.call("DELETE", path, nil, 200)
	p2.call("GET", path+"/file", nil, 404)
	h.call("GET", path+"/file", nil, 200)
	h.call("DELETE", path, nil, 200)
	if files, _ := os.ReadDir(s.dir); len(files) != 0 {
		t.Fatal("disk not cleaned")
	}
}

func TestRestrictions(t *testing.T) {
	s, h, p, stop := start(t, t.TempDir())
	defer stop()
	pair(h, p)
	p.call("GET", "state", nil, 403, "X-AirBridge", "")
	p.call("POST", "items", nil, 403, "Origin", "https://example.org")
	p.call("GET", "state", nil, 403, "Sec-Fetch-Site", "cross-site")
	p.call("POST", "directory", input{Dir: t.TempDir()}, 404)
	for _, name := range []string{"../x", "a/b", "C:\\x", "report.txt:secret", "NUL.txt", "LPT3", "a\u202eb", "x. ", ".env", "."} {
		p.call("POST", "items", input{To: host, Kind: "file", Name: name}, 400)
	}
	if storageName("photo.exe") != "photo.exe.download" {
		t.Fatal("executable name")
	}
	p.call("POST", "items", input{To: host, Kind: "url", Text: "javascript:alert(1)"}, 400)
	p.call("POST", "items", input{To: host, Kind: "file", Name: "disk.dat", Size: s.quota + 1}, 507)
	h.call("POST", "directory", input{Dir: "relative"}, 400)
	dir := t.TempDir()
	h.call("POST", "directory", input{Dir: dir}, 200)
	row := p.call("POST", "items", input{To: host, Kind: "file", Name: "test.bin", Size: chunkSize + 1}, 200)
	id := value(row, "id")
	p.chunk(id, 0, make([]byte, chunkSize), 200)
	p.call("POST", "items/"+id+"/cancel", nil, 200)
	p.chunk(id, chunkSize, []byte("x"), 409)
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatal("cancel retained bytes")
	}
	empty := p.call("POST", "items", input{To: host, Kind: "file", Name: "empty.bin"}, 200)
	h.call("GET", "items/"+value(empty, "id")+"/file", nil, 200)
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Fatal("not in chosen folder")
	}
}
func TestCodeLimitsAndExpiry(t *testing.T) {
	s, h, p, stop := start(t, t.TempDir())
	defer stop()
	code := value(h.call("POST", "code", nil, 200), "code")
	s.Lock()
	s.deadline = time.Now().Add(-time.Second)
	s.Unlock()
	in := input{Name: "a", Kind: "phone", Code: code}
	p.call("POST", "login", in, 403)
	h.call("POST", "code", nil, 200)
	in.Code = "invalid"
	for i := 0; i < 4; i++ {
		p.call("POST", "login", in, 403)
	}
	p.call("POST", "login", in, 429)
	fake := &client{t, p.url, h.cookie}
	fake.call("GET", "state", nil, 401)
}
func TestInterfaceChoice(t *testing.T) {
	for _, ip := range []string{"0.0.0.0", "127.0.0.1", "::", "8.8.8.8"} {
		if _, err := chooseIP(ip, []string{"192.168.2.5"}); err == nil {
			t.Fatal("unexpected bind")
		}
	}
}

func TestRejectUnexpectedHostAndPublicIP(t *testing.T) {
	s, _, p, stop := start(t, t.TempDir())
	defer stop()
	for _, test := range []struct {
		ip   string
		host string
	}{{"192.168.0.5:3200", "bad.invalid"}, {"203.0.113.2:8888", "192.168.1.2:8765"}} {
		req := httptest.NewRequest("GET", "http://"+test.host+"/", nil)
		req.RemoteAddr = test.ip
		w := httptest.NewRecorder()
		s.handler("http://192.168.1.2:8765", false).ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatal("untrusted host or address accepted")
		}
	}
	p.call("POST", "login", input{Secret: s.secret, Name: "fake host", Kind: "desktop"}, 403)
}
func TestTextAndSymlink(t *testing.T) {
	s, h, p, stop := start(t, t.TempDir())
	defer stop()
	id := pair(h, p)
	body := strings.Repeat("🍒", 8000)
	txt := h.call("POST", "items", input{To: id, Kind: "text", Text: body}, 200)
	if len(p.call("GET", "state", nil, 200)) > 2048 {
		t.Fatal("state returned full text")
	}
	if value(p.call("GET", "items/"+value(txt, "id"), nil, 200), "text") != body {
		t.Fatal("text truncated")
	}
	row := p.call("POST", "items", input{To: host, Kind: "file", Name: "link.bin", Size: 6}, 200)
	key := value(row, "id")
	p.chunk(key, 0, []byte("normal"), 200)
	outside := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(s.dir, s.items[key].DiskName)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlink creation unavailable")
	}
	p.call("GET", "items/"+key+"/file", nil, 404)
	h.call("DELETE", "items/"+key, nil, 200)
	if b, err := os.ReadFile(outside); err != nil || string(b) != "secret" {
		t.Fatal("link target changed")
	}
}
func TestExpiredDeviceAndInterruptedCommit(t *testing.T) {
	s, h, p, stop := start(t, t.TempDir())
	defer stop()
	id := pair(h, p)
	row := p.call("POST", "items", input{To: host, Kind: "file", Name: "edge.bin", Size: 5}, 200)
	key := value(row, "id")
	target := filepath.Join(s.dir, s.items[key].DiskName)
	// Simulate a rename that was not followed by a database commit.
	if err := os.WriteFile(target, []byte("12345"), 0600); err != nil {
		t.Fatal(err)
	}
	p.chunk(key, 0, []byte("abcde"), 200)
	if got := h.call("GET", "items/"+key+"/file", nil, 200); string(got) != "abcde" {
		t.Fatal("lost final chunk")
	}
	next := p.call("POST", "items", input{To: host, Kind: "file", Name: "paused.zip", Size: 500}, 200)
	s.Lock()
	s.devices[id].Expires = time.Now().Add(-time.Minute)
	s.Unlock()
	s.expire()
	p.call("GET", "state", nil, 401)
	if value(h.call("GET", "items/"+value(next, "id"), nil, 200), "status") != "cancelled" {
		t.Fatal("unfinished transfer retained")
	}
}
