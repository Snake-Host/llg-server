package main

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func renderClient(name, publicKey, endpoint, ipv4, ipv6 string, rx, tx uint64) WgEasyClient {
	c := wgClient(name, publicKey, endpoint, rx, tx)
	c.IPv4Address = ipv4
	c.IPv6Address = ipv6
	return c
}

func containsLine(t *testing.T, out, line string) {
	t.Helper()
	for _, got := range strings.Split(out, "\n") {
		if got == line {
			return
		}
	}
	t.Errorf("output missing exact line %q\nfull output:\n%s", line, out)
}

func TestRenderPrometheusFormatsSeries(t *testing.T) {
	c := NewCollector()
	const (
		key      = "key-udp"
		endpoint = "172.20.0.3:41001"
		outer    = "203.0.113.5:50000"
	)
	poll1 := time.Unix(1000, 0)

	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll1, statsConn(outer, []string{endpoint}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		renderClient("Phone", key, endpoint, "10.42.42.2", "fd00::2", 0, 0),
	}}, poll1)

	poll2 := poll1.Add(time.Second)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(poll2, statsConn(outer, []string{endpoint}, 90, 112, 170, 225)),
	}, WgEasyMetrics{Clients: []WgEasyClient{
		renderClient("Phone", key, endpoint, "10.42.42.2", "fd00::2", 0, 0),
	}}, poll2)

	out := c.RenderPrometheus()

	for _, want := range []string{
		`# HELP llg_udpspeeder_bytes_total`,
		`# TYPE llg_udpspeeder_bytes_total counter`,
		`# HELP llg_wireguard_bytes_total`,
		`# TYPE llg_wireguard_bytes_total counter`,
		`# HELP llg_client_info`,
		`# TYPE llg_client_info gauge`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\nfull output:\n%s", want, out)
		}
	}

	containsLine(t, out, `llg_client_info{client_id="key-udp",client_name="Phone",ipv4="10.42.42.2",ipv6="fd00::2",path="udpspeeder"} 1`)
	containsLine(t, out, `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="upload",layer="wire"} 100`)
	containsLine(t, out, `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="upload",layer="original"} 80`)
	containsLine(t, out, `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="download",layer="wire"} 200`)
	containsLine(t, out, `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="download",layer="original"} 150`)

	// Rendering is deterministic.
	if got := c.RenderPrometheus(); got != out {
		t.Errorf("RenderPrometheus not deterministic\nfirst:\n%s\nsecond:\n%s", out, got)
	}
}

func TestRenderPrometheusDirectSeries(t *testing.T) {
	c := NewCollector()
	const (
		key    = "key-direct"
		direct = "203.0.113.9:51820"
	)
	poll := time.Unix(1000, 0)

	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		renderClient("Laptop", key, direct, "10.42.42.3", "", 100, 200),
	}}, poll)

	poll = poll.Add(time.Second)
	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		renderClient("Laptop", key, direct, "10.42.42.3", "", 400, 700),
	}}, poll)

	out := c.RenderPrometheus()

	containsLine(t, out, `llg_client_info{client_id="key-direct",client_name="Laptop",ipv4="10.42.42.3",ipv6="",path="wireguard"} 1`)
	containsLine(t, out, `llg_wireguard_bytes_total{client_id="key-direct",direction="upload",layer="wire"} 300`)
	containsLine(t, out, `llg_wireguard_bytes_total{client_id="key-direct",direction="upload",layer="original"} 300`)
	containsLine(t, out, `llg_wireguard_bytes_total{client_id="key-direct",direction="download",layer="wire"} 500`)
	containsLine(t, out, `llg_wireguard_bytes_total{client_id="key-direct",direction="download",layer="original"} 500`)
}

func TestRenderPrometheusEscapesLabelValues(t *testing.T) {
	c := NewCollector()
	const key = "key-esc"
	direct := "203.0.113.9:51820"
	poll := time.Unix(1000, 0)

	c.Update(map[string]StatsSnapshot{}, WgEasyMetrics{Clients: []WgEasyClient{
		renderClient("a\"b\\c\nd", key, direct, "", "", 0, 0),
	}}, poll)

	out := c.RenderPrometheus()
	want := `llg_client_info{client_id="key-esc",client_name="a\"b\\c\nd",ipv4="",ipv6="",path="wireguard"} 1`

	containsLine(t, out, want)
	// No raw newline may appear inside the label value.
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "llg_client_info{") && line != want {
			t.Errorf("unexpected client_info line: %q, want %q", line, want)
		}
	}
}

func TestRenderPrometheusEmptyState(t *testing.T) {
	for name, c := range map[string]*Collector{
		"new":  NewCollector(),
		"zero": {},
	} {
		out := c.RenderPrometheus()
		for _, want := range []string{
			`# HELP llg_udpspeeder_bytes_total`,
			`# TYPE llg_udpspeeder_bytes_total counter`,
			`# HELP llg_wireguard_bytes_total`,
			`# TYPE llg_wireguard_bytes_total counter`,
			`# HELP llg_client_info`,
			`# TYPE llg_client_info gauge`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: output missing %q\nfull output:\n%s", name, want, out)
			}
		}
		if strings.Contains(out, "NaN") || strings.Contains(out, "Inf") {
			t.Errorf("%s: empty output contains non-finite value:\n%s", name, out)
		}
		for _, line := range strings.Split(out, "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			t.Errorf("%s: unexpected sample line in empty state: %q", name, line)
		}
	}
}

func TestRenderPrometheusConcurrentWithUpdate(t *testing.T) {
	c := NewCollector()
	const (
		key      = "key-race"
		endpoint = "172.20.0.3:41001"
		outer    = "203.0.113.5:50000"
	)
	poll := time.Unix(1000, 0)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 1; i <= 50; i++ {
			now := poll.Add(time.Duration(i) * time.Second)
			n := uint64(i * 10)
			c.Update(map[string]StatsSnapshot{
				"T0": snapshotAt(now, statsConn(outer, []string{endpoint}, n, n+1, n+2, n+3)),
			}, WgEasyMetrics{Clients: []WgEasyClient{
				renderClient("Phone", key, endpoint, "10.42.42.2", "fd00::2", 0, 0),
			}}, now)
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			if out := c.RenderPrometheus(); out == "" {
				t.Errorf("RenderPrometheus returned empty output")
			}
		}
	}()
	wg.Wait()
}
