package main

import (
	"log"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"
)

const (
	snapshotStaleMs = int64(5000)
	warnInterval    = time.Minute

	pathUDPspeeder = "udpspeeder"
	pathWireguard  = "wireguard"
)

type counterKey struct {
	ClientID  string
	Tier      string
	Direction string
	Layer     string
}

type wgKey struct {
	ClientID  string
	Direction string
	Layer     string
}

type ClientInfo struct {
	ClientName string
	IPv4       string
	IPv6       string
	Path       string
}

type connKey struct {
	Tier  string
	Outer string
}

type connCounters struct {
	UploadOriginal   uint64
	UploadWire       uint64
	DownloadOriginal uint64
	DownloadWire     uint64
}

type wgBaseline struct {
	Rx uint64
	Tx uint64
}

type Collector struct {
	mu              sync.Mutex
	udpCounters     map[counterKey]uint64
	wgCounters      map[wgKey]uint64
	info            map[string]ClientInfo
	connBaselines   map[connKey]connCounters
	wgBaselines     map[string]wgBaseline
	udpspeederHosts map[string]struct{}
	lastWarn        map[string]time.Time
}

func NewCollector() *Collector {
	c := &Collector{}
	c.initMaps()
	return c
}

func (c *Collector) initMaps() {
	if c.udpCounters == nil {
		c.udpCounters = make(map[counterKey]uint64)
	}
	if c.wgCounters == nil {
		c.wgCounters = make(map[wgKey]uint64)
	}
	if c.info == nil {
		c.info = make(map[string]ClientInfo)
	}
	if c.connBaselines == nil {
		c.connBaselines = make(map[connKey]connCounters)
	}
	if c.wgBaselines == nil {
		c.wgBaselines = make(map[string]wgBaseline)
	}
	if c.udpspeederHosts == nil {
		c.udpspeederHosts = make(map[string]struct{})
	}
	if c.lastWarn == nil {
		c.lastWarn = make(map[string]time.Time)
	}
}

func (c *Collector) Update(snapshots map[string]StatsSnapshot, wg WgEasyMetrics, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initMaps()

	// Index normalized wg-easy client endpoints -> client IDs.
	clientEndpoints := make(map[string]map[string]struct{})
	for _, client := range wg.Clients {
		if client.PublicKey == "" || client.Endpoint == nil {
			continue
		}
		norm, ok := normalizeEndpoint(*client.Endpoint)
		if !ok {
			continue
		}
		ids := clientEndpoints[norm]
		if ids == nil {
			ids = make(map[string]struct{})
			clientEndpoints[norm] = ids
		}
		ids[client.PublicKey] = struct{}{}
	}

	// Only fresh snapshots participate in attribution, baselines and learning.
	nowMs := now.UnixMilli()
	freshTiers := make([]string, 0, len(snapshots))
	for tier, snap := range snapshots {
		if nowMs-snap.TimestampMs > snapshotStaleMs {
			continue
		}
		freshTiers = append(freshTiers, tier)
	}
	sort.Strings(freshTiers)

	seenConns := make(map[connKey]struct{})
	for _, tier := range freshTiers {
		snap := snapshots[tier]
		for _, conn := range snap.Connections {
			endpoints := make([]string, 0, len(conn.Endpoints))
			for _, raw := range conn.Endpoints {
				norm, ok := normalizeEndpoint(raw)
				if !ok {
					continue
				}
				endpoints = append(endpoints, norm)
				if host, ok := endpointHost(norm); ok {
					c.udpspeederHosts[host] = struct{}{}
				}
			}

			matched := make(map[string]struct{})
			for _, ep := range endpoints {
				for clientID := range clientEndpoints[ep] {
					matched[clientID] = struct{}{}
				}
			}

			ck := connKey{Tier: tier, Outer: conn.Outer}
			seenConns[ck] = struct{}{}
			curr := connCounters{
				UploadOriginal:   conn.Upload.OriginalBytes,
				UploadWire:       conn.Upload.WireBytes,
				DownloadOriginal: conn.Download.OriginalBytes,
				DownloadWire:     conn.Download.WireBytes,
			}
			var delta connCounters
			if prev, ok := c.connBaselines[ck]; ok {
				delta = connCounters{
					UploadOriginal:   counterDelta(prev.UploadOriginal, curr.UploadOriginal),
					UploadWire:       counterDelta(prev.UploadWire, curr.UploadWire),
					DownloadOriginal: counterDelta(prev.DownloadOriginal, curr.DownloadOriginal),
					DownloadWire:     counterDelta(prev.DownloadWire, curr.DownloadWire),
				}
			}
			c.connBaselines[ck] = curr

			switch len(matched) {
			case 1:
				var clientID string
				for id := range matched {
					clientID = id
				}
				c.udpCounters[counterKey{ClientID: clientID, Tier: tier, Direction: "upload", Layer: "wire"}] += delta.UploadWire
				c.udpCounters[counterKey{ClientID: clientID, Tier: tier, Direction: "upload", Layer: "original"}] += delta.UploadOriginal
				c.udpCounters[counterKey{ClientID: clientID, Tier: tier, Direction: "download", Layer: "wire"}] += delta.DownloadWire
				c.udpCounters[counterKey{ClientID: clientID, Tier: tier, Direction: "download", Layer: "original"}] += delta.DownloadOriginal
			case 0:
				c.warnf(now, "unmatched:"+tier+":"+conn.Outer,
					"collector: unmatched udpspeeder connection tier=%s outer=%s endpoints=%v; skipped",
					tier, conn.Outer, conn.Endpoints)
			default:
				ids := make([]string, 0, len(matched))
				for id := range matched {
					ids = append(ids, id)
				}
				sort.Strings(ids)
				c.warnf(now, "ambiguous:"+tier+":"+conn.Outer,
					"collector: ambiguous udpspeeder connection tier=%s outer=%s clients=%v; skipped",
					tier, conn.Outer, ids)
			}
		}
	}

	// Drop connection baselines not present in current valid snapshots.
	for ck := range c.connBaselines {
		if _, ok := seenConns[ck]; !ok {
			delete(c.connBaselines, ck)
		}
	}

	newInfo := make(map[string]ClientInfo)
	for _, client := range wg.Clients {
		if client.PublicKey == "" {
			continue
		}
		path := pathWireguard
		if client.Endpoint != nil {
			if norm, ok := normalizeEndpoint(*client.Endpoint); ok {
				if host, ok := endpointHost(norm); ok {
					if _, learned := c.udpspeederHosts[host]; learned {
						path = pathUDPspeeder
					}
				}
			}
		}

		var rx, tx uint64
		if client.TransferRx != nil {
			rx = *client.TransferRx
		}
		if client.TransferTx != nil {
			tx = *client.TransferTx
		}
		var rxDelta, txDelta uint64
		if prev, ok := c.wgBaselines[client.PublicKey]; ok {
			rxDelta = counterDelta(prev.Rx, rx)
			txDelta = counterDelta(prev.Tx, tx)
		}
		c.wgBaselines[client.PublicKey] = wgBaseline{Rx: rx, Tx: tx}

		if path == pathWireguard {
			if rxDelta > 0 {
				c.wgCounters[wgKey{ClientID: client.PublicKey, Direction: "upload", Layer: "wire"}] += rxDelta
				c.wgCounters[wgKey{ClientID: client.PublicKey, Direction: "upload", Layer: "original"}] += rxDelta
			}
			if txDelta > 0 {
				c.wgCounters[wgKey{ClientID: client.PublicKey, Direction: "download", Layer: "wire"}] += txDelta
				c.wgCounters[wgKey{ClientID: client.PublicKey, Direction: "download", Layer: "original"}] += txDelta
			}
		}

		newInfo[client.PublicKey] = ClientInfo{
			ClientName: client.Name,
			IPv4:       client.IPv4Address,
			IPv6:       client.IPv6Address,
			Path:       path,
		}
	}
	c.info = newInfo
}

func (c *Collector) warnf(now time.Time, key, format string, args ...any) {
	if last, ok := c.lastWarn[key]; ok && now.Sub(last) < warnInterval {
		return
	}
	c.lastWarn[key] = now
	log.Printf(format, args...)
}

func counterDelta(prev, curr uint64) uint64 {
	if curr < prev {
		return curr
	}
	return curr - prev
}

func endpointHost(normalized string) (string, bool) {
	host, _, err := net.SplitHostPort(normalized)
	if err != nil {
		return "", false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "", false
	}
	return addr.Unmap().String(), true
}
