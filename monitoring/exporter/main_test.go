package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const wgEasyMetricsFixture = `{
  "clients": [
    {
      "name": "alice",
      "enabled": true,
      "ipv4Address": "10.8.0.2",
      "ipv6Address": "fd42::2",
      "publicKey": "pub-alice",
      "endpoint": "172.20.0.3:41001",
      "latestHandshakeAt": "2026-12-31T12:00:00.000Z",
      "transferRx": 1234,
      "transferTx": 5678
    },
    {
      "name": "bob",
      "enabled": false,
      "ipv4Address": "10.8.0.3",
      "ipv6Address": "fd42::3",
      "publicKey": "pub-bob",
      "endpoint": null,
      "latestHandshakeAt": null,
      "transferRx": null,
      "transferTx": null
    }
  ]
}`

func TestFetchWgEasySendsBearerAndDecodes(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(wgEasyMetricsFixture))
	}))
	defer srv.Close()

	wg, err := fetchWgEasy(context.Background(), srv.Client(), srv.URL, "secret")
	if err != nil {
		t.Fatalf("fetchWgEasy returned error: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	if gotPath != "/metrics/json" {
		t.Errorf("path = %q, want /metrics/json", gotPath)
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("Authorization = %q, want Bearer secret", gotAuth)
	}
	if len(wg.Clients) != 2 {
		t.Fatalf("len(Clients) = %d, want 2", len(wg.Clients))
	}

	alice := wg.Clients[0]
	if alice.Name != "alice" || alice.PublicKey != "pub-alice" {
		t.Errorf("alice name/publicKey = %q/%q", alice.Name, alice.PublicKey)
	}
	if alice.IPv4Address != "10.8.0.2" || alice.IPv6Address != "fd42::2" {
		t.Errorf("alice ipv4/ipv6 = %q/%q", alice.IPv4Address, alice.IPv6Address)
	}
	if alice.Endpoint == nil || *alice.Endpoint != "172.20.0.3:41001" {
		t.Errorf("alice endpoint = %v, want 172.20.0.3:41001", alice.Endpoint)
	}
	if alice.TransferRx == nil || *alice.TransferRx != 1234 {
		t.Errorf("alice transferRx = %v, want 1234", alice.TransferRx)
	}
	if alice.TransferTx == nil || *alice.TransferTx != 5678 {
		t.Errorf("alice transferTx = %v, want 5678", alice.TransferTx)
	}

	bob := wg.Clients[1]
	if bob.Name != "bob" || bob.PublicKey != "pub-bob" {
		t.Errorf("bob name/publicKey = %q/%q", bob.Name, bob.PublicKey)
	}
	if bob.Endpoint != nil {
		t.Errorf("bob endpoint = %v, want nil", *bob.Endpoint)
	}
	if bob.TransferRx != nil || bob.TransferTx != nil {
		t.Errorf("bob transferRx/Tx = %v/%v, want nil", bob.TransferRx, bob.TransferTx)
	}
}

func TestFetchWgEasyErrorsOnNon200AndInvalidJSON(t *testing.T) {
	t.Run("non-200", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusInternalServerError)
		}))
		defer srv.Close()
		if _, err := fetchWgEasy(context.Background(), srv.Client(), srv.URL, "secret"); err == nil {
			t.Fatal("fetchWgEasy returned nil error for HTTP 500")
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"clients": [`))
		}))
		defer srv.Close()
		if _, err := fetchWgEasy(context.Background(), srv.Client(), srv.URL, "secret"); err == nil {
			t.Fatal("fetchWgEasy returned nil error for invalid JSON")
		}
	})
}

func TestPollOnceKeepsStateOnFetchError(t *testing.T) {
	now := time.Unix(1000, 0)
	c := NewCollector()
	client := wgClient("alice", "pub-alice", "172.20.0.3:41001", 0, 0)
	c.Update(map[string]StatsSnapshot{
		"T0": snapshotAt(now, statsConn("203.0.113.5:50000", []string{"172.20.0.3:41001"}, 10, 12, 20, 25)),
	}, WgEasyMetrics{Clients: []WgEasyClient{client}}, now)
	before := c.RenderPrometheus()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	statsDir := t.TempDir()
	err := pollOnce(context.Background(), srv.Client(), srv.URL, "secret", statsDir, c, now.Add(time.Second))
	if err == nil {
		t.Fatal("pollOnce returned nil error for HTTP 500")
	}
	if after := c.RenderPrometheus(); after != before {
		t.Errorf("metrics changed after failed fetch:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestReadSnapshotsFiltersTiersAndStaleOrInvalid(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1000, 0)

	writeFile := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	valid, err := json.Marshal(StatsSnapshot{
		ListenPort:  33820,
		TimestampMs: now.UnixMilli(),
		Connections: []StatsConnection{statsConn("203.0.113.5:50000", []string{"172.20.0.3:41001"}, 10, 12, 20, 25)},
	})
	if err != nil {
		t.Fatalf("marshal valid snapshot: %v", err)
	}
	stale, err := json.Marshal(StatsSnapshot{
		ListenPort:  33821,
		TimestampMs: now.Add(-6 * time.Second).UnixMilli(),
	})
	if err != nil {
		t.Fatalf("marshal stale snapshot: %v", err)
	}

	writeFile("T0.json", string(valid))
	writeFile("T1.json", string(stale))
	writeFile("T2.json", `{not json`)
	writeFile("notes.json", string(valid))

	snaps := readSnapshots(dir, now)
	if len(snaps) != 1 {
		t.Fatalf("len(snapshots) = %d, want 1: %v", len(snaps), snaps)
	}
	snap, ok := snaps["T0"]
	if !ok {
		t.Fatalf("snapshots missing T0: %v", snaps)
	}
	if snap.ListenPort != 33820 || snap.TimestampMs != now.UnixMilli() {
		t.Errorf("T0 snapshot = %+v", snap)
	}
	if len(snap.Connections) != 1 || snap.Connections[0].Outer != "203.0.113.5:50000" {
		t.Errorf("T0 connections = %+v", snap.Connections)
	}
}

func TestMetricsHandlerAndHealthz(t *testing.T) {
	c := NewCollector()
	h := metricsHandler(c)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain; version=0.0.4; charset=utf-8" {
		t.Errorf("/metrics Content-Type = %q", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, "# HELP llg_udpspeeder_bytes_total") {
		t.Errorf("/metrics body missing metric header:\n%s", body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); body != "ok" {
		t.Errorf("/healthz body = %q, want ok", body)
	}
}
