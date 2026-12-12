package tools

import (
	"fmt"
	"sort"

	"github.com/mark3labs/mcp-go/mcp"
)

// Risk classifies what a tool can do to the account. Every registered tool MUST
// have a classification: toolWithRawSchema panics on an unclassified name, so a
// new state-changing tool can never ship silently (deny-by-default).
//
// OWASP MCP02:2025 (Privilege Escalation via Scope Creep) — each tool's
// capability is declared explicitly and reviewed with the tool itself.
type Risk string

const (
	// RiskRead tools only read market or account data. No side effects.
	RiskRead Risk = "read"
	// RiskTrade tools place, modify or cancel orders and positions.
	RiskTrade Risk = "trade"
	// RiskAccount tools change account configuration or move funds.
	RiskAccount Risk = "account"
)

// toolRisk is the authoritative capability map for every tool the server can
// expose. Keep it in sync with RegisterAll; TestMCP02_EveryToolIsClassified
// fails if the two drift.
var toolRisk = map[string]Risk{
	// Market data
	"get_ticker":       RiskRead,
	"get_order_book":   RiskRead,
	"get_klines":       RiskRead,
	"get_funding_rate": RiskRead,
	"get_server_info":  RiskRead,

	// Account / order reads
	"get_open_orders":       RiskRead,
	"get_order_status":      RiskRead,
	"get_my_trades":         RiskRead,
	"get_open_algo_orders":  RiskRead,
	"get_futures_positions": RiskRead,
	"get_positions":         RiskRead,
	"get_balance":           RiskRead,
	"get_futures_balance":   RiskRead,
	"get_option_chain":      RiskRead,
	"get_option_positions":  RiskRead,
	"get_option_info":       RiskRead,

	// Trading — places, modifies or cancels orders / positions
	"create_spot_order":          RiskTrade,
	"create_stop_loss_order":     RiskTrade,
	"create_take_profit_order":   RiskTrade,
	"create_stop_limit_order":    RiskTrade,
	"create_trailing_stop_order": RiskTrade,
	"create_oco_order":           RiskTrade,
	"create_option_order":        RiskTrade,
	"create_contract_order":      RiskTrade,
	"close_position":             RiskTrade,
	"cancel_order":               RiskTrade,
	"cancel_all_orders":          RiskTrade,
	"cancel_algo_order":          RiskTrade,

	// Account configuration and fund movement
	"set_leverage":    RiskAccount,
	"set_margin_mode": RiskAccount,
	"transfer_funds":  RiskAccount,
}

// RiskOf returns the classification of a tool name.
func RiskOf(name string) (Risk, bool) {
	r, ok := toolRisk[name]
	return r, ok
}

// IsStateChanging reports whether a risk class can alter account state.
func (r Risk) IsStateChanging() bool { return r != RiskRead }

// StateChangingTools returns, sorted, every tool that can alter account state.
// These are the tools removed in read-only mode.
func StateChangingTools() []string {
	var names []string
	for name, r := range toolRisk {
		if r.IsStateChanging() {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// annotate sets MCP tool annotations from the tool's risk class so that a
// client can gate risky calls (e.g. require human confirmation before any tool
// with destructiveHint=true). This is the server half of the OWASP MCP Top 10
// "Client-Side Tool Risk Gating" recommended control (MCP02 / MCP06).
//
// It panics on an unclassified tool: registering a tool without declaring what
// it can do is a programming error that must fail at startup, not at runtime.
func annotate(t *mcp.Tool) {
	r, ok := toolRisk[t.Name]
	if !ok {
		panic(fmt.Sprintf("tools: %q has no risk classification in toolRisk (deny-by-default)", t.Name))
	}
	read := r == RiskRead
	t.Annotations = mcp.ToolAnnotation{
		ReadOnlyHint:    mcp.ToBoolPtr(read),
		DestructiveHint: mcp.ToBoolPtr(!read),
		// Conservative: only reads are declared idempotent. Even a cancel is
		// reported as non-idempotent so clients never auto-retry it.
		IdempotentHint: mcp.ToBoolPtr(read),
		// Every tool talks to an external system (Binance).
		OpenWorldHint: mcp.ToBoolPtr(true),
	}
}
