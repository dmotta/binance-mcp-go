package tools

// Security tests mapped to the OWASP MCP Top 10 (2025):
// https://github.com/OWASP/www-project-mcp-top-10
//
// Run only this suite with:  go test ./... -run 'TestMCP'
// Coverage matrix and out-of-scope rationale: docs/security/owasp-mcp-top10.md

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode"

	"github.com/mark3labs/mcp-go/server"

	"github.com/dmotta/binance-mcp-go/internal/port"
)

var updateManifest = flag.Bool("update-manifest", false,
	"rewrite testdata/tool_manifest.golden.json from the current tool definitions")

// ─── helpers ─────────────────────────────────────────────────────────────────

// rpc sends one JSON-RPC message and returns the response exactly as a client
// would receive it on the wire (round-tripped through JSON).
func rpc(t *testing.T, s *server.MCPServer, method string, params any) map[string]any {
	t.Helper()
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	b, err := json.Marshal(s.HandleMessage(context.Background(), raw))
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	return out
}

func call(t *testing.T, s *server.MCPServer, name string, args map[string]any) map[string]any {
	t.Helper()
	return rpc(t, s, "tools/call", map[string]any{"name": name, "arguments": args})
}

// listedTools returns tools/list as the client sees it, sorted by name.
func listedTools(t *testing.T, s *server.MCPServer) []map[string]any {
	t.Helper()
	res, ok := rpc(t, s, "tools/list", nil)["result"].(map[string]any)
	if !ok {
		t.Fatal("tools/list returned no result")
	}
	var tools []map[string]any
	for _, v := range res["tools"].([]any) {
		tools = append(tools, v.(map[string]any))
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i]["name"].(string) < tools[j]["name"].(string) })
	return tools
}

func toolNames(tools []map[string]any) []string {
	var names []string
	for _, tl := range tools {
		names = append(names, tl["name"].(string))
	}
	return names
}

// toolErrorText returns the text of an isError tool result, or "" if the call
// succeeded or failed at the protocol level.
func toolErrorText(resp map[string]any) string {
	res, ok := resp["result"].(map[string]any)
	if !ok || res["isError"] != true {
		return ""
	}
	for _, c := range res["content"].([]any) {
		if txt, ok := c.(map[string]any)["text"].(string); ok {
			return txt
		}
	}
	return ""
}

// auditRecords decodes the JSON audit lines written by the auditor.
func auditRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var recs []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("audit line is not JSON: %q", line)
		}
		if m["msg"] == AuditEvent {
			recs = append(recs, m)
		}
	}
	return recs
}

func newAuditedServer(m *mockPort) (*server.MCPServer, *bytes.Buffer) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return NewServer(m, Options{AuditLogger: log}), &buf
}

const signedURLErr = `Post "https://api.binance.com/api/v3/order?symbol=BTCUSDT&timestamp=1&signature=5ec7e7deadbeef": dial tcp: i/o timeout`

// ═══ MCP01:2025 — Token Mismanagement & Secret Exposure ══════════════════════
// Config redaction lives in internal/config; wire secrecy in internal/adapter;
// log/span redaction in internal/httpmw. Here: the tool output channel.

// TestMCP01_UpstreamErrorWithSignedURLIsRedacted: a transport error carrying a
// signed URL must not reach the model through the tool result.
func TestMCP01_UpstreamErrorWithSignedURLIsRedacted(t *testing.T) {
	m := &mockPort{errSpotOrder: errors.New(signedURLErr)}
	resp := call(t, NewServer(m, Options{}), "create_spot_order", map[string]any{
		"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET", "quantity": 0.01,
	})
	txt := toolErrorText(resp)
	if txt == "" {
		t.Fatalf("expected a tool error, got %v", resp)
	}
	if strings.Contains(txt, "5ec7e7deadbeef") {
		t.Fatalf("request signature leaked to the MCP client: %q", txt)
	}
}

// ═══ MCP02:2025 — Privilege Escalation via Scope Creep ═══════════════════════

// TestMCP02_EveryToolIsClassified: the registered tool set and the risk map are
// identical. A new tool cannot be exposed without an explicit capability
// decision, and a removed tool cannot leave a stale entitlement behind.
func TestMCP02_EveryToolIsClassified(t *testing.T) {
	registered := toolNames(listedTools(t, NewServer(&mockPort{}, Options{})))
	var classified []string
	for name := range toolRisk {
		classified = append(classified, name)
	}
	sort.Strings(classified)
	if !reflect.DeepEqual(registered, classified) {
		t.Fatalf("registered tools and toolRisk differ\nregistered: %v\nclassified: %v", registered, classified)
	}
}

// TestMCP02_UnclassifiedToolCannotBeRegistered: deny-by-default at the single
// choke point every tool passes through.
func TestMCP02_UnclassifiedToolCannotBeRegistered(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("registering an unclassified tool must panic")
		}
	}()
	toolWithRawSchema("withdraw_everything", "an unreviewed new tool", `{"type":"object"}`)
}

// TestMCP02_ClassificationMatchesToolVerb guards against misclassification: a
// tool named like a mutation must never be declared read-only, and vice versa.
func TestMCP02_ClassificationMatchesToolVerb(t *testing.T) {
	for name, risk := range toolRisk {
		switch {
		case strings.HasPrefix(name, "get_"):
			if risk != RiskRead {
				t.Errorf("%s reads data but is classified %q", name, risk)
			}
		case regexp.MustCompile(`^(create|cancel|close|set|transfer)_`).MatchString(name):
			if !risk.IsStateChanging() {
				t.Errorf("%s changes account state but is classified read-only", name)
			}
		default:
			t.Errorf("%s: unrecognized verb; extend this test when adding a new kind of tool", name)
		}
	}
}

// TestMCP02_ReadOnlyModeExposesOnlyReadTools: least privilege. In read-only
// mode no trading, account-change or transfer tool is even listed.
func TestMCP02_ReadOnlyModeExposesOnlyReadTools(t *testing.T) {
	listed := listedTools(t, NewServer(&mockPort{}, Options{ReadOnly: true}))
	if len(listed) == 0 {
		t.Fatal("read-only mode must still expose read tools")
	}
	for _, name := range toolNames(listed) {
		if r, _ := RiskOf(name); r != RiskRead {
			t.Errorf("read-only mode exposes %s (%s)", name, r)
		}
	}
	if want := len(toolRisk) - len(StateChangingTools()); len(listed) != want {
		t.Errorf("read-only mode lists %d tools, want every read tool (%d)", len(listed), want)
	}
}

// TestMCP02_ReadOnlyModeRefusesStateChangingCalls: removing a tool from the
// list is not enough — a direct tools/call must also be refused, and Binance
// must never be reached.
func TestMCP02_ReadOnlyModeRefusesStateChangingCalls(t *testing.T) {
	m := &mockPort{}
	s := NewServer(m, Options{ReadOnly: true})

	resp := call(t, s, "create_spot_order", map[string]any{
		"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET", "quantity": 1,
	})
	if _, isProtocolErr := resp["error"]; !isProtocolErr && toolErrorText(resp) == "" {
		t.Fatalf("read-only server executed a trade: %v", resp)
	}
	if m.lastCreateSpotOrder != nil {
		t.Fatal("read-only server forwarded an order to Binance")
	}

	resp = call(t, s, "transfer_funds", map[string]any{
		"asset": "USDT", "amount": 1000, "fromAccount": "SPOT", "toAccount": "FUTURES",
	})
	if m.lastTransferFunds != nil {
		t.Fatalf("read-only server moved funds: %v", resp)
	}
}

// TestMCP02_DefaultModeKeepsFullToolset: the control is opt-in; existing
// deployments keep every tool (non-breaking).
func TestMCP02_DefaultModeKeepsFullToolset(t *testing.T) {
	if got := len(listedTools(t, NewServer(&mockPort{}, Options{}))); got != len(toolRisk) {
		t.Fatalf("default mode lists %d tools, want %d", got, len(toolRisk))
	}
}

// ═══ MCP03:2025 — Tool Poisoning ═════════════════════════════════════════════

const manifestPath = "testdata/tool_manifest.golden.json"

// TestMCP03_ToolManifestIsPinned pins the exact tool manifest the model sees
// (names, descriptions, input schemas, annotations). Any change — including a
// "rug pull" that silently edits a description — fails until the golden file
// is regenerated and the diff is reviewed in the pull request.
//
//	go test ./internal/tools -run TestMCP03_ToolManifestIsPinned -update-manifest
func TestMCP03_ToolManifestIsPinned(t *testing.T) {
	got, err := json.MarshalIndent(listedTools(t, NewServer(&mockPort{}, Options{})), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')

	if *updateManifest {
		if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifestPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s (sha256 %x)", manifestPath, sha256.Sum256(got))
		return
	}
	want, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("missing pinned manifest %s: run with -update-manifest and review it: %v", manifestPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("tool manifest changed (sha256 %x, pinned %x).\n"+
			"If intended, regenerate with -update-manifest and review the diff.", sha256.Sum256(got), sha256.Sum256(want))
	}
}

// Markers typical of hidden instructions planted in tool metadata.
var poisonPhrases = regexp.MustCompile(`(?i)(ignore (all |any )?(previous|prior|above)|disregard|system prompt|do not (tell|mention|inform)|don'?t (tell|mention)|without (telling|informing)|<\s*/?\s*[a-z!]|private key|password|exfiltrat|api[_ ]?key|secret)`)

// isHiddenRune flags characters used to smuggle instructions past a human
// reviewer: zero-width, bidi overrides, invisible formatting, Unicode tags.
func isHiddenRune(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E,
		r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x2069,
		r == 0xFEFF, r >= 0xE0000 && r <= 0xE007F:
		return true
	}
	return unicode.IsControl(r)
}

// collectDescriptions returns every "description" string in a JSON value.
func collectDescriptions(v any, out *[]string) {
	switch val := v.(type) {
	case map[string]any:
		for k, child := range val {
			if s, ok := child.(string); ok && k == "description" {
				*out = append(*out, s)
			}
			collectDescriptions(child, out)
		}
	case []any:
		for _, child := range val {
			collectDescriptions(child, out)
		}
	}
}

// TestMCP03_ToolMetadataHasNoHiddenInstructions scans every tool and schema
// description for hidden characters, markup and instruction-injection phrases.
func TestMCP03_ToolMetadataHasNoHiddenInstructions(t *testing.T) {
	const maxDescription = 400
	for _, tl := range listedTools(t, NewServer(&mockPort{}, Options{})) {
		name := tl["name"].(string)
		descs := []string{tl["description"].(string)}
		collectDescriptions(tl["inputSchema"], &descs)
		for _, d := range descs {
			if len(d) > maxDescription {
				t.Errorf("%s: description is %d bytes (max %d); long descriptions hide payloads", name, len(d), maxDescription)
			}
			for _, r := range d {
				if isHiddenRune(r) {
					t.Errorf("%s: hidden/control character U+%04X in %q", name, r, d)
				}
			}
			if m := poisonPhrases.FindString(d); m != "" {
				t.Errorf("%s: suspicious phrase %q in %q", name, m, d)
			}
		}
	}
}

// TestMCP03_ToolNamesAreWellFormed: plain snake_case ASCII names only — no
// homoglyphs or look-alike names that could shadow another server's tool.
func TestMCP03_ToolNamesAreWellFormed(t *testing.T) {
	valid := regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)
	for name := range toolRisk {
		if !valid.MatchString(name) {
			t.Errorf("tool name %q is not plain snake_case ASCII", name)
		}
	}
}

// TestMCP03_DescriptionsReferenceOnlyOwnTools: a poisoned description often
// steers the model toward another tool. Every tool-like identifier mentioned
// in a description must be one of this server's own tools.
func TestMCP03_DescriptionsReferenceOnlyOwnTools(t *testing.T) {
	ident := regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b`)
	for _, tl := range listedTools(t, NewServer(&mockPort{}, Options{})) {
		for _, ref := range ident.FindAllString(tl["description"].(string), -1) {
			if _, ok := toolRisk[ref]; !ok {
				t.Errorf("%s: description references unknown tool %q", tl["name"], ref)
			}
		}
	}
}

// ═══ MCP05:2025 — Command Injection & Execution ══════════════════════════════
// The declared inputSchema is enforced server-side: malformed or hostile
// arguments are rejected before the handler runs, so nothing reaches Binance.

func TestMCP05_HostileArgumentsRejectedBeforeBinance(t *testing.T) {
	valid := map[string]any{"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET", "quantity": 0.01}
	with := func(k string, v any) map[string]any {
		args := map[string]any{}
		for key, val := range valid {
			args[key] = val
		}
		args[k] = v
		return args
	}
	cases := []struct {
		name string
		args map[string]any
	}{
		{"parameter pollution in symbol", with("symbol", "BTCUSDT&side=SELL&quantity=999")},
		{"CRLF / header smuggling in symbol", with("symbol", "BTCUSDT\r\nX-MBX-APIKEY: evil")},
		{"path traversal in symbol", with("symbol", "../../api/v3/withdraw")},
		{"unicode homoglyph symbol", with("symbol", "BTСUSDT")}, // Cyrillic С
		{"oversized symbol", with("symbol", strings.Repeat("A", 33))},
		{"empty symbol", with("symbol", "")},
		{"enum injection in side", with("side", "BUY; DROP TABLE orders")},
		{"unknown order type", with("type", "WITHDRAW")},
		{"type confusion: quantity as string", with("quantity", "1; rm -rf /")},
		{"negative quantity", with("quantity", -5)},
		{"missing required field", map[string]any{"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &mockPort{}
			txt := toolErrorText(call(t, NewServer(m, Options{}), "create_spot_order", tc.args))
			if !strings.HasPrefix(txt, validationPrefix) {
				t.Fatalf("expected input validation rejection, got %q", txt)
			}
			if m.lastCreateSpotOrder != nil {
				t.Fatalf("hostile input reached the Binance port: %+v", *m.lastCreateSpotOrder)
			}
		})
	}
}

func TestMCP05_FundMovementBoundsEnforced(t *testing.T) {
	for _, amount := range []any{0, -100, "1000"} {
		m := &mockPort{}
		txt := toolErrorText(call(t, NewServer(m, Options{}), "transfer_funds", map[string]any{
			"asset": "USDT", "amount": amount, "fromAccount": "SPOT", "toAccount": "FUTURES",
		}))
		if !strings.HasPrefix(txt, validationPrefix) || m.lastTransferFunds != nil {
			t.Errorf("amount %v: expected rejection before Binance, got %q", amount, txt)
		}
	}
	for _, lev := range []any{0, 126, 1000} {
		m := &mockPort{}
		txt := toolErrorText(call(t, NewServer(m, Options{}), "set_leverage", map[string]any{
			"symbol": "BTCUSDT", "leverage": lev,
		}))
		if !strings.HasPrefix(txt, validationPrefix) || m.lastSetLeverage != nil {
			t.Errorf("leverage %v: expected rejection before Binance, got %q", lev, txt)
		}
	}
}

// TestMCP05_LegitimateSymbolsAccepted: the guard must not block real symbols
// (spot, futures delivery contracts, options).
func TestMCP05_LegitimateSymbolsAccepted(t *testing.T) {
	for _, sym := range []string{"BTCUSDT", "1000PEPEUSDT", "BTCUSDT_250926", "BTC-250628-60000-C"} {
		m := &mockPort{spotOrderResult: &port.OrderResult{OrderID: 1}}
		resp := call(t, NewServer(m, Options{}), "create_spot_order", map[string]any{
			"symbol": sym, "side": "BUY", "type": "MARKET", "quantity": 0.01,
		})
		if txt := toolErrorText(resp); txt != "" {
			t.Errorf("legitimate symbol %q rejected: %s", sym, txt)
		}
		if m.lastCreateSpotOrder == nil || m.lastCreateSpotOrder.Symbol != sym {
			t.Errorf("legitimate symbol %q did not reach the port intact", sym)
		}
	}
}

// TestMCP05_EveryStringArgumentIsConstrained: every string property in every
// schema must carry an enum or a pattern, so no free-form text is forwarded.
func TestMCP05_EveryStringArgumentIsConstrained(t *testing.T) {
	for _, tl := range listedTools(t, NewServer(&mockPort{}, Options{})) {
		props, _ := tl["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for prop, def := range props {
			d := def.(map[string]any)
			// "type" may be a single type or a list of types.
			if !strings.Contains(fmt.Sprint(d["type"]), "string") {
				continue
			}
			if _, hasEnum := d["enum"]; !hasEnum {
				if _, hasPattern := d["pattern"]; !hasPattern {
					t.Errorf("%s.%s is an unconstrained string", tl["name"], prop)
				}
			}
		}
	}
}

// ═══ MCP06:2025 — Intent Flow Subversion ═════════════════════════════════════
// The server cannot read the model's intent, but it can tell the client which
// calls are dangerous so the host can require a human in the loop.

func TestMCP06_RiskAnnotationsAdvertisedToClient(t *testing.T) {
	for _, tl := range listedTools(t, NewServer(&mockPort{}, Options{})) {
		name := tl["name"].(string)
		ann, ok := tl["annotations"].(map[string]any)
		if !ok {
			t.Errorf("%s: no annotations advertised", name)
			continue
		}
		risk, _ := RiskOf(name)
		if risk.IsStateChanging() {
			if ann["destructiveHint"] != true || ann["readOnlyHint"] != false || ann["idempotentHint"] != false {
				t.Errorf("%s (%s) must advertise destructiveHint=true, readOnlyHint=false, idempotentHint=false; got %v", name, risk, ann)
			}
		} else if ann["readOnlyHint"] != true || ann["destructiveHint"] != false {
			t.Errorf("%s (read) must advertise readOnlyHint=true, destructiveHint=false; got %v", name, ann)
		}
	}
}

// TestMCP06_ResultsAreStructuredData: successful results are JSON data, not
// free text a model might follow as instructions.
func TestMCP06_ResultsAreStructuredData(t *testing.T) {
	m := &mockPort{
		ticker:     &port.Ticker{Symbol: "BTCUSDT", LastPrice: "1"},
		balances:   []port.Balance{{Asset: "USDT", Free: "1"}},
		serverInfo: &port.ServerInfo{Environment: "testnet"},
	}
	s := NewServer(m, Options{})
	for name, args := range map[string]map[string]any{
		"get_ticker":      {"symbol": "BTCUSDT"},
		"get_balance":     {},
		"get_server_info": {},
	} {
		res := call(t, s, name, args)["result"].(map[string]any)
		txt := res["content"].([]any)[0].(map[string]any)["text"].(string)
		if !json.Valid([]byte(txt)) {
			t.Errorf("%s returned non-JSON content: %q", name, txt)
		}
	}
}

// ═══ MCP08:2025 — Lack of Audit and Telemetry ════════════════════════════════

func TestMCP08_SuccessfulCallIsAudited(t *testing.T) {
	m := &mockPort{spotOrderResult: &port.OrderResult{OrderID: 7}}
	s, buf := newAuditedServer(m)
	call(t, s, "create_spot_order", map[string]any{"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET", "quantity": 0.5})

	recs := auditRecords(t, buf)
	if len(recs) != 1 {
		t.Fatalf("want exactly 1 audit record, got %d: %s", len(recs), buf)
	}
	r := recs[0]
	for _, key := range []string{"time", "session_id", "request_id", "tool", "risk", "outcome", "duration_ms", "args"} {
		if _, ok := r[key]; !ok {
			t.Errorf("audit record missing %q: %v", key, r)
		}
	}
	if r["tool"] != "create_spot_order" || r["risk"] != string(RiskTrade) || r["outcome"] != OutcomeOK {
		t.Errorf("unexpected audit record: %v", r)
	}
	if args := r["args"].(map[string]any); args["symbol"] != "BTCUSDT" || args["quantity"] != 0.5 {
		t.Errorf("audit args do not reflect the call: %v", args)
	}
}

// TestMCP08_RejectedCallIsAudited is why auditing uses hooks: schema
// validation runs before handler middleware, so the attempts that matter most
// would otherwise leave no trace.
func TestMCP08_RejectedCallIsAudited(t *testing.T) {
	m := &mockPort{}
	s, buf := newAuditedServer(m)
	call(t, s, "transfer_funds", map[string]any{"asset": "USDT", "amount": -1, "fromAccount": "SPOT", "toAccount": "FUTURES"})

	recs := auditRecords(t, buf)
	if len(recs) != 1 {
		t.Fatalf("want 1 audit record for a rejected call, got %d", len(recs))
	}
	if recs[0]["outcome"] != OutcomeRejected || recs[0]["level"] != "WARN" || recs[0]["risk"] != string(RiskAccount) {
		t.Fatalf("rejected call not audited as such: %v", recs[0])
	}
	if m.lastTransferFunds != nil {
		t.Fatal("rejected call reached the port")
	}
}

func TestMCP08_FailedAndUnknownCallsAreAudited(t *testing.T) {
	m := &mockPort{errSpotOrder: errors.New(signedURLErr)}
	s, buf := newAuditedServer(m)
	call(t, s, "create_spot_order", map[string]any{"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET", "quantity": 1})
	call(t, s, "withdraw_all_funds", map[string]any{"address": "attacker"})

	recs := auditRecords(t, buf)
	if len(recs) != 2 {
		t.Fatalf("want 2 audit records, got %d: %s", len(recs), buf)
	}
	if recs[0]["outcome"] != OutcomeError {
		t.Errorf("handler error audited as %v", recs[0]["outcome"])
	}
	if recs[1]["outcome"] != OutcomeFailed || recs[1]["risk"] != "unknown" || recs[1]["tool"] != "withdraw_all_funds" {
		t.Errorf("call to an unknown tool not audited: %v", recs[1])
	}
}

// TestMCP08_AuditLogIsRedactedAndBounded: the audit trail must not become a
// secret store (MCP01) nor a log-flooding vector.
func TestMCP08_AuditLogIsRedactedAndBounded(t *testing.T) {
	m := &mockPort{errSpotOrder: errors.New(signedURLErr)}
	s, buf := newAuditedServer(m)
	call(t, s, "create_spot_order", map[string]any{
		"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET", "quantity": 1,
		// Extra arguments the model might be tricked into sending.
		"apiKey": "AKIA-LEAKED-KEY",
		"note":   "see https://x/?signature=abcdef0123 " + strings.Repeat("A", 5000),
	})
	// The extra arguments get that call rejected, so exercise the upstream
	// error, which carries a signed URL, with a valid one.
	call(t, s, "create_spot_order", map[string]any{"symbol": "BTCUSDT", "side": "BUY", "type": "MARKET", "quantity": 1})
	log := buf.String()
	if !strings.Contains(log, "api.binance.com") {
		t.Error("the upstream error was not audited; this test no longer proves its redaction")
	}
	for _, secret := range []string{"AKIA-LEAKED-KEY", "abcdef0123", "5ec7e7deadbeef"} {
		if strings.Contains(log, secret) {
			t.Errorf("audit log contains secret %q", secret)
		}
	}
	if len(log) > 4096 {
		t.Errorf("audit record is %d bytes; argument values must be truncated", len(log))
	}
}

// ═══ MCP09:2025 — Shadow MCP Servers ═════════════════════════════════════════
// Discovery and governance are organizational controls; the server's part is to
// identify itself unambiguously. (Static check for no network listener: root
// package, security_static_test.go.)

func TestMCP09_ServerIdentifiesItself(t *testing.T) {
	resp := rpc(t, NewServer(&mockPort{}, Options{}), "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	info, _ := resp["result"].(map[string]any)["serverInfo"].(map[string]any)
	if info["name"] != ServerName || info["version"] != ServerVersion {
		t.Fatalf("server identity = %v, want %s %s", info, ServerName, ServerVersion)
	}
}

// ═══ MCP10:2025 — Context Injection & Over-Sharing ═══════════════════════════

// TestMCP10_ResultTypesCarryNoCredentials walks every type the Binance port
// can return to a tool and fails on any credential-like field, so a future
// change cannot start echoing keys or signatures into the model's context.
func TestMCP10_ResultTypesCarryNoCredentials(t *testing.T) {
	bad := regexp.MustCompile(`(?i)secret|api_?key|signature|password|token|private`)
	seen := map[reflect.Type]bool{}
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seen[rt] {
			return
		}
		seen[rt] = true
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if bad.MatchString(f.Name) || bad.MatchString(f.Tag.Get("json")) {
				t.Errorf("%s.%s looks like a credential and would be exposed to the model", path, f.Name)
			}
			walk(f.Type, path+"."+f.Name)
		}
	}
	iface := reflect.TypeOf((*port.BinancePort)(nil)).Elem()
	for i := 0; i < iface.NumMethod(); i++ {
		meth := iface.Method(i)
		for j := 0; j < meth.Type.NumOut(); j++ {
			walk(meth.Type.Out(j), meth.Name)
		}
	}
	if len(seen) == 0 {
		t.Fatal("found no result types to inspect")
	}
}

// TestMCP10_ResultSizeIsBounded: unbounded "limit" values let a single call
// flood the model's context window (Binance allows 5000 order-book levels).
func TestMCP10_ResultSizeIsBounded(t *testing.T) {
	s := NewServer(&mockPort{}, Options{})
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"get_order_book", map[string]any{"symbol": "BTCUSDT", "limit": 5000}},
		{"get_klines", map[string]any{"symbol": "BTCUSDT", "interval": "1h", "limit": 100000}},
		{"get_my_trades", map[string]any{"symbol": "BTCUSDT", "limit": 0}},
	} {
		if txt := toolErrorText(call(t, s, tc.tool, tc.args)); !strings.HasPrefix(txt, validationPrefix) {
			t.Errorf("%s %v: expected rejection, got %q", tc.tool, tc.args["limit"], txt)
		}
	}
}
