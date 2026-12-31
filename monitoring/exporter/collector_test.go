package main

import (
	"testing"
	"time"
)

func snapshotAt(now time.Time, conns ...StatsConnection) StatsSnapshot {
	return StatsSnapshot{TimestampMs: now.UnixMilli(), Connections: conns}
}

func statsConn(outer string, endpoints []string, upOrig, upWire, downOrig, downWire uint64) StatsConnection {
	return StatsConnection{
		Outer:     outer,
		Endpoints: endpoints,
		Upload: StatsBytes{
			OriginalBytes: upOrig,
			WireBytes:     upWire,
		},
		Download: StatsBytes{
			OriginalBytes: downOrig,
			WireBytes:     downWire,
		},
	}
}

func wgClient(name, publicKey, endpoint string, rx, tx uint64) WgEasyClient {
	return WgEasyClient{
		Name:       name,
		PublicKey:  publicKey,
		Endpoint:   &endpoint,
		TransferRx: &rx,
		TransferTx: &tx,
	}
}

func udpKey(clientID, tier, direction, layer string) counterKey {
	return counterKey{ClientID: clientID, Tier: tier, Direction: direction, Layer: layer}
}

func directKey(clientID, direction, layer string) wgKey {
	return wgKey{ClientID: clientID, Direction: direction, Layer: layer}
}

func assertUDPValue(t *testing.T, c *Collector, k counterKey, want uint64) {
	t.Helper()
	if got := c.udpCounters[k]; got != want {
		t.Errorf("udpCounters[%+v] = %d, want %d", k, got, want)
	}
}

func assertWGValue(t *testing.T, c *Collector, k wgKey, want uint64) {
	t.Helper()
	if got := c.wgCounters[k]; got != want {
		t.Errorf("wgCounters[%+v] = %d, want %d", k, got, want)
	}
}

func TestCollectorMapsDirectionsAndLayers(t *testing.T) {
	c := NewCollector()
	poll1 := time.Unix(1000, 0)
	poll2 := poll1.Add(time.Second)

	const endpoint = "172.20.0.3:41001"
	client := wgClient("alice", "key-alice", endpoint, 0, 0)

	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll1, statsConn("203.0.113.5:50000", []string{endpoint}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{client}}, poll1)

	for _, k := range []counterKey{
		udpKey("key-alice", "T0", "upload", "wire"),
		udpKey("key-alice", "T0", "upload", "original"),
		udpKey("key-alice", "T0", "download", "wire"),
		udpKey("key-alice", "T0", "download", "original"),
	} {
		assertUDPValue(t, c, k, 0)
	}
	if got := c.info["key-alice"].Path; got != "udpspeeder" {
		t.Fatalf("info path after poll1 = %q, want udpspeeder", got)
	}

	// upload original +80, upload wire +100, download original +150, download wire +200
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll2, statsConn("203.0.113.5:50000", []string{endpoint}, 90, 112, 170, 225)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", "key-alice", endpoint, 0, 0)}}, poll2)

	assertUDPValue(t, c, udpKey("key-alice", "T0", "upload", "wire"), 100)
	assertUDPValue(t, c, udpKey("key-alice", "T0", "upload", "original"), 80)
	assertUDPValue(t, c, udpKey("key-alice", "T0", "download", "wire"), 200)
	assertUDPValue(t, c, udpKey("key-alice", "T0", "download", "original"), 150)
	if got := len(c.udpCounters); got != 4 {
		t.Errorf("len(udpCounters) = %d, want 4", got)
	}
	if got := len(c.wgCounters); got != 0 {
		t.Errorf("len(wgCounters) = %d, want 0", got)
	}
	if got := c.info["key-alice"].Path; got != "udpspeeder" {
		t.Errorf("info path after poll2 = %q, want udpspeeder", got)
	}
}

func TestCollectorAccumulatesAcrossTierSwitch(t *testing.T) {
	c := NewCollector()
	const (
		key   = "key-alice"
		e0    = "172.20.0.3:41001"
		e1    = "172.20.0.4:41002"
		outer = "203.0.113.5:50000"
	)
	poll1 := time.Unix(1000, 0)

	// Poll 1: baseline T0 on endpoint e0.
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll1, statsConn(outer, []string{e0}, 100, 120, 200, 220)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e0, 0, 0)}}, poll1)

	// Poll 2: T0 increments are attributed.
	poll2 := poll1.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll2, statsConn(outer, []string{e0}, 140, 170, 260, 290)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e0, 0, 0)}}, poll2)

	// Poll 3: client endpoint moves to e1 / T1. T1 starts its baseline (delta 0);
	// further T0 increments are no longer attributed to this client.
	poll3 := poll2.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll3, statsConn(outer, []string{e0}, 150, 180, 270, 300)),
		"T1": snapshotAt(poll3, statsConn("203.0.113.5:50001", []string{e1}, 5, 6, 7, 8)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e1, 0, 0)}}, poll3)

	// Poll 4: T1 increments are attributed; T0 keeps advancing but stays unattributed.
	poll4 := poll3.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll4, statsConn(outer, []string{e0}, 160, 190, 280, 310)),
		"T1": snapshotAt(poll4, statsConn("203.0.113.5:50001", []string{e1}, 20, 26, 32, 38)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e1, 0, 0)}}, poll4)

	// T0 totals are exactly poll2 increments: upload orig 40/wire 50, download orig 60/wire 70.
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 40)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 50)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 60)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 70)

	// T1 totals are exactly poll4 increments: upload orig 15/wire 20, download orig 25/wire 30.
	assertUDPValue(t, c, udpKey(key, "T1", "upload", "original"), 15)
	assertUDPValue(t, c, udpKey(key, "T1", "upload", "wire"), 20)
	assertUDPValue(t, c, udpKey(key, "T1", "download", "original"), 25)
	assertUDPValue(t, c, udpKey(key, "T1", "download", "wire"), 30)

	// Sum by client across tiers equals attributable increments, with no double count.
	var upOrig, upWire, downOrig, downWire uint64
	for k, v := range c.udpCounters {
		if k.ClientID != key {
			t.Fatalf("unexpected client in udpCounters: %+v", k)
		}
		switch {
		case k.Direction == "upload" && k.Layer == "original":
			upOrig += v
		case k.Direction == "upload" && k.Layer == "wire":
			upWire += v
		case k.Direction == "download" && k.Layer == "original":
			downOrig += v
		case k.Direction == "download" && k.Layer == "wire":
			downWire += v
		}
	}
	if upOrig != 55 || upWire != 70 || downOrig != 85 || downWire != 100 {
		t.Errorf("client sums = upOrig %d upWire %d downOrig %d downWire %d, want 55 70 85 100",
			upOrig, upWire, downOrig, downWire)
	}
	if got := c.info[key].Path; got != "udpspeeder" {
		t.Errorf("info path = %q, want udpspeeder", got)
	}
}

func TestCollectorHandlesConnectionResetAndReconnect(t *testing.T) {
	c := NewCollector()
	const (
		key   = "key-alice"
		e     = "172.20.0.3:41001"
		outer = "203.0.113.5:50000"
	)
	poll := time.Unix(1000, 0)

	// Poll 1: baseline.
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 100, 120, 200, 220)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e, 0, 0)}}, poll)

	// Poll 2: counters reset to smaller values; delta is the new current value.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 30, 40, 50, 60)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e, 0, 0)}}, poll)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 30)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 40)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 50)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 60)

	// Poll 3: connection absent; baseline is removed but accumulated counters remain.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e, 0, 0)}}, poll)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 30)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 40)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 50)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 60)

	// Poll 4: connection reappears with new counters -> new baseline, delta 0.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 5, 6, 7, 8)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e, 0, 0)}}, poll)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 30)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 40)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 50)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 60)

	// Poll 5: increments on the reconnected connection are added to prior history.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 15, 18, 17, 20)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e, 0, 0)}}, poll)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 40)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 52)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 60)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 72)
}

func TestCollectorSkipsUnmatchedConnection(t *testing.T) {
	c := NewCollector()
	const (
		key   = "key-alice"
		e     = "172.20.0.3:41001"
		outer = "203.0.113.5:50000"
	)
	poll := time.Unix(1000, 0)

	// Poll 1: connection is not matched to any client.
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{"172.20.0.9:41009"}, 100, 120, 200, 220)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e, 0, 0)}}, poll)
	if len(c.udpCounters) != 0 {
		t.Fatalf("udpCounters after unmatched poll = %v, want empty", c.udpCounters)
	}

	// Poll 2: same connection now exposes a matching endpoint. Previously
	// unmatched bytes are not counted; only the delta since poll1 is counted.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 110, 130, 210, 230)),
	}, WgEasyMetrics{Clients: []WgEasyClient{wgClient("alice", key, e, 0, 0)}}, poll)

	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 10)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 10)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 10)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 10)
}

func TestCollectorDirectPathEqualsWireAndOriginal(t *testing.T) {
	c := NewCollector()
	const (
		key    = "key-alice"
		direct = "203.0.113.9:51820"
		slip   = "172.20.0.3:41001"
	)
	poll := time.Unix(1000, 0)

	// Poll 1: direct public endpoint baseline.
	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, direct, 100, 200),
	}}, poll)
	if got := c.info[key].Path; got != "wireguard" {
		t.Fatalf("info path = %q, want wireguard", got)
	}

	// Poll 2: rx +300, tx +500.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, direct, 400, 700),
	}}, poll)
	assertWGValue(t, c, directKey(key, "upload", "wire"), 300)
	assertWGValue(t, c, directKey(key, "upload", "original"), 300)
	assertWGValue(t, c, directKey(key, "download", "wire"), 500)
	assertWGValue(t, c, directKey(key, "download", "original"), 500)
	if len(c.udpCounters) != 0 {
		t.Errorf("udpCounters = %v, want empty for direct client", c.udpCounters)
	}
	if got := c.info[key].Path; got != "wireguard" {
		t.Errorf("info path = %q, want wireguard", got)
	}

	// Poll 3: endpoint later matches a UDPspeeder connection; the wg delta from
	// this poll must not be added to direct-path counters.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn("203.0.113.5:50000", []string{slip}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, slip, 450, 770),
	}}, poll)
	assertWGValue(t, c, directKey(key, "upload", "wire"), 300)
	assertWGValue(t, c, directKey(key, "upload", "original"), 300)
	assertWGValue(t, c, directKey(key, "download", "wire"), 500)
	assertWGValue(t, c, directKey(key, "download", "original"), 500)
	if got := c.info[key].Path; got != "udpspeeder" {
		t.Errorf("info path after endpoint switch = %q, want udpspeeder", got)
	}
}

func TestCollectorDoesNotDoubleCountUDPspeederClientOnDirectPath(t *testing.T) {
	c := NewCollector()
	const (
		key      = "key-alice"
		endpoint = "172.20.0.3:41001"
		outer    = "203.0.113.5:50000"
	)
	poll := time.Unix(1000, 0)

	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{endpoint}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, endpoint, 50, 60),
	}}, poll)

	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{endpoint}, 90, 112, 170, 225)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, endpoint, 130, 210),
	}}, poll)

	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 100)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 80)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 200)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 150)
	if len(c.wgCounters) != 0 {
		t.Errorf("wgCounters = %v, want empty for udpspeeder client", c.wgCounters)
	}
	if got := c.info[key].Path; got != "udpspeeder" {
		t.Errorf("info path = %q, want udpspeeder", got)
	}
}

func TestCollectorRenameKeepsClientIDHistory(t *testing.T) {
	c := NewCollector()
	const (
		key    = "key-alice"
		direct = "203.0.113.9:51820"
	)
	poll := time.Unix(1000, 0)

	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("old-name", key, direct, 100, 200),
	}}, poll)

	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("new-name", key, direct, 160, 280),
	}}, poll)

	assertWGValue(t, c, directKey(key, "upload", "wire"), 60)
	assertWGValue(t, c, directKey(key, "upload", "original"), 60)
	assertWGValue(t, c, directKey(key, "download", "wire"), 80)
	assertWGValue(t, c, directKey(key, "download", "original"), 80)
	if got := c.info[key].ClientName; got != "new-name" {
		t.Errorf("info name = %q, want new-name", got)
	}
}

func TestCollectorRemovedClientKeepsCountersButNotInfo(t *testing.T) {
	c := NewCollector()
	const (
		key      = "key-alice"
		endpoint = "172.20.0.3:41001"
		outer    = "203.0.113.5:50000"
	)
	poll := time.Unix(1000, 0)

	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{endpoint}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, endpoint, 0, 0),
	}}, poll)

	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{endpoint}, 20, 24, 40, 50)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, endpoint, 0, 0),
	}}, poll)
	if got := c.udpCounters[udpKey(key, "T0", "upload", "wire")]; got != 12 {
		t.Fatalf("upload wire before removal = %d, want 12", got)
	}

	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{}, poll)

	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 12)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 10)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 25)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 20)
	if _, ok := c.info[key]; ok {
		t.Errorf("info still has removed client: %+v", c.info[key])
	}
	if len(c.info) != 0 {
		t.Errorf("len(info) = %d, want 0", len(c.info))
	}
}

func TestCollectorIgnoresStaleSnapshot(t *testing.T) {
	c := NewCollector()
	const (
		key      = "key-alice"
		endpoint = "172.20.0.3:41001"
		outer    = "203.0.113.5:50000"
	)
	poll1 := time.Unix(1000, 0)
	stale := poll1.Add(-6 * time.Second)

	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(stale, statsConn(outer, []string{endpoint}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, endpoint, 100, 200),
	}}, poll1)

	if len(c.udpCounters) != 0 {
		t.Fatalf("udpCounters from stale snapshot = %v, want empty", c.udpCounters)
	}
	if got := c.info[key].Path; got != "wireguard" {
		t.Errorf("info path = %q, want wireguard (stale snapshot ignored)", got)
	}
	if len(c.wgCounters) != 0 {
		t.Errorf("wgCounters on baseline poll = %v, want empty", c.wgCounters)
	}

	// A stale snapshot must not teach the forwarding host either: the next
	// poll with no valid snapshot still treats the client as direct.
	poll2 := poll1.Add(time.Second)
	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, endpoint, 110, 220),
	}}, poll2)
	assertWGValue(t, c, directKey(key, "upload", "wire"), 10)
	assertWGValue(t, c, directKey(key, "download", "wire"), 20)
	if got := c.info[key].Path; got != "wireguard" {
		t.Errorf("info path = %q, want wireguard", got)
	}
}

func TestCollectorAmbiguousConnectionNotAttributed(t *testing.T) {
	c := NewCollector()
	const (
		key1  = "key-alice"
		key2  = "key-bob"
		e1    = "172.20.0.3:41001"
		e2    = "172.20.0.4:41002"
		outer = "203.0.113.5:50000"
	)
	poll := time.Unix(1000, 0)

	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e1, e2}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key1, e1, 100, 200),
		wgClient("bob", key2, e2, 300, 400),
	}}, poll)

	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e1, e2}, 90, 112, 170, 225)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key1, e1, 150, 260),
		wgClient("bob", key2, e2, 360, 470),
	}}, poll)

	if len(c.udpCounters) != 0 {
		t.Errorf("udpCounters for ambiguous connection = %v, want empty", c.udpCounters)
	}
	if len(c.wgCounters) != 0 {
		t.Errorf("wgCounters for ambiguous connection = %v, want empty", c.wgCounters)
	}
	if got := c.info[key1].Path; got != "udpspeeder" {
		t.Errorf("alice path = %q, want udpspeeder", got)
	}
	if got := c.info[key2].Path; got != "udpspeeder" {
		t.Errorf("bob path = %q, want udpspeeder", got)
	}
}

func TestCollectorRemembersUDPspeederHostWhenSnapshotMissingOrStale(t *testing.T) {
	c := NewCollector()
	const (
		key   = "key-alice"
		e     = "172.20.0.3:41001"
		outer = "203.0.113.5:50000"
	)
	poll := time.Unix(1000, 0)

	// Poll 1: valid snapshot matches the client via T0 and teaches the host.
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, e, 100, 200),
	}}, poll)
	if got := c.info[key].Path; got != "udpspeeder" {
		t.Fatalf("info path after poll1 = %q, want udpspeeder", got)
	}

	// Poll 2: tier snapshot is missing entirely and the client endpoint moved
	// to a new port on the same learned forwarding host. wg counters advance,
	// but no wireguard direct counters may accumulate.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, "172.20.0.3:41002", 400, 700),
	}}, poll)
	if len(c.wgCounters) != 0 {
		t.Fatalf("wgCounters after missing snapshot = %v, want empty", c.wgCounters)
	}
	if got := c.info[key].Path; got != "udpspeeder" {
		t.Errorf("info path after missing snapshot = %q, want udpspeeder", got)
	}

	// Poll 3: tier snapshot exists but is stale, and wg counters advance again.
	poll = poll.Add(time.Second)
	stale := poll.Add(-6 * time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(stale, statsConn(outer, []string{e}, 900, 1000, 2000, 3000)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, e, 500, 900),
	}}, poll)
	if len(c.wgCounters) != 0 {
		t.Errorf("wgCounters after stale snapshot = %v, want empty", c.wgCounters)
	}
	for k, v := range c.udpCounters {
		if v != 0 {
			t.Errorf("udpCounters[%+v] = %d from stale snapshot, want 0", k, v)
		}
	}
	if got := c.info[key].Path; got != "udpspeeder" {
		t.Errorf("info path after stale snapshot = %q, want udpspeeder", got)
	}

	// Poll 4: fresh snapshot returns. The connection was absent from valid
	// snapshots in poll2/poll3, so it starts a new baseline (delta 0) and the
	// stale poll3 counters are not applied.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 100, 120, 200, 240)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, e, 900, 1200),
	}}, poll)
	for k, v := range c.udpCounters {
		if v != 0 {
			t.Errorf("udpCounters[%+v] = %d after re-baseline, want 0", k, v)
		}
	}
	if len(c.wgCounters) != 0 {
		t.Errorf("wgCounters after fresh snapshot = %v, want empty", c.wgCounters)
	}

	// Poll 5: increments on the fresh connection accumulate normally.
	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll, statsConn(outer, []string{e}, 200, 250, 350, 430)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		wgClient("alice", key, e, 900, 1200),
	}}, poll)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "original"), 100)
	assertUDPValue(t, c, udpKey(key, "T0", "upload", "wire"), 130)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "original"), 150)
	assertUDPValue(t, c, udpKey(key, "T0", "download", "wire"), 190)
	if len(c.wgCounters) != 0 {
		t.Errorf("wgCounters after fresh increments = %v, want empty", c.wgCounters)
	}
}
