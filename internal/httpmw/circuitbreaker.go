package httpmw

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/sony/gobreaker/v2"
)

// circuitBreakerTransport keeps one breaker per endpoint (method, host, path).
// A single shared breaker would let failures of an unrelated read, such as a
// spot ticker, block a risk-reducing request such as closing a futures
// position. The set of endpoints is fixed by the SDK, so the map is bounded.
type circuitBreakerTransport struct {
	next     http.RoundTripper
	mu       sync.Mutex
	breakers map[string]*gobreaker.CircuitBreaker[*http.Response]
}

func NewCircuitBreakerTransport(next http.RoundTripper) http.RoundTripper {
	return &circuitBreakerTransport{
		next:     next,
		breakers: map[string]*gobreaker.CircuitBreaker[*http.Response]{},
	}
}

func (t *circuitBreakerTransport) breaker(req *http.Request) *gobreaker.CircuitBreaker[*http.Response] {
	key := req.Method + " " + req.URL.Host + req.URL.Path
	t.mu.Lock()
	defer t.mu.Unlock()
	cb, ok := t.breakers[key]
	if !ok {
		cb = gobreaker.NewCircuitBreaker[*http.Response](gobreaker.Settings{
			Name:        key,
			MaxRequests: 1,
			Interval:    0,
			ReadyToTrip: func(counts gobreaker.Counts) bool {
				return counts.ConsecutiveFailures >= 5
			},
			// Requests we held back or the caller canceled say nothing about
			// the endpoint's health.
			IsSuccessful: func(err error) bool {
				var limited *RateLimitError
				return err == nil || errors.As(err, &limited) || errors.Is(err, context.Canceled)
			},
		})
		t.breakers[key] = cb
	}
	return cb
}

func (t *circuitBreakerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.breaker(req).Execute(func() (*http.Response, error) {
		r, e := t.next.RoundTrip(req)
		if e != nil {
			return nil, e
		}
		if r.StatusCode >= 500 {
			return r, fmt.Errorf("server error: %d", r.StatusCode)
		}
		return r, nil
	})
	if err != nil && resp != nil {
		// CB tripped on a 5xx: return the response so the caller sees the status
		return resp, nil
	}
	return resp, err
}
