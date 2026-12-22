package protocol

import "time"

// Limits of architecture 5.16. The server checks every one of them, whatever the agent
// does (prompt 5.4); the agent keeps to them so that it is not refused. The load test (A5)
// checks them again.
const (
	// MaxSmallRequest bounds enroll and poll: about 6.3 KiB are envelope, and enroll also
	// carries the agent's key string of about 5.8 KiB.
	MaxSmallRequest = 32 << 10
	// MaxServerKeyResponse bounds the answer of GET /agent/v1/server-key.
	MaxServerKeyResponse = 8 << 10
	// MaxPollResponse bounds poll.ok and every other answer to the agent.
	MaxPollResponse = 1 << 20
	// MaxStateRequest bounds a state delivery on the wire …
	MaxStateRequest = 8 << 20
	// … and decompressed.
	MaxStatePayload = 32 << 20
	// MaxMetricsRequest and MaxMetricsPayload bound a delivery of metrics on the wire and
	// decompressed. The agent sends about MetricsDeliveryBytes of records, or one record
	// alone, which may take 8 MiB (metrics.MaxRecordBytes); with the envelope it fits, even
	// where gzip gains nothing.
	MaxMetricsRequest = 10 << 20
	MaxMetricsPayload = 10 << 20

	// AgentRequestsPerSecond and AgentRequestBurst limit the deliveries of one agent. The
	// open long poll does not count against them; a new poll replaces the old one.
	AgentRequestsPerSecond = 10
	AgentRequestBurst      = 30
)

// Polling (prompt 3, architecture 5.15).
const (
	// DefaultPollTimeout is how long the server holds a poll without news; below the usual
	// limits of proxies and NAT. The server tells the agent the value in effect.
	DefaultPollTimeout = 55 * time.Second
	// ClientTimeoutExtra is added to the poll timeout for the agent's HTTP client.
	ClientTimeoutExtra = 15 * time.Second
	// MaxBackoff is the longest wait before the agent tries again.
	MaxBackoff = 60 * time.Second
	// MaxStartDelay is the longest random delay at agent start (prompt 7).
	MaxStartDelay = 10 * time.Second
	// RetryPreferredAfter is how long the agent stays on a fallback address before it tries
	// the addresses before it again.
	RetryPreferredAfter = 5 * time.Minute
)
