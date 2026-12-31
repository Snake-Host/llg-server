package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	defaultWgEasyURL   = "http://wg-easy:51821"
	defaultStatsDir    = "/run/udpspeeder"
	defaultListenAddr  = ":9101"
	defaultPollPeriod  = time.Second
	wgEasyFetchTimeout = 5 * time.Second
)

var tierFilePattern = regexp.MustCompile(`^T[0-7]\.json$`)

type config struct {
	wgEasyURL    string
	token        string
	statsDir     string
	listenAddr   string
	pollInterval time.Duration
}

func loadConfig() (config, error) {
	cfg := config{
		wgEasyURL:    envOrDefault("WG_EASY_URL", defaultWgEasyURL),
		token:        os.Getenv("WG_EASY_METRICS_TOKEN"),
		statsDir:     envOrDefault("STATS_DIR", defaultStatsDir),
		listenAddr:   envOrDefault("LISTEN_ADDR", defaultListenAddr),
		pollInterval: defaultPollPeriod,
	}
	if cfg.token == "" {
		return config{}, errors.New("WG_EASY_METRICS_TOKEN is required")
	}
	if raw := os.Getenv("POLL_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("invalid POLL_INTERVAL %q", raw)
		}
		cfg.pollInterval = d
	}
	return cfg, nil
}

func envOrDefault(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func fetchWgEasy(ctx context.Context, client *http.Client, baseURL, token string) (WgEasyMetrics, error) {
	ctx, cancel := context.WithTimeout(ctx, wgEasyFetchTimeout)
	defer cancel()

	url := strings.TrimRight(baseURL, "/") + "/metrics/json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return WgEasyMetrics{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		return WgEasyMetrics{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return WgEasyMetrics{}, fmt.Errorf("wg-easy /metrics/json returned HTTP %d", resp.StatusCode)
	}

	var metrics WgEasyMetrics
	if err := json.NewDecoder(resp.Body).Decode(&metrics); err != nil {
		return WgEasyMetrics{}, fmt.Errorf("decode wg-easy metrics: %w", err)
	}
	return metrics, nil
}

func readSnapshots(dir string, now time.Time) map[string]StatsSnapshot {
	out := make(map[string]StatsSnapshot)
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Printf("read stats dir %s: %v", dir, err)
		return out
	}

	nowMs := now.UnixMilli()
	for _, entry := range entries {
		name := entry.Name()
		if !tierFilePattern.MatchString(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var snap StatsSnapshot
		if err := json.Unmarshal(data, &snap); err != nil {
			continue
		}
		if nowMs-snap.TimestampMs > snapshotStaleMs {
			continue
		}
		out[strings.TrimSuffix(name, ".json")] = snap
	}
	return out
}

func pollOnce(ctx context.Context, client *http.Client, baseURL, token, statsDir string, c *Collector, now time.Time) error {
	wg, err := fetchWgEasy(ctx, client, baseURL, token)
	if err != nil {
		return err
	}
	c.Update(readSnapshots(statsDir, now), wg, now)
	return nil
}

func metricsHandler(c *Collector) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = io.WriteString(w, c.RenderPrometheus())
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	return mux
}

func pollLoop(ctx context.Context, client *http.Client, cfg config, c *Collector) {
	poll := func() {
		if err := pollOnce(ctx, client, cfg.wgEasyURL, cfg.token, cfg.statsDir, c, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("poll failed (keeping previous metrics): %v", err)
		}
	}
	poll()
	ticker := time.NewTicker(cfg.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll()
		}
	}
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	c := NewCollector()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client := &http.Client{}
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		pollLoop(ctx, client, cfg, c)
	}()

	srv := &http.Server{
		Addr:              cfg.listenAddr,
		Handler:           metricsHandler(c),
		ReadHeaderTimeout: 5 * time.Second,
	}
	serverErr := make(chan error, 1)
	go func() {
		log.Printf("exporter listening on %s (wg-easy %s, stats %s, poll %s)",
			cfg.listenAddr, cfg.wgEasyURL, cfg.statsDir, cfg.pollInterval)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case <-ctx.Done():
		log.Printf("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("http shutdown: %v", err)
		}
		<-pollDone
		<-serverErr
	case err := <-serverErr:
		if err != nil {
			log.Fatalf("http server: %v", err)
		}
	}
}
