package main

import (
	"fmt"
	"sort"
	"strings"
)

func (c *Collector) RenderPrometheus() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	var b strings.Builder

	b.WriteString("# HELP llg_udpspeeder_bytes_total Per-client UDPspeeder traffic in bytes.\n")
	b.WriteString("# TYPE llg_udpspeeder_bytes_total counter\n")
	udpKeys := make([]counterKey, 0, len(c.udpCounters))
	for k := range c.udpCounters {
		udpKeys = append(udpKeys, k)
	}
	sort.Slice(udpKeys, func(i, j int) bool {
		a, b := udpKeys[i], udpKeys[j]
		if a.ClientID != b.ClientID {
			return a.ClientID < b.ClientID
		}
		if a.Tier != b.Tier {
			return a.Tier < b.Tier
		}
		if a.Direction != b.Direction {
			return a.Direction < b.Direction
		}
		return a.Layer < b.Layer
	})
	for _, k := range udpKeys {
		fmt.Fprintf(&b, "llg_udpspeeder_bytes_total{client_id=\"%s\",tier=\"%s\",direction=\"%s\",layer=\"%s\"} %d\n",
			escapeLabelValue(k.ClientID), escapeLabelValue(k.Tier), escapeLabelValue(k.Direction), escapeLabelValue(k.Layer), c.udpCounters[k])
	}

	b.WriteString("# HELP llg_wireguard_bytes_total Per-client direct WireGuard traffic in bytes.\n")
	b.WriteString("# TYPE llg_wireguard_bytes_total counter\n")
	wgKeys := make([]wgKey, 0, len(c.wgCounters))
	for k := range c.wgCounters {
		wgKeys = append(wgKeys, k)
	}
	sort.Slice(wgKeys, func(i, j int) bool {
		a, b := wgKeys[i], wgKeys[j]
		if a.ClientID != b.ClientID {
			return a.ClientID < b.ClientID
		}
		if a.Direction != b.Direction {
			return a.Direction < b.Direction
		}
		return a.Layer < b.Layer
	})
	for _, k := range wgKeys {
		fmt.Fprintf(&b, "llg_wireguard_bytes_total{client_id=\"%s\",direction=\"%s\",layer=\"%s\"} %d\n",
			escapeLabelValue(k.ClientID), escapeLabelValue(k.Direction), escapeLabelValue(k.Layer), c.wgCounters[k])
	}

	b.WriteString("# HELP llg_client_info Current wg-easy client metadata.\n")
	b.WriteString("# TYPE llg_client_info gauge\n")
	clientIDs := make([]string, 0, len(c.info))
	for id := range c.info {
		clientIDs = append(clientIDs, id)
	}
	sort.Strings(clientIDs)
	for _, id := range clientIDs {
		info := c.info[id]
		fmt.Fprintf(&b, "llg_client_info{client_id=\"%s\",client_name=\"%s\",ipv4=\"%s\",ipv6=\"%s\",path=\"%s\"} 1\n",
			escapeLabelValue(id), escapeLabelValue(info.ClientName), escapeLabelValue(info.IPv4), escapeLabelValue(info.IPv6), escapeLabelValue(info.Path))
	}

	return b.String()
}

func escapeLabelValue(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
