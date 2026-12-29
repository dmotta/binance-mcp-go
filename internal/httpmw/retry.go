package httpmw

import (
	"errors"
	"net/http"
	"time"

	"github.com/jpillora/backoff"
)

const maxRetryAttempts = 3

type retryTransport struct {
	next http.RoundTripper
}

func NewRetryTransport(next http.RoundTripper) http.RoundTripper {
	return &retryTransport{next: next}
}

// newBackoff returns a fresh backoff per call so concurrent requests never
// share mutable timing state.
func newBackoff() *backoff.Backoff {
	return &backoff.Backoff{
		Min:    200 * time.Millisecond,
		Max:    10 * time.Second,
		Factor: 2,
		Jitter: true,
	}
}

// isIdempotent reports whether an HTTP method is safe to send more than once.
// Only GET and HEAD qualify: they have no side effects, so a retry after a 5xx
// or transport error cannot change account state.
//
// POST/DELETE/PUT/PATCH are NOT retried. go-binance always passes the body as a
// *bytes.Buffer (form-encoded order parameters, or empty), so net/http always
// sets GetBody and a body-rewind heuristic can never tell a trade from a read;
// the HMAC signature itself rides in the query string. More importantly, a 5xx or a
// dropped connection may arrive AFTER Binance has already executed the request;
// replaying it would duplicate an order, cancellation, or fund transfer. This is
// a fail-safe default (NIST SP 800-160 secure-design): when the outcome of a
// state-changing request is unknown, do not repeat it. (OWASP A04:2021.)
func isIdempotent(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead:
		return true
	default:
		return false
	}
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Non-idempotent requests are sent at most once. See isIdempotent.
	if !isIdempotent(req.Method) {
		return t.next.RoundTrip(req)
	}

	b := newBackoff()
	var (
		resp *http.Response
		err  error
	)
	for attempt := 0; attempt < maxRetryAttempts; attempt++ {
		attemptReq := req
		if attempt > 0 && req.GetBody != nil {
			body, gErr := req.GetBody()
			if gErr != nil {
				return resp, err
			}
			clone := req.Clone(req.Context())
			clone.Body = body
			attemptReq = clone
		}

		resp, err = t.next.RoundTrip(attemptReq)
		if err != nil {
			// Retrying a request the rate limiter refused cannot succeed.
			var limited *RateLimitError
			if attempt == maxRetryAttempts-1 || errors.As(err, &limited) {
				return resp, err
			}
			if sleepContext(req.Context(), b.Duration()) != nil {
				return resp, err // out of time: surface the original failure
			}
			continue
		}
		if resp.StatusCode >= 500 && attempt < maxRetryAttempts-1 {
			resp.Body.Close()
			if werr := sleepContext(req.Context(), b.Duration()); werr != nil {
				return nil, werr
			}
			continue
		}
		return resp, nil
	}
	return resp, err
}
