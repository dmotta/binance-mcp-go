package httpmw

import (
	"errors"
	"net/http"
	"time"
)

// ErrRedirectRefused is returned when an upstream answers with a redirect.
var ErrRedirectRefused = errors.New("redirect refused: requests carry credentials and must not leave the selected host")

// NewHTTPClient builds the client every Binance SDK client must use.
//
// Middleware chain: OTel (outermost) → circuit breaker → retry → rate limit →
// http.DefaultTransport.
//
// Redirects are refused. net/http strips Authorization and Cookie when a
// redirect changes host, but not custom headers, so following one would hand
// X-MBX-APIKEY to the new host, together with the signed URL (in Referer) and,
// on a 307/308, the order itself. The Binance API does not use redirects.
// CheckRedirect returns an error instead of http.ErrUseLastResponse because the
// SDK treats any status below 400 as success. OWASP MCP01:2025.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: Chain(
			http.DefaultTransport,
			NewOtelTransport,
			NewCircuitBreakerTransport,
			NewRetryTransport,
			NewRateLimitTransport,
		),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrRedirectRefused
		},
	}
}
