package httpmw

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeRT is a programmable RoundTripper for tests.
type fakeRT struct {
	mu        sync.Mutex
	calls     int32
	bodies    []string // captured request bodies, one per call
	responses []*http.Response
	errs      []error
}

func (f *fakeRT) RoundTrip(req *http.Request) (*http.Response, error) {
	n := atomic.AddInt32(&f.calls, 1) - 1
	body := ""
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		body = string(b)
	}
	f.mu.Lock()
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()

	i := int(n)
	var resp *http.Response
	var err error
	if i < len(f.responses) {
		resp = f.responses[i]
	}
	if i < len(f.errs) {
		err = f.errs[i]
	}
	return resp, err
}

func resp(status int) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("")),
	}
}

// reqWithBody builds a POST request; used by the circuit-breaker and rate-limit
// tests, whose behavior is independent of the HTTP method.
func reqWithBody(body string) *http.Request {
	r, _ := http.NewRequest(http.MethodPost, "https://api.binance.com/order", strings.NewReader(body))
	return r
}

// reqGet builds an idempotent GET request — the only kind the retry layer is
// allowed to replay.
func reqGet() *http.Request {
	r, _ := http.NewRequest(http.MethodGet, "https://api.binance.com/api/v3/order", nil)
	return r
}

// reqGetWithBody builds a GET carrying a rewindable body, to exercise the
// body-rewind clone path on a retryable method.
func reqGetWithBody(body string) *http.Request {
	r, _ := http.NewRequest(http.MethodGet, "https://api.binance.com/api/v3/order", strings.NewReader(body))
	return r
}

// reqPost builds a non-idempotent POST — an order-placement shape that must
// never be retried, even when its body is rewindable.
func reqPost(body string) *http.Request {
	r, _ := http.NewRequest(http.MethodPost, "https://api.binance.com/api/v3/order", strings.NewReader(body))
	return r
}

// ─── Retry ───────────────────────────────────────────────────────────────────

func TestRetry_SuccessNoRetry(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{resp(200)}}
	rt := NewRetryTransport(f)
	r, err := rt.RoundTrip(reqGet())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.StatusCode != 200 {
		t.Fatalf("want 200, got %d", r.StatusCode)
	}
	if f.calls != 1 {
		t.Fatalf("want 1 call, got %d", f.calls)
	}
}

func TestRetry_RetriesOn5xxThenSucceeds(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{resp(503), resp(200)}}
	rt := NewRetryTransport(f)
	r, err := rt.RoundTrip(reqGet())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.StatusCode != 200 {
		t.Fatalf("want 200, got %d", r.StatusCode)
	}
	if f.calls != 2 {
		t.Fatalf("want 2 calls, got %d", f.calls)
	}
}

func TestRetry_RewindsBodyOnEachAttempt(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{resp(500), resp(500), resp(200)}}
	rt := NewRetryTransport(f)
	if _, err := rt.RoundTrip(reqGetWithBody("query-payload")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if f.calls != 3 {
		t.Fatalf("want 3 calls, got %d", f.calls)
	}
	for i, b := range f.bodies {
		if b != "query-payload" {
			t.Fatalf("attempt %d sent body %q, want full body each time", i, b)
		}
	}
}

func TestRetry_RetriesOnNetworkError(t *testing.T) {
	f := &fakeRT{
		responses: []*http.Response{nil, resp(200)},
		errs:      []error{errors.New("conn reset"), nil},
	}
	rt := NewRetryTransport(f)
	r, err := rt.RoundTrip(reqGet())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r == nil || r.StatusCode != 200 {
		t.Fatalf("want 200 after retry")
	}
	if f.calls != 2 {
		t.Fatalf("want 2 calls, got %d", f.calls)
	}
}

func TestRetry_GivesUpAfterMaxAttempts(t *testing.T) {
	f := &fakeRT{
		responses: []*http.Response{nil, nil, nil},
		errs:      []error{errors.New("e"), errors.New("e"), errors.New("e")},
	}
	rt := NewRetryTransport(f)
	_, err := rt.RoundTrip(reqGet())
	if err == nil {
		t.Fatal("expected error after exhausting attempts")
	}
	if f.calls != maxRetryAttempts {
		t.Fatalf("want %d calls, got %d", maxRetryAttempts, f.calls)
	}
}

// TestRetry_PostNotRetriedOn5xx is the core safety guarantee: a state-changing
// POST (order placement) that returns 5xx must be sent exactly once. Binance may
// have executed the order before returning the error, so a retry could duplicate
// the trade. OWASP A04:2021.
func TestRetry_PostNotRetriedOn5xx(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{resp(500), resp(200)}}
	rt := NewRetryTransport(f)

	out, err := rt.RoundTrip(reqPost("symbol=BTCUSDT&side=BUY&signature=abc"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.StatusCode != 500 {
		t.Fatalf("want passthrough 500, got %d", out.StatusCode)
	}
	if f.calls != 1 {
		t.Fatalf("non-idempotent POST must be sent once, got %d calls", f.calls)
	}
}

// TestRetry_PostNotRetriedOnNetworkError: a dropped connection on a POST must
// not be retried either — the request may already have reached Binance.
func TestRetry_PostNotRetriedOnNetworkError(t *testing.T) {
	f := &fakeRT{
		responses: []*http.Response{nil, resp(200)},
		errs:      []error{errors.New("conn reset"), nil},
	}
	rt := NewRetryTransport(f)

	_, err := rt.RoundTrip(reqPost("x"))
	if err == nil {
		t.Fatal("expected the transport error to surface without a retry")
	}
	if f.calls != 1 {
		t.Fatalf("non-idempotent POST must be sent once, got %d calls", f.calls)
	}
}

// TestRetry_DeleteNotRetried: order cancellation (DELETE) is likewise sent once.
func TestRetry_DeleteNotRetried(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{resp(503), resp(200)}}
	rt := NewRetryTransport(f)
	r, _ := http.NewRequest(http.MethodDelete, "https://api.binance.com/api/v3/order", nil)

	out, err := rt.RoundTrip(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.StatusCode != 503 {
		t.Fatalf("want passthrough 503, got %d", out.StatusCode)
	}
	if f.calls != 1 {
		t.Fatalf("non-idempotent DELETE must be sent once, got %d calls", f.calls)
	}
}

// A backoff pause ends when the request's context does.
func TestRetry_StopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	rt := NewRetryTransport(rtFunc(func(*http.Request) (*http.Response, error) {
		calls++
		cancel()
		return resp(503), nil
	}))
	if _, err := rt.RoundTrip(reqGet().WithContext(ctx)); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("want context.Canceled after 1 call, got %v after %d", err, calls)
	}
}

func TestRetry_DoesNotRetryRateLimitRefusal(t *testing.T) {
	calls := 0
	rt := NewRetryTransport(rtFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, &RateLimitError{Host: "h", RetryAfter: time.Hour}
	}))
	if _, err := rt.RoundTrip(reqGet()); err == nil || calls != 1 {
		t.Fatalf("want 1 call and an error, got %d calls, err %v", calls, err)
	}
}

// ─── Circuit Breaker ─────────────────────────────────────────────────────────

func TestCircuitBreaker_PassesThroughSuccess(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{resp(200)}}
	rt := NewCircuitBreakerTransport(f)
	r, err := rt.RoundTrip(reqWithBody(""))
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("want 200 no error, got %v %v", r, err)
	}
}

func TestCircuitBreaker_TripsAfterConsecutiveFailures(t *testing.T) {
	responses := make([]*http.Response, 10)
	for i := range responses {
		responses[i] = resp(500)
	}
	f := &fakeRT{responses: responses}
	rt := NewCircuitBreakerTransport(f)

	// 5 consecutive 5xx should trip the breaker.
	for i := 0; i < 5; i++ {
		rt.RoundTrip(reqWithBody(""))
	}
	before := f.calls
	// Next call should be short-circuited (breaker open) → no new downstream call.
	_, err := rt.RoundTrip(reqWithBody(""))
	if err == nil {
		t.Fatal("expected breaker-open error")
	}
	if f.calls != before {
		t.Fatalf("breaker open should not call downstream: before=%d after=%d", before, f.calls)
	}
}

func TestCircuitBreaker_Returns5xxResponseToCaller(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{resp(502)}}
	rt := NewCircuitBreakerTransport(f)
	r, err := rt.RoundTrip(reqWithBody(""))
	if err != nil {
		t.Fatalf("first 5xx should surface the response, not an error: %v", err)
	}
	if r == nil || r.StatusCode != 502 {
		t.Fatalf("want 502 response, got %v", r)
	}
}

// Five failed spot reads must not block a request to another endpoint, and
// above all not the closing of a futures position.
func TestCircuitBreaker_IsPerEndpoint(t *testing.T) {
	failing := rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && r.URL.Host == "api.binance.com" {
			return resp(503), nil
		}
		return resp(200), nil
	})
	rt := NewCircuitBreakerTransport(failing)
	for i := 0; i < 5; i++ {
		rt.RoundTrip(reqGet())
	}
	if _, err := rt.RoundTrip(reqGet()); err == nil {
		t.Fatal("the breaker of the failing endpoint should be open")
	}
	for _, target := range []string{"https://fapi.binance.com/fapi/v1/order", "https://api.binance.com/api/v3/order"} {
		r, _ := http.NewRequest(http.MethodPost, target, nil)
		if out, err := rt.RoundTrip(r); err != nil || out.StatusCode != 200 {
			t.Errorf("POST %s blocked by failures of another endpoint: %v", target, err)
		}
	}
}

// Requests the rate limiter refused never reached Binance; they must not open
// the breaker and prolong the outage.
func TestCircuitBreaker_IgnoresLocalRefusals(t *testing.T) {
	var next error = &RateLimitError{Host: "h", RetryAfter: time.Hour}
	rt := NewCircuitBreakerTransport(rtFunc(func(*http.Request) (*http.Response, error) {
		if next != nil {
			return nil, next
		}
		return resp(200), nil
	}))
	for i := 0; i < 10; i++ {
		rt.RoundTrip(reqGet())
	}
	next = nil
	if _, err := rt.RoundTrip(reqGet()); err != nil {
		t.Fatalf("breaker opened on local refusals: %v", err)
	}
}

// ─── Rate Limit ──────────────────────────────────────────────────────────────

// newTestLimiter returns a limiter with a fixed clock (30s into a minute) that
// records waits instead of sleeping.
func newTestLimiter(next http.RoundTripper) (*rateLimitTransport, *[]time.Duration) {
	rt := NewRateLimitTransport(next).(*rateLimitTransport)
	clock := time.Date(2026, 1, 1, 12, 0, 30, 0, time.UTC)
	var waits []time.Duration
	rt.now = func() time.Time { return clock }
	rt.wait = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		clock = clock.Add(d)
		return nil
	}
	return rt, &waits
}

func respWith(status int, header, value string) *http.Response {
	r := resp(status)
	r.Header.Set(header, value)
	return r
}

func TestRateLimit_BelowThresholdNeverWaits(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{respWith(200, weightHeader, "42"), resp(200)}}
	rt, waits := newTestLimiter(f)
	for i := 0; i < 2; i++ {
		if out, err := rt.RoundTrip(reqGet()); err != nil || out.StatusCode != 200 {
			t.Fatalf("want 200, got %v %v", out, err)
		}
	}
	if len(*waits) != 0 {
		t.Fatalf("unexpected waits: %v", *waits)
	}
}

func TestRateLimit_PropagatesError(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{nil}, errs: []error{errors.New("boom")}}
	rt := NewRateLimitTransport(f)
	if _, err := rt.RoundTrip(reqWithBody("")); err == nil {
		t.Fatal("expected error to propagate")
	}
}

// The 429 itself is returned immediately; the next request to that host waits.
func TestRateLimit_429HoldsBackNextRequest(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{respWith(429, "Retry-After", "5"), resp(200), resp(200)}}
	rt, waits := newTestLimiter(f)

	out, err := rt.RoundTrip(reqGet())
	if err != nil || out.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("want the 429 surfaced, got %v %v", out, err)
	}
	if len(*waits) != 0 {
		t.Fatalf("the 429 response was delayed by %v", *waits)
	}
	for i := 0; i < 2; i++ {
		if _, err := rt.RoundTrip(reqGet()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*waits) != 1 || (*waits)[0] != 5*time.Second {
		t.Fatalf("want exactly one 5s wait, got %v", *waits)
	}
}

func TestRateLimit_429ZeroRetryAfterDoesNotBlock(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{respWith(429, "Retry-After", "0"), resp(200)}}
	rt, waits := newTestLimiter(f)
	rt.RoundTrip(reqGet())
	if _, err := rt.RoundTrip(reqGet()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*waits) != 0 {
		t.Fatalf("Retry-After: 0 must not wait, got %v", *waits)
	}
}

func TestRateLimit_ThresholdWaitsForNextMinute(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{respWith(200, weightHeader, "1100"), resp(200)}}
	rt, waits := newTestLimiter(f)
	rt.RoundTrip(reqGet())
	if _, err := rt.RoundTrip(reqGet()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*waits) != 1 || (*waits)[0] != 30*time.Second {
		t.Fatalf("want one 30s wait (until the next minute), got %v", *waits)
	}
}

// An upstream-controlled value must never hold a request for longer than it can
// afford, nor overflow into "no limit at all".
func TestRateLimit_LongBackoffFailsFast(t *testing.T) {
	for _, value := range []string{"3600", "9223372036854775807"} {
		f := &fakeRT{responses: []*http.Response{respWith(418, "Retry-After", value), resp(200)}}
		rt, waits := newTestLimiter(f)
		rt.RoundTrip(reqGet())

		_, err := rt.RoundTrip(reqPost("x"))
		var limited *RateLimitError
		if !errors.As(err, &limited) || limited.RetryAfter > maxRetryAfter {
			t.Errorf("Retry-After %s: want a bounded RateLimitError, got %v", value, err)
		}
		if len(*waits) != 0 || f.calls != 1 {
			t.Errorf("Retry-After %s: waits=%v calls=%d; want no wait and no request", value, *waits, f.calls)
		}
	}
}

// Spot and futures have separate limits: a spot ban must not stop a futures
// position from being closed.
func TestRateLimit_IsPerHost(t *testing.T) {
	f := &fakeRT{responses: []*http.Response{respWith(429, "Retry-After", "3600"), resp(200)}}
	rt, waits := newTestLimiter(f)
	rt.RoundTrip(reqGet()) // api.binance.com

	futures, _ := http.NewRequest(http.MethodPost, "https://fapi.binance.com/fapi/v1/order", nil)
	if out, err := rt.RoundTrip(futures); err != nil || out.StatusCode != 200 || len(*waits) != 0 {
		t.Fatalf("futures request affected by a spot limit: %v %v waits=%v", out, err, *waits)
	}
}

// ─── Chain ───────────────────────────────────────────────────────────────────

func TestChain_OrdersOutermostFirst(t *testing.T) {
	var order []string
	mw := func(tag string) Middleware {
		return func(next http.RoundTripper) http.RoundTripper {
			return rtFunc(func(req *http.Request) (*http.Response, error) {
				order = append(order, tag)
				return next.RoundTrip(req)
			})
		}
	}
	base := rtFunc(func(req *http.Request) (*http.Response, error) {
		order = append(order, "base")
		return resp(200), nil
	})
	rt := Chain(base, mw("A"), mw("B"), mw("C"))
	rt.RoundTrip(reqWithBody(""))

	got := strings.Join(order, ",")
	if got != "A,B,C,base" {
		t.Fatalf("want A,B,C,base got %s", got)
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
