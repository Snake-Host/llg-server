package main

import (
	"net"
	"net/netip"
)

func normalizeEndpoint(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil || host == "" || port == "" {
		return "", false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "", false
	}
	addr = addr.Unmap()
	return net.JoinHostPort(addr.String(), port), true
}
