package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	host       = "host"
	chunkSize  = 4 << 20
	reserve    = 512 << 20
	maxHistory = 1000
	lifetime   = 30 * 24 * time.Hour
)

var bucket = []byte("bridge-v1")

type Device struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Online bool   `json:"online"`
}
type session struct {
	Device
	Hash    string
	Expires time.Time
	seen    time.Time
	stopped chan struct{}
}
type Transfer struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	To       string `json:"to"`
	Sender   string `json:"sender"`
	Receiver string `json:"receiver"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Text     string `json:"text,omitempty"`
	Size     int64  `json:"size"`
	Offset   int64  `json:"offset"`
	Status   string `json:"status"`
	Time     int64  `json:"time"`
	Updated  int64  `json:"updated"`
	SHA      string `json:"sha256,omitempty"`
}
type record struct {
	Transfer
	Dir, DiskName string
	DigestState   []byte
	Hidden        bool
}
type attempt struct {
	count int
	until time.Time
}
type service struct {
	sync.Mutex
	db               *bolt.DB
	dir, secret, lan string
	quota            int64
	devices          map[string]*session
	items            map[string]record
	busy             map[string]bool
	code             string
	deadline         time.Time
	failures         int
	lanPageSeen      bool // GET / on the LAN listener since this code was issued
	attempts         map[string]attempt
	streams          chan struct{}
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func digest(key string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(key))) }
func openStore(folder, defaults string, quota int64) (*service, error) {
	if err := os.MkdirAll(folder, 0700); err != nil {
		return nil, err
	}
	db, err := bolt.Open(filepath.Join(folder, "airbridge.db"), 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	s := &service{db: db, dir: defaults, secret: random(32), devices: map[string]*session{}, items: map[string]record{},
		quota: quota, attempts: map[string]attempt{}, busy: map[string]bool{}, streams: make(chan struct{}, 8)}
	hostName := map[string]string{"windows": "Windows 电脑", "darwin": "Mac", "linux": "Linux 电脑"}[runtime.GOOS]
	if hostName == "" {
		hostName = "AirBridge 主机"
	}
	s.devices[host] = &session{Device: Device{ID: host, Name: hostName, Kind: "desktop"}, Hash: digest(s.secret), stopped: make(chan struct{})}
	err = db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists(bucket)
		if e != nil {
			return e
		}
		return b.ForEach(func(k, v []byte) error {
			switch k[0] {
			case 'p':
				return json.Unmarshal(v, &s.dir)
			case 'd':
				var d session
				if err := json.Unmarshal(v, &d); err != nil {
					return err
				}
				d.stopped = make(chan struct{})
				s.devices[d.ID] = &d
			case 't':
				var t record
				if err := json.Unmarshal(v, &t); err != nil {
					return err
				}
				s.items[t.ID] = t
			}
			return nil
		})
	})
	if err == nil && s.dir == defaults {
		err = os.MkdirAll(defaults, 0700)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	s.expire()
	return s, nil
}
func (s *service) persist(key string, v any) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		if v == nil {
			return b.Delete([]byte(key))
		}
		buf, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return b.Put([]byte(key), buf)
	})
}
func (s *service) setDir(dir string) error {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) || len(dir) > 1024 || len(dir) >= 2 && (dir[:2] == "\x5c\x5c" || dir[:2] == "//") {
		return errors.New("local absolute directory required")
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return errors.New("select an existing local folder")
	}
	f, err := os.CreateTemp(dir, ".airbridge-check-")
	if err != nil {
		return err
	}
	f.Close()
	if err = os.Remove(f.Name()); err != nil {
		return err
	}
	if err = s.persist("path", dir); err == nil {
		s.dir = dir
	}
	return err
}
func (s *service) save(t record) error {
	t.Updated = time.Now().UnixMilli()
	if err := s.persist("t"+t.ID, t); err != nil {
		return err
	}
	s.items[t.ID] = t
	return nil
}
func (s *service) revoke(id string) error {
	if err := s.persist("d"+id, nil); err != nil {
		return err
	}
	close(s.devices[id].stopped)
	delete(s.devices, id)
	for _, t := range s.items {
		if (t.From == id || t.To == id) && t.Status == "uploading" && !s.busy[t.ID] {
			s.cancel(t)
		}
	}
	return nil
}
func (s *service) expire() {
	s.Lock()
	defer s.Unlock()
	now := time.Now()
	for id, d := range s.devices {
		if id != host && !now.Before(d.Expires) {
			s.revoke(id)
		}
	}
	for ip, a := range s.attempts {
		if !now.Before(a.until) {
			delete(s.attempts, ip)
		}
	}
	for _, t := range s.items {
		if t.Status == "uploading" && !s.busy[t.ID] && (now.Sub(time.UnixMilli(t.Updated)) > 24*time.Hour || s.devices[t.From] == nil || s.devices[t.To] == nil) {
			s.cancel(t)
		}
	}
}
func (s *service) usage() (bytes, remaining int64, active int) {
	for _, t := range s.items {
		if t.Status != "cancelled" {
			bytes += t.Size
		}
		if t.Status == "uploading" {
			remaining += t.Size - t.Offset
			active++
		}
	}
	return
}
func (s *service) state(id string) map[string]any {
	now := time.Now()
	devices := []Device{}
	for _, d := range s.devices {
		if d.ID != id && (id == host || d.ID == host) {
			v := d.Device
			v.Online = now.Sub(d.seen) < 15*time.Second
			devices = append(devices, v)
		}
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })
	items := []Transfer{}
	for _, t := range s.items {
		if (t.From == id || t.To == id) && (!t.Hidden || id == host) {
			summary := t.Transfer
			// Keep the poll response bounded even for a full inbox of long notes.
			if len(summary.Text) > 200 {
				preview := []rune(summary.Text)
				summary.Text = string(preview[:min(70, len(preview))])
			}
			items = append(items, summary)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time > items[j].Time })
	out := map[string]any{"me": s.devices[id].Device, "devices": devices, "items": items, "address": s.lan, "chunkSize": chunkSize}
	if id == host {
		used, _, _ := s.usage()
		out["quota"] = s.quota
		out["used"] = used
		out["dir"] = s.dir
		if s.code != "" && now.Before(s.deadline) {
			out["code"] = s.code
			out["lanPageSeen"] = s.lanPageSeen
			out["ttl"] = int(time.Until(s.deadline).Seconds()) + 1
		}
	}
	return out
}
