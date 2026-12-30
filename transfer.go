package main

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

func safeFile(name string) bool {
	if !safeLabel(name, 140) || len(name) > 190 || len(utf16.Encode([]rune(name))) > 150 ||
		strings.ContainsAny(name, "/\\:*?\"<>|") || strings.Trim(name, " .") != name || !filepath.IsLocal(name) {
		return false
	}
	base := strings.ToUpper(strings.TrimSpace(strings.Split(name, ".")[0]))
	switch base {
	case "CON", "PRN", "NUL", "AUX", "CONIN$", "CONOUT$", "CLOCK$":
		return false
	}
	return !(strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) ||
		len([]rune(base)) != 4 || !strings.ContainsRune("0123456789¹²³", []rune(base)[3])
}
func storageName(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".heic", ".heif", ".gif", ".webp", ".avif", ".tiff", ".bmp", ".dng",
		".mp4", ".mov", ".m4v", ".avi", ".mkv", ".webm", ".mp3", ".wav", ".m4a", ".flac", ".aac",
		".pdf", ".txt", ".md", ".zip", ".7z", ".rar", ".tar", ".gz", ".bin", ".docx", ".xlsx", ".pptx", ".epub":
		return name
	}
	return name + ".download"
}
func (s *service) create(from string, in input) (int, any) {
	dest := s.devices[in.To]
	if dest == nil || (from == host) == (in.To == host) {
		return 403, "请选择已配对的对端设备"
	}
	if len(s.items) >= maxHistory {
		return 409, "记录已满，请在电脑上清理历史"
	}
	t := record{Transfer: Transfer{ID: random(16), From: from, To: in.To, Sender: s.devices[from].Name, Receiver: dest.Name,
		Kind: in.Kind, Time: time.Now().UnixMilli(), Status: "complete"}}
	used, remaining, active := s.usage()
	switch in.Kind {
	case "text", "url":
		if strings.TrimSpace(in.Text) == "" || len(in.Text) > 32768 {
			return 400, "文本需在 1 到 32768 字节之间"
		}
		if in.Kind == "url" {
			u, err := url.Parse(in.Text)
			if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
				return 400, "仅支持 HTTP 或 HTTPS 网址"
			}
		}
		t.Name = "文本"
		if in.Kind == "url" {
			t.Name = "网址"
		}
		t.Size = int64(len(in.Text))
		t.Offset = t.Size
		t.Text = in.Text
		if t.Size > s.quota-used {
			return 507, "存储额度不足"
		}
	case "file":
		if !safeFile(in.Name) || in.Size < 0 {
			return 400, "文件名或大小无效，请重命名后再试"
		}
		if active >= 32 {
			return 409, "队列已满，请先完成或取消部分任务"
		}
		free, err := freeSpace(s.dir)
		if err != nil || in.Size > s.quota-used || in.Size > free-reserve-remaining {
			return 507, "存储额度或磁盘可用空间不足，请在主机清理"
		}
		t.Dir = s.dir
		t.Name = in.Name
		t.Size = in.Size
		t.Status = "uploading"
		t.DiskName = t.ID[:16] + "_" + storageName(t.Name)
		if t.Size == 0 {
			f, err := os.OpenFile(filepath.Join(t.Dir, t.DiskName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return 500, "无法创建空文件"
			}
			f.Close()
			t.SHA = digest("")
			t.Status = "complete"
		}
	default:
		return 400, "无效的内容类型"
	}
	if s.save(t) != nil {
		if t.Dir != "" && t.Size == 0 {
			os.Remove(filepath.Join(t.Dir, t.DiskName))
		}
		return 500, "无法保存记录"
	}
	return 200, s.items[t.ID].Transfer
}

func (t record) part() string { return ".ab-" + t.ID + ".part" }
func (t record) unlink() error {
	if t.Dir == "" {
		return nil
	}
	root, err := os.OpenRoot(t.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{t.part(), t.DiskName} {
		if err = root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
func (s *service) cancel(t record) error {
	if err := t.unlink(); err != nil {
		return err
	}
	t.Status = "cancelled"
	t.DigestState = nil
	return s.save(t)
}
func (s *service) remove(t record) error {
	if t.Status == "complete" {
		if err := t.unlink(); err != nil {
			return err
		}
	}
	if err := s.persist("t"+t.ID, nil); err != nil {
		return err
	}
	delete(s.items, t.ID)
	return nil
}

// The committed offset is authoritative. A crash may leave an uncommitted tail
// or a final rename without the corresponding database commit.
func openPartial(root *os.Root, t record) (*os.File, error) {
	st, err := root.Lstat(t.part())
	if errors.Is(err, os.ErrNotExist) {
		final, e := root.Lstat(t.DiskName)
		if e == nil && final.Mode().IsRegular() && final.Size() == t.Size {
			if err = root.Rename(t.DiskName, t.part()); err != nil {
				return nil, err
			}
			st = final
		} else if t.Offset == 0 {
			return root.OpenFile(t.part(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		} else {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() < t.Offset {
		return nil, errors.New("partial file missing")
	}
	f, err := root.OpenFile(t.part(), os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Truncate(t.Offset); err == nil {
		_, err = f.Seek(t.Offset, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func writeChunk(root *os.Root, t *record, r io.Reader, n int64, want string) (int, string) {
	f, err := openPartial(root, *t)
	if err != nil {
		return 409, "临时文件不可用，请取消后重新发送"
	}
	defer f.Close()
	whole, part := sha256.New(), sha256.New()
	if t.Offset > 0 && whole.(encoding.BinaryUnmarshaler).UnmarshalBinary(t.DigestState) != nil {
		return 500, "续传校验状态异常"
	}
	written, err := io.CopyBuffer(io.MultiWriter(f, part, whole), io.LimitReader(r, n), make([]byte, 128<<10))
	if written != n || err != nil || hex.EncodeToString(part.Sum(nil)) != want {
		f.Truncate(t.Offset)
		return 422, "分块中断或校验失败"
	}
	if f.Sync() != nil || f.Close() != nil {
		return 507, "磁盘写入失败"
	}
	t.Offset += n
	t.SHA = hex.EncodeToString(whole.Sum(nil))
	t.DigestState, err = whole.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return 500, "校验失败"
	}
	if t.Offset == t.Size {
		if _, err = root.Lstat(t.DiskName); !errors.Is(err, os.ErrNotExist) || root.Rename(t.part(), t.DiskName) != nil {
			return 500, "保存失败，请检查目录权限和文件名长度"
		}
		t.Status = "complete"
		t.DigestState = nil
	}
	return 200, ""
}
func (s *service) upload(w http.ResponseWriter, r *http.Request, d *session, id string) {
	reject := func(code int, msg string) { s.Unlock(); fail(w, code, msg) }
	t, found := s.items[id]
	if !found || t.From != d.ID || s.devices[t.To] == nil {
		reject(404, "任务不存在或配对已撤销")
		return
	}
	if t.Status != "uploading" || s.busy[id] || r.URL.Query().Get("offset") != fmt.Sprint(t.Offset) {
		reject(409, "偏移已变更，请同步进度")
		return
	}
	want := r.Header.Get("X-Chunk-SHA256")
	n := min(int64(chunkSize), t.Size-t.Offset)
	if r.ContentLength != n || len(want) != 64 {
		reject(400, "分块长度或摘要无效")
		return
	}
	if available, e := freeSpace(t.Dir); e != nil || available < reserve+n*int64(cap(s.streams)) {
		reject(507, "可用空间不足")
		return
	}
	root, err := os.OpenRoot(t.Dir)
	if err != nil {
		reject(500, "接收目录不可用")
		return
	}
	s.busy[id] = true
	s.Unlock()
	code, msg := writeChunk(root, &t, r.Body, n, want)
	root.Close()
	s.Lock()
	delete(s.busy, id)
	if s.devices[t.From] == nil || s.devices[t.To] == nil {
		s.cancel(t)
		code, msg = 403, "配对已撤销"
	} else if code == 200 {
		if s.save(t) != nil {
			code, msg = 500, "进度保存失败，请重试"
		}
	}
	result := s.items[id].Transfer
	s.Unlock()
	if code != 200 {
		fail(w, code, msg)
		return
	}
	ok(w, result)
}

type authorizedFile struct {
	*os.File
	stopped <-chan struct{}
}

func (f authorizedFile) Read(b []byte) (int, error) {
	select {
	case <-f.stopped:
		return 0, errors.New("revoked")
	default:
		return f.File.Read(b)
	}
}
func (s *service) download(w http.ResponseWriter, r *http.Request, d *session, id string) {
	t, found := s.items[id]
	s.Unlock()
	if !found || (t.To != d.ID && t.From != d.ID) || (t.Hidden && d.ID != host) || t.Status != "complete" || t.Kind != "file" {
		fail(w, 404, "文件不存在")
		return
	}
	root, err := os.OpenRoot(t.Dir)
	if err != nil {
		fail(w, 404, "目录不可用")
		return
	}
	defer root.Close()
	st, err := root.Lstat(t.DiskName)
	if err != nil || !st.Mode().IsRegular() || st.Size() != t.Size {
		fail(w, 404, "文件已被移动或修改")
		return
	}
	file, err := root.Open(t.DiskName)
	if err != nil {
		fail(w, 404, "文件无法访问")
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": storageName(t.Name)}))
	w.Header().Set("ETag", `"`+t.SHA+`"`)
	http.ServeContent(w, r, "", st.ModTime(), authorizedFile{file, d.stopped})
}
