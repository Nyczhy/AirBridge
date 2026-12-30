package main

import (
	"bytes"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func testNetwork(name, address string) lanChoice {
	ip, subnet, err := net.ParseCIDR(address)
	if err != nil {
		panic(err)
	}
	return lanChoice{name: name, ip: ip.String(), subnet: subnet}
}

func TestNetworkSelection(t *testing.T) {
	virtual := testNetwork("VMware Network Adapter VMnet8", "192.168.178.1/24")
	wifi := testNetwork("WLAN", "10.20.30.90/22")
	wifi.info = adapterInfo{wifi: true, gateway: true}
	if wifi.rank() <= virtual.rank() {
		t.Fatal("virtual network should not win")
	}
	wired := testNetwork("Ethernet", "172.18.1.2/24")
	wired.info.gateway = true
	if wired.rank() <= virtual.rank() {
		t.Fatal("ethernet should be preferred")
	}
	// The phone and computer need not share the third octet.
	choices := []lanChoice{virtual, wifi, wired}
	for input, want := range map[string]string{"10.20.28.177": wifi.ip, "172.18.1.100": wired.ip, "2": wifi.ip, "1": virtual.ip, "": virtual.ip} {
		if got, e := selectInterface(choices, input); e != nil || got != want {
			t.Fatalf("selection %q: %q %v", input, got, e)
		}
	}
	for _, input := range []string{"999", "abc", "8.8.8.8", "127.0.0.1", "10.20.27.241", wifi.ip, "10.20.32.1", "::1"} {
		if _, e := selectInterface(choices, input); e == nil {
			t.Fatal("invalid selection", input)
		}
	}
	overlap := append(choices, testNetwork("VPN", "10.0.0.1/8"))
	if _, e := selectInterface(overlap, "10.20.28.177"); e == nil {
		t.Fatal("ambiguous networks")
	}
	var output bytes.Buffer
	if selected, e := promptNetwork(strings.NewReader("10.20.28.177\n2\n"), &output, overlap); e != nil || selected != wifi.ip || !strings.Contains(output.String(), "澶氬紶") {
		t.Fatal("manual selection after ambiguous match")
	}
}
func TestLANRequestIndicator(t *testing.T) {
	_, h, p, stop := start(t, t.TempDir())
	defer stop()
	if value(h.call("POST", "code", nil, 200), "lanPageSeen") != "false" {
		t.Fatal("premature confirmation")
	}
	for _, c := range []*client{h, p} {
		r, e := http.Get(c.url)
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatal(r.StatusCode)
		}
		if value(h.call("GET", "state", nil, 200), "lanPageSeen") != strconv.FormatBool(c == p) {
			t.Fatal("listener mismatch")
		}
	}
	if value(h.call("POST", "code", nil, 200), "lanPageSeen") != "false" {
		t.Fatal("old request carried over")
	}
	pair(h, p)
	if bytes.Contains(p.call("GET", "state", nil, 200), []byte("lanPageSeen")) {
		t.Fatal("host status exposed")
	}
}

func TestDesktopPreference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "adapter.json")
	choices := []lanChoice{{name: "virtual", ip: "192.168.80.1"}, {name: "Wi-Fi", ip: "10.1.2.3"}}
	first := loadPreference(path, "10.1.2.3")
	if first.match(choices) != "10.1.2.3" {
		t.Fatal("first run should prefer the configured LAN when present")
	}
	if loadPreference(path, "10.1.3.4").match(choices) != "" {
		t.Fatal("missing IP")
	}
	p := networkPreference{Name: "Wi-Fi", IP: "10.1.2.3"}
	if err := p.save(path); err != nil {
		t.Fatal(err)
	}
	saved := loadPreference(path, "192.168.80.1")
	if saved != p {
		t.Fatal("preference lost")
	}
	choices[0].ip = p.IP
	choices[1].ip = "10.1.2.4"
	if saved.match(choices) != "10.1.2.4" {
		t.Fatal("follow the adapter through DHCP changes")
	}
	if saved.match(choices[:1]) != "" {
		t.Fatal("must not switch to a different adapter with a reused address")
	}
	choices = append(choices, lanChoice{name: "Wi-Fi", ip: p.IP})
	if saved.match(choices) != p.IP {
		t.Fatal("prefer recorded address on a multi-address NIC")
	}
}
