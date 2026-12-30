package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Save the adapter name as well as the IP. DHCP can replace its address.
// No preference ever authorizes an IP absent from the filtered adapter list.
type networkPreference struct {
	Name string
	IP   string
}

func (p networkPreference) match(choices []lanChoice) string {
	candidate := ""
	for _, c := range choices {
		if p.Name != "" && c.name != p.Name {
			continue
		}
		if c.ip == p.IP {
			return c.ip
		}
		if candidate == "" && p.Name != "" {
			candidate = c.ip
		}
	}
	return candidate
}

func loadPreference(path, firstIP string) networkPreference {
	b, err := os.ReadFile(path)
	var p networkPreference
	if err != nil || json.Unmarshal(b, &p) != nil || p.Name == "" {
		return networkPreference{IP: firstIP}
	}
	return p
}

func (p networkPreference) save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0600)
}
