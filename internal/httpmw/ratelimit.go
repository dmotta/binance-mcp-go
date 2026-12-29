package httpmw

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	weightHeader    = "X-Mbx-Used-Weight-1M"
	weightThreshold = 1100
	weightLimit     = 1200

	// defaultRetryAfter applies to a 429/418 without a usable Retry-After.
	defaultRetryAfter = time.Minute
	// maxRetryAfter bounds an upstream-supplied Retry-After. Binance IP bans
	// last at most 3 days; anything longer is treated as that.
	maxRetryAfter = 72 * time.Hour
	// maxWait is the longest a request without a deadline is held back.
	maxWait = time.Minute
)

// RateLimitError reports that a request was not sent because the host asked
// this client to back off for longer than the request can wait.
type RateLimitError struct {
	Host       string
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("rate limited by %s: request not sent, retry in %s", e.Host, e.RetryAfter.Round(time.Second))
}

// rateLimitTransport holds requests back while a host is rate limiting us.
// State is kept per host: spot, futures and options have independent limits,
// so exhausting one must not delay requests (e.g. closing a position) on
// another. It never blocks past the request's own deadline.
type rateLimitTransport struct {
	next http.RoundTripper
	now  func() time.Time                           // injectable for tests
	wait func(context.Context, time.Duration) error // injectable for tests

	mu           sync.Mutex
	blockedUntil map[string]time.Time // by host
}

func NewRateLimitTransport(next http.RoundTripper) http.RoundTripper {
	return &rateLimitTransport{
		next:         next,
		now:          time.Now,
		wait:         sleepContext,
		blockedUntil: map[string]time.Time{},
	}
}

// sleepContext sleeps for d or until ctx is done, whichever comes first.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (t *rateLimitTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.holdBack(req); err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}

	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	host, now := req.URL.Host, t.now()
	if w, perr := strconv.ParseInt(resp.Header.Get(weightHeader), 10, 64); perr == nil && w >= weightThreshold {
		// The weight counter resets at the start of each minute.
		t.block(host, now.Truncate(time.Minute).Add(time.Minute))
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusTeapot {
		// The response is returned right away; only later requests are held back.
		t.block(host, now.Add(retryAfter(resp)))
	}
	return resp, nil
}

// holdBack waits until the host accepts requests again, or fails at once if
// that is later than the request can wait.
func (t *rateLimitTransport) holdBack(req *http.Request) error {
	host, now := req.URL.Host, t.now()
	t.mu.Lock()
	d := t.blockedUntil[host].Sub(now)
	t.mu.Unlock()
	if d <= 0 {
		return nil
	}
	budget := maxWait
	if deadline, ok := req.Context().Deadline(); ok {
		budget = min(budget, deadline.Sub(now))
	}
	if d >= budget {
		return &RateLimitError{Host: host, RetryAfter: d}
	}
	return t.wait(req.Context(), d)
}

func (t *rateLimitTransport) block(host string, until time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if until.After(t.blockedUntil[host]) {
		t.blockedUntil[host] = until
	}
}

func retryAfter(resp *http.Response) time.Duration {
	secs, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64)
	if err != nil || secs < 0 {
		return defaultRetryAfter
	}
	if secs > int64(maxRetryAfter/time.Second) {
		return maxRetryAfter
	}
	return time.Duration(secs) * time.Second
}
