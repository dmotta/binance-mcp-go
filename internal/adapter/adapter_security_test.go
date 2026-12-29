package adapter

// OWASP MCP Top 10 (2025) wire-level tests: what actually leaves the process.
// These hold even if the tool-layer schema validation were bypassed
// (defense in depth). See docs/security/owasp-mcp-top10.md.

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/dmotta/binance-mcp-go/internal/port"
)

// TestMCP05_ParameterPollutionIsEncodedNotInterpreted: a symbol carrying
// "&side=SELL&quantity=999" must travel as one literal, URL-encoded value. It
// must never add or override a parameter of the signed request.
func TestMCP05_ParameterPollutionIsEncodedNotInterpreted(t *testing.T) {
	a, ct := newWireAdapter(`{"symbol":"BTCUSDT","orderId":1,"status":"NEW"}`)
	hostile := "BTCUSDT&side=SELL&quantity=999"

	if _, err := a.CreateSpotOrder(context.Background(), port.CreateSpotOrderParams{
		Symbol: hostile, Side: "BUY", Type: "MARKET", Quantity: "0.01",
	}); err != nil {
		t.Fatalf("CreateSpotOrder: %v", err)
	}

	req, params := ct.lastRequest(t)
	for key, want := range map[string]string{"symbol": hostile, "side": "BUY", "quantity": "0.01"} {
		if got := params[key]; len(got) != 1 || got[0] != want {
			t.Errorf("param %s = %q, want exactly [%q] (injection altered the order)", key, got, want)
		}
	}
	if got := params["signature"]; len(got) != 1 {
		t.Errorf("want exactly one signature, got %q", got)
	}
	if strings.Contains(req.URL.RawQuery, "&side=SELL") {
		t.Errorf("injected parameter appears unencoded in the query: %s", req.URL.RawQuery)
	}
}

// TestMCP01_SecretNeverTransmitted: the API secret is only ever an HMAC key.
// It must not appear in the URL, any header, or the body. The API key goes in
// the X-MBX-APIKEY header only — never in the URL, where proxies log it.
func TestMCP01_SecretNeverTransmitted(t *testing.T) {
	a, ct := newWireAdapter(`{"symbol":"BTCUSDT","orderId":1,"status":"NEW"}`)
	if _, err := a.CreateSpotOrder(context.Background(), port.CreateSpotOrderParams{
		Symbol: "BTCUSDT", Side: "BUY", Type: "LIMIT", Quantity: "1", Price: "100",
	}); err != nil {
		t.Fatalf("CreateSpotOrder: %v", err)
	}
	req, _ := ct.lastRequest(t)

	var body string
	if req.GetBody != nil {
		rc, err := req.GetBody()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		body = string(b)
	}
	var headers strings.Builder
	for k, vs := range req.Header {
		headers.WriteString(k + ": " + strings.Join(vs, ",") + "\n")
	}

	for where, s := range map[string]string{"URL": req.URL.String(), "headers": headers.String(), "body": body} {
		if strings.Contains(s, "test-secret") {
			t.Errorf("API secret transmitted in %s", where)
		}
	}
	if strings.Contains(req.URL.String(), "test-key") {
		t.Error("API key transmitted in the URL")
	}
	if req.Header.Get("X-MBX-APIKEY") != "test-key" {
		t.Error("API key not sent in the X-MBX-APIKEY header")
	}
	if req.URL.Scheme != "https" {
		t.Errorf("signed request over %q, want https", req.URL.Scheme)
	}
}
