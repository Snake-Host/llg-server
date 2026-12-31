package main

type WgEasyClient struct {
	Name        string  `json:"name"`
	IPv4Address string  `json:"ipv4Address"`
	IPv6Address string  `json:"ipv6Address"`
	PublicKey   string  `json:"publicKey"`
	Endpoint    *string `json:"endpoint"`
	TransferRx  *uint64 `json:"transferRx"`
	TransferTx  *uint64 `json:"transferTx"`
}

type WgEasyMetrics struct {
	Clients []WgEasyClient `json:"clients"`
}

type StatsBytes struct {
	OriginalBytes uint64 `json:"original_bytes"`
	WireBytes     uint64 `json:"wire_bytes"`
}

type StatsConnection struct {
	Outer     string     `json:"outer"`
	Endpoints []string   `json:"endpoints"`
	Upload    StatsBytes `json:"upload"`
	Download  StatsBytes `json:"download"`
}

type StatsSnapshot struct {
	ListenPort  int               `json:"listen_port"`
	TimestampMs int64             `json:"timestamp_ms"`
	Connections []StatsConnection `json:"connections"`
}
