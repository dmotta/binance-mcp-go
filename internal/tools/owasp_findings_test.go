package tools

// Regression tests for vulnerabilities found by reviewing the server beyond
// the original OWASP MCP Top 10 suite. Each one failed before its fix.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/dmotta/binance-mcp-go/internal/port"
)

// ═══ MCP05/MCP06 — arguments must mean what the caller wrote ═════════════════

// TestMCP05_UndeclaredArgumentsRejected: a misspelled argument must fail, never
// be ignored. Ignoring reduce_only sends the order without that protection.
func TestMCP05_UndeclaredArgumentsRejected(t *testing.T) {
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"create_contract_order", map[string]any{"symbol": "BTCUSDT", "side": "SELL", "type": "MARKET", "quantity": 1, "reduce_only": true}},
		{"create_spot_order", map[string]any{"symbol": "BTCUSDT", "side": "SELL", "type": "MARKET", "quantity": 1, "stopPrice": 50000}},
		{"cancel_all_orders", map[string]any{"symbol": "BTCUSDT", "Market": "futures"}},
	} {
		m := &mockPort{spotOrderResult: &port.OrderResult{OrderID: 1}}
		txt := toolErrorText(call(t, NewServer(m, Options{}), tc.tool, tc.args))
		if !strings.HasPrefix(txt, validationPrefix) {
			t.Errorf("%s %v: want a validation rejection, got %q", tc.tool, tc.args, txt)
		}
		if m.lastContractOrder != nil || m.lastCreateSpotOrder != nil || m.lastCancelAllOrders != nil {
			t.Errorf("%s: the call reached Binance", tc.tool)
		}
	}
}

// TestMCP05_EveryToolRejectsUndeclaredArguments holds for all tools, current
// and future.
func TestMCP05_EveryToolRejectsUndeclaredArguments(t *testing.T) {
	for _, tl := range listedTools(t, NewServer(&mockPort{}, Options{})) {
		if tl["inputSchema"].(map[string]any)["additionalProperties"] != false {
			t.Errorf("%s accepts undeclared arguments", tl["name"])
		}
	}
}

// TestMCP05_LargeIDsAreNeverRounded: Binance ids have up to 19 digits. As JSON
// numbers they are rounded, and the call would address a different order.
func TestMCP05_LargeIDsAreNeverRounded(t *testing.T) {
	const id = int64(8389765519993908929)
	for _, tool := range []string{"cancel_order", "get_order_status", "cancel_algo_order"} {
		run := func(v any) (string, int64) {
			m := &mockPort{order: &port.Order{}, algoCancelResult: &port.AlgoCancelResult{}}
			args := map[string]any{"symbol": "ETHUSDT", "orderId": v}
			if tool == "cancel_algo_order" {
				args = map[string]any{"algoId": v}
			}
			txt := toolErrorText(call(t, NewServer(m, Options{}), tool, args))
			switch {
			case m.lastCancelOrder != nil:
				return txt, m.lastCancelOrder.OrderID
			case m.lastGetOrderStatus != nil:
				return txt, m.lastGetOrderStatus.OrderID
			}
			return txt, m.lastCancelAlgoID
		}
		if txt, got := run(fmt.Sprint(id)); txt != "" || got != id {
			t.Errorf("%s: string id reached Binance as %d (error %q), want %d", tool, got, txt, id)
		}
		if txt, got := run(12345); txt != "" || got != 12345 {
			t.Errorf("%s: small numeric id broken: %d %q", tool, got, txt)
		}
		for _, bad := range []any{
			json.Number("8389765519993908929"), json.Number("9007199254740993"),
			"9999999999999999999", "0", "-1", "1e5", "12 34", "", 0, 1.5,
		} {
			if txt, got := run(bad); txt == "" || got != 0 {
				t.Errorf("%s: id %v accepted as %d", tool, bad, got)
			}
		}
	}
}

// TestMCP05_NumbersReachBinanceAsPlainDecimals: Binance rejects scientific
// notation, which would leave the user without the stop loss they asked for.
func TestMCP05_NumbersReachBinanceAsPlainDecimals(t *testing.T) {
	for in, want := range map[float64]string{
		0.00001: "0.00001", 0.00000123: "0.00000123", 25000000: "25000000",
		1234567.89: "1234567.89", 0.1: "0.1", 50000: "50000",
	} {
		if got := formatDecimal(in); got != want {
			t.Errorf("formatDecimal(%v) = %s, want %s", in, got, want)
		}
	}
	m := &mockPort{spotOrderResult: &port.OrderResult{}, ocoResult: &port.OCOResult{}, optionOrder: &port.OptionOrder{}}
	s := NewServer(m, Options{})
	const small, big = 0.00001, 25000000
	base := func(extra map[string]any) map[string]any {
		extra["symbol"], extra["side"], extra["quantity"] = "PEPEUSDT", "SELL", big
		return extra
	}
	for tool, args := range map[string]map[string]any{
		"create_spot_order":        base(map[string]any{"type": "LIMIT", "price": small}),
		"create_contract_order":    base(map[string]any{"type": "STOP_MARKET", "stopPrice": small}),
		"create_stop_loss_order":   base(map[string]any{"stopPrice": small}),
		"create_take_profit_order": base(map[string]any{"stopPrice": small}),
		"create_stop_limit_order":  base(map[string]any{"stopPrice": small, "limitPrice": small}),
		"create_oco_order":         base(map[string]any{"price": small, "stopPrice": small, "stopLimitPrice": small}),
		"create_option_order":      base(map[string]any{"price": small}),
		"transfer_funds":           {"asset": "USDT", "amount": 1500000, "fromAccount": "SPOT", "toAccount": "FUTURES"},
	} {
		if txt := toolErrorText(call(t, s, tool, args)); txt != "" {
			t.Errorf("%s: %s", tool, txt)
		}
	}
	sent := fmt.Sprintf("%+v %+v %+v", m.lastCreateSpotOrder, m.lastContractOrder, m.lastTransferFunds)
	if strings.Contains(sent, "e-0") || strings.Contains(sent, "e+0") {
		t.Errorf("scientific notation reached Binance: %s", sent)
	}
}

func TestMCP05_ZeroAmountsRejected(t *testing.T) {
	m := &mockPort{}
	txt := toolErrorText(call(t, NewServer(m, Options{}), "create_spot_order",
		map[string]any{"symbol": "BTCUSDT", "side": "SELL", "type": "MARKET", "quantity": 0}))
	if !strings.HasPrefix(txt, validationPrefix) || m.lastCreateSpotOrder != nil {
		t.Errorf("zero quantity accepted: %q", txt)
	}
}

// TestMCP06_PartialCloseIsReported: if one hedge leg closed and the other did
// not, the model must learn both facts, even when the error is very long.
func TestMCP06_PartialCloseIsReported(t *testing.T) {
	m := &mockPort{
		spotOrderResult:  &port.OrderResult{OrderID: 77, Status: "FILLED"},
		errClosePosition: errors.New("SHORT leg NOT closed: " + strings.Repeat("x", 10000)),
	}
	txt := toolErrorText(call(t, NewServer(m, Options{}), "close_position", map[string]any{"symbol": "BTCUSDT"}))
	if !strings.Contains(txt, "WAS closed: orderId=77") || !strings.Contains(txt, "SHORT leg NOT closed") {
		t.Errorf("partial close not reported: %.300q", txt)
	}
}

// ═══ MCP08 — the audit log cannot be flooded ═════════════════════════════════

func TestMCP08_AuditRecordIsBoundedInEveryField(t *testing.T) {
	s, buf := newAuditedServer(&mockPort{})
	huge := strings.Repeat("A", 1<<20)
	args := map[string]any{"symbol": "!", huge: huge, "x signature=LEAKEDSIG": 1}
	for i := 0; i < 5000; i++ {
		args[fmt.Sprintf("k%d", i)] = 1
	}
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": huge, "method": "tools/call",
		"params": map[string]any{"name": "get_ticker", "arguments": args}})
	if err != nil {
		t.Fatal(err)
	}
	s.HandleMessage(t.Context(), raw)

	recs := auditRecords(t, buf)
	if len(recs) != 1 {
		t.Fatalf("want 1 audit record, got %d", len(recs))
	}
	if buf.Len() > 32<<10 {
		t.Errorf("audit record is %d bytes", buf.Len())
	}
	if omitted := recs[0]["args"].(map[string]any)["_omitted_args"]; omitted != float64(len(args)-maxAuditArgs) {
		t.Errorf("record hides that arguments were omitted: %v", omitted)
	}
}

func TestMCP08_AuditKeysAndNamesAreRedacted(t *testing.T) {
	s, buf := newAuditedServer(&mockPort{})
	call(t, s, "x?signature=LEAK1", map[string]any{"note?token=LEAK2": 1})
	if len(auditRecords(t, buf)) != 1 || strings.Contains(buf.String(), "LEAK") {
		t.Errorf("credential in a tool name or argument key was logged: %s", buf)
	}
}

// ═══ MCP10 — one call cannot flood the model's context ═══════════════════════

func resultTextOf(t *testing.T, resp map[string]any) string {
	t.Helper()
	return resp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
}

func TestMCP10_LargeListIsCutAndSaysSo(t *testing.T) {
	m := &mockPort{orders: make([]port.Order, 20000)}
	txt := resultTextOf(t, call(t, NewServer(m, Options{}), "get_open_orders", map[string]any{}))
	if len(txt) > maxResultBytes {
		t.Errorf("result is %d bytes, max %d", len(txt), maxResultBytes)
	}
	var got struct {
		Truncated       bool
		Total, Returned int
		Items           []port.Order
	}
	if err := json.Unmarshal([]byte(txt), &got); err != nil {
		t.Fatalf("cut result is not valid JSON: %v", err)
	}
	if !got.Truncated || got.Total != 20000 || got.Returned == 0 || got.Returned != len(got.Items) {
		t.Errorf("cut not reported: truncated=%t total=%d returned=%d items=%d", got.Truncated, got.Total, got.Returned, len(got.Items))
	}
}

// The largest result a schema allows must still arrive whole.
func TestMCP10_LargestAllowedKlinesAreNotCut(t *testing.T) {
	k := port.Kline{OpenTime: 1767225600000, Open: "123456.78900000", High: "123456.78900000", Low: "123456.78900000",
		Close: "123456.78900000", Volume: "123456789.12345678", CloseTime: 1767225600000}
	m := &mockPort{}
	for i := 0; i < 1500; i++ {
		m.klines = append(m.klines, k)
	}
	txt := resultTextOf(t, call(t, NewServer(m, Options{}), "get_klines",
		map[string]any{"symbol": "BTCUSDT", "interval": "1h", "limit": 1500}))
	var got []port.Kline
	if err := json.Unmarshal([]byte(txt), &got); err != nil || len(got) != 1500 {
		t.Errorf("got %d klines (err %v), want 1500", len(got), err)
	}
}

func TestMCP10_UpstreamErrorBodyIsBounded(t *testing.T) {
	m := &mockPort{errTicker: errors.New(strings.Repeat("<html>", 100000))}
	txt := toolErrorText(call(t, NewServer(m, Options{}), "get_ticker", map[string]any{"symbol": "BTCUSDT"}))
	if txt == "" || len(txt) > maxErrorBytes+64 {
		t.Errorf("error text is %d bytes, max about %d", len(txt), maxErrorBytes)
	}
}

// getID is the second barrier behind the schema's maximum; check it alone.
func TestMCP05_GetIDRefusesInexactNumbers(t *testing.T) {
	for _, v := range []any{float64(1 << 53), 8389765519993908929.0, 1.5, 0.0, -1.0, nil, true} {
		req := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{"orderId": v}}}
		if id, err := getID(req, "orderId"); err == nil {
			t.Errorf("getID(%v) = %d, want an error", v, id)
		}
	}
	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{"orderId": float64(maxSafeInteger)}}}
	if id, err := getID(req, "orderId"); err != nil || id != maxSafeInteger {
		t.Errorf("getID(2^53-1) = %d, %v", id, err)
	}
}
