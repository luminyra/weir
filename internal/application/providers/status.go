package providers

import (
	"time"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// ProbeResult is the outcome of a test request to one provider endpoint.
type ProbeResult struct {
	Dialect string `json:"dialect"`
	URL     string `json:"url"`
	OK      bool   `json:"ok"`
	Status  int    `json:"status,omitempty"`
	// Latency is the time to the full response, in milliseconds.
	Latency int64  `json:"latency_ms"`
	Error   string `json:"error,omitempty"`
	// Output is the start of the reply on success.
	Output string `json:"output,omitempty"`
}

// QuotaStatus is a credential's quota as the admin API shows it.
type QuotaStatus struct {
	upstream.Quota
	// Source is the reader.
	Source string `json:"source"`
	// Exhausted is true when the credential rests for want of quota, and
	// RestsUntil when that ends, if known.
	Exhausted  bool       `json:"exhausted"`
	RestsUntil *time.Time `json:"rests_until,omitzero"`
}
