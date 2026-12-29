package httpmw

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestMCP01_RedirectNeverForwardsCredentials: whatever the redirect status, no
// request, and so neither the API key nor the order, reaches the target host.
func TestMCP01_RedirectNeverForwardsCredentials(t *testing.T) {
	reached := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ }))
	defer other.Close()

	for _, status := range []int{301, 302, 303, 307, 308} {
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, status)
		}))
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req, err := http.NewRequest(method, origin.URL+"/order?signature=abc", strings.NewReader("side=BUY"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-MBX-APIKEY", "fake-key")
			// An error, not a 3xx response: the SDK reads status < 400 as success.
			if _, err := NewHTTPClient(5 * time.Second).Do(req); !errors.Is(err, ErrRedirectRefused) {
				t.Errorf("%s %d: want ErrRedirectRefused, got %v", method, status, err)
			}
		}
		origin.Close()
	}
	if reached != 0 {
		t.Fatalf("%d redirected requests reached the other host", reached)
	}
}

// TestClient_BackoffRespectsTimeout runs the real chain against a server that
// asks for an hour of backoff: calls must return promptly.
func TestClient_BackoffRespectsTimeout(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c, start := NewHTTPClient(time.Second), time.Now()
	resp, err := c.Get(srv.URL)
	if err != nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("want the 429 surfaced, got %v %v", resp, err)
	}
	resp.Body.Close()

	var limited *RateLimitError
	if _, err := c.Get(srv.URL); !errors.As(err, &limited) {
		t.Fatalf("want a RateLimitError, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second || calls != 1 {
		t.Fatalf("took %v with %d upstream calls; want a prompt failure and 1 call", elapsed, calls)
	}
}
