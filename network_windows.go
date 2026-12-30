package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// GetAdaptersAddresses reports configured gateways even on an offline LAN.
// If the Windows query is unavailable, keep using net.Interfaces and names.
func adapterMetadata() map[int]adapterInfo {
	result := map[int]adapterInfo{}
	size := uint32(15000)
	for attempts := 0; attempts < 3 && size > 0; attempts++ {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil || size == 0 {
			return nil
		}
		for a := first; a != nil; a = a.Next {
			info := adapterInfo{wifi: a.IfType == windows.IF_TYPE_IEEE80211, description: windows.UTF16PtrToString(a.Description)}
			for g := a.FirstGatewayAddress; g != nil; g = g.Next {
				if ip := g.Address.IP(); ip.To4() != nil && !ip.IsUnspecified() {
					info.gateway = true
					break
				}
			}
			result[int(a.IfIndex)] = info
		}
		break
	}
	return result
}
