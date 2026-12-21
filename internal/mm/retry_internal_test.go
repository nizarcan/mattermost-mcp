package mm

import (
	"net/http"
	"testing"
	"time"
)

func TestRetryDelayHonorsRetryAfterAndBackoff(t *testing.T) {
	c := &Client{retryBaseDelay: 100 * time.Millisecond}
	if got := c.retryDelay(0, "2"); got != 2*time.Second {
		t.Errorf("Retry-After 2 = %v, want 2s", got)
	}
	if got := c.retryDelay(0, "0"); got != 0 {
		t.Errorf("Retry-After 0 = %v, want 0", got)
	}
	if got := c.retryDelay(0, "-5"); got != 0 {
		t.Errorf("negative Retry-After = %v, want 0", got)
	}
	if got := c.retryDelay(0, "999999"); got != 60*time.Second {
		t.Errorf("huge Retry-After = %v, want capped 60s", got)
	}
	// HTTP-date form in the future.
	future := time.Now().Add(5 * time.Second).UTC().Format(http.TimeFormat)
	if got := c.retryDelay(0, future); got < 3*time.Second || got > 6*time.Second {
		t.Errorf("HTTP-date Retry-After = %v, want about 5s", got)
	}
	past := time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)
	if got := c.retryDelay(0, past); got != 0 {
		t.Errorf("past HTTP-date Retry-After = %v, want 0", got)
	}
	// Exponential backoff + jitter bounded by [base<<attempt, base<<attempt + base/2].
	for attempt := 0; attempt < 5; attempt++ {
		base := 100 * time.Millisecond << attempt
		got := c.retryDelay(attempt, "not-a-delay")
		if got < base || got > base+50*time.Millisecond {
			t.Errorf("attempt %d backoff = %v, want within [%v, %v]", attempt, got, base, base+50*time.Millisecond)
		}
	}
	// Jitter varies across calls (statistically; 20 draws must not all be equal).
	seen := map[time.Duration]bool{}
	for i := 0; i < 20; i++ {
		seen[c.retryDelay(0, "")] = true
	}
	if len(seen) < 2 {
		t.Errorf("backoff jitter did not vary across calls: %v", seen)
	}
	// Large attempt values are capped at 30s (+jitter).
	if got := c.retryDelay(50, ""); got < 30*time.Second || got > 30*time.Second+50*time.Millisecond {
		t.Errorf("capped backoff = %v", got)
	}
}
