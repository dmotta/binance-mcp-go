package redact

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestURL_RedactsSignatureAndKeepsRest(t *testing.T) {
	raw := "https://api.binance.com/api/v3/order?symbol=BTCUSDT&side=BUY&timestamp=123&signature=deadbeefcafe"
	got := URL(raw)

	if strings.Contains(got, "deadbeefcafe") {
		t.Fatalf("signature value leaked: %q", got)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("redacted URL no longer parses: %v", err)
	}
	q := u.Query()
	if q.Get("signature") != placeholder {
		t.Fatalf("signature not redacted, got %q", q.Get("signature"))
	}
	if q.Get("symbol") != "BTCUSDT" || q.Get("side") != "BUY" {
		t.Fatalf("non-sensitive params were altered: %q", got)
	}
}

func TestURL_RedactsApiKey(t *testing.T) {
	got := URL("https://x/y?apiKey=SECRET123&a=b")
	if strings.Contains(got, "SECRET123") {
		t.Fatalf("apiKey leaked: %q", got)
	}
}

func TestURL_NoSensitiveParamsUnchanged(t *testing.T) {
	raw := "https://api.binance.com/api/v3/klines?symbol=BTCUSDT&interval=4h"
	if got := URL(raw); got != raw {
		t.Fatalf("URL without secrets should be unchanged, got %q", got)
	}
}

func TestString_RedactsEmbeddedSignature(t *testing.T) {
	// Shape of an *url.Error surfaced by http.Client on a transport failure.
	msg := `Post "https://api.binance.com/api/v3/order?symbol=BTCUSDT&signature=abc123def": dial tcp: timeout`
	got := String(msg)
	if strings.Contains(got, "abc123def") {
		t.Fatalf("signature leaked in error string: %q", got)
	}
	if !strings.Contains(got, "signature="+placeholder) {
		t.Fatalf("expected redacted marker, got %q", got)
	}
	if !strings.Contains(got, "symbol=BTCUSDT") {
		t.Fatalf("redaction removed non-sensitive context: %q", got)
	}
}

func TestError_NilSafe(t *testing.T) {
	if Error(nil) != "" {
		t.Fatal("Error(nil) must be empty")
	}
	if got := Error(errors.New("signature=xyz failed")); strings.Contains(got, "xyz") {
		t.Fatalf("signature leaked: %q", got)
	}
}

// TestMCP01_RedactsEveryCredentialForm covers the forms a credential travels in
// besides a plain query string.
func TestMCP01_RedactsEveryCredentialForm(t *testing.T) {
	for _, in := range []string{
		`{"apiKey":"LEAK","symbol":"BTCUSDT"}`,
		`{"secretKey" : "LEAK"}`,
		`{\"apiKey\":\"LEAK\"}`,
		`X-MBX-APIKEY: LEAK`,
		`map[X-Mbx-Apikey:[LEAK]]`,
		`BINANCE_API_KEY=LEAK`,
		`BINANCE_SECRET_KEY=LEAK`,
		`redirect=https%3A%2F%2Fx%3Fsignature%3DLEAK`,
	} {
		if got := String(in); strings.Contains(got, "LEAK") {
			t.Errorf("String(%s) = %s", in, got)
		}
	}
	for _, in := range []string{
		"https://x/y?a=1;b=2&api_key=LEAK",
		"https://x/y?a=1;signature=LEAK",
		"https://x/y?a=1&signature=LEAK",
		"https://x/y?a=%zz&signature=LEAK",
	} {
		if got := URL(in); strings.Contains(got, "LEAK") {
			t.Errorf("URL(%s) = %s", in, got)
		}
	}
}

func TestString_KeepsOrdinaryErrorsReadable(t *testing.T) {
	for _, in := range []string{
		"<APIError> code=-2014, msg=API-key format invalid.",
		"<APIError> code=-1022, msg=Signature for this request is not valid.",
		"<APIError> code=-2011, msg=Unknown order sent.",
	} {
		if got := String(in); got != in {
			t.Errorf("String(%q) = %q; nothing here is a credential", in, got)
		}
	}
}
