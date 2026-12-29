package tools

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/dmotta/binance-mcp-go/internal/redact"
)

const (
	// maxResultBytes bounds a tool result, so that one call cannot flood the
	// model's context. It leaves room for the largest result a schema allows
	// (1500 klines). OWASP MCP10:2025.
	maxResultBytes = 512 << 10
	// maxErrorBytes bounds a tool error, which may embed a raw upstream body.
	maxErrorBytes = 2 << 10
)

// partialResult wraps a list that had to be cut to fit maxResultBytes, so the
// model can tell it is not looking at everything.
type partialResult struct {
	Truncated bool   `json:"truncated"`
	Total     int    `json:"total"`
	Returned  int    `json:"returned"`
	Note      string `json:"note"`
	Items     any    `json:"items"`
}

func resultJSON(v any) (*mcp.CallToolResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(b) <= maxResultBytes {
		return mcp.NewToolResultText(string(b)), nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return resultErr("result too large: %d bytes (max %d)", len(b), maxResultBytes)
	}
	for n := rv.Len() / 2; ; n /= 2 {
		b, err = json.MarshalIndent(partialResult{
			Truncated: true,
			Total:     rv.Len(),
			Returned:  n,
			Note:      "Result too large; only the first items are included. Narrow the request, for example by symbol.",
			Items:     rv.Slice(0, n).Interface(),
		}, "", "  ")
		if err != nil {
			return nil, err
		}
		if len(b) <= maxResultBytes || n == 0 {
			return mcp.NewToolResultText(string(b)), nil
		}
	}
}

// resultErr formats a tool error for the MCP client. The message is redacted
// so that a transport-level failure (whose error embeds the full signed request
// URL, including the signature) can never leak sensitive data to the model or
// host consuming the tool result. It is also bounded: the SDK embeds the whole
// upstream body when it is not a Binance JSON error. OWASP A09:2021 / A02:2021.
func resultErr(format string, args ...any) (*mcp.CallToolResult, error) {
	return mcp.NewToolResultError(truncate(redact.String(fmt.Sprintf(format, args...)), maxErrorBytes)), nil
}

func getString(req mcp.CallToolRequest, key string) string {
	return req.GetString(key, "")
}

func getInt(req mcp.CallToolRequest, key string, def int) int {
	args := req.GetArguments()
	v, ok := args[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	}
	return def
}

func getFloat(req mcp.CallToolRequest, key string) float64 {
	args := req.GetArguments()
	v, ok := args[key]
	if !ok {
		return 0
	}
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

func getBool(req mcp.CallToolRequest, key string) bool {
	args := req.GetArguments()
	v, ok := args[key].(bool)
	return ok && v
}

// maxSafeInteger is the largest integer a float64, and therefore a decoded JSON
// number, represents without ambiguity (2^53 - 1).
const maxSafeInteger = 1<<53 - 1

// getID reads an order identifier given as a decimal string or as a JSON
// number. Binance ids use up to 19 digits, more than a JSON number can carry
// exactly, so a large number is refused rather than used: it would address a
// different order.
func getID(req mcp.CallToolRequest, key string) (int64, error) {
	switch v := req.GetArguments()[key].(type) {
	case string:
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return 0, fmt.Errorf("%s must be a positive 64-bit integer, got %q", key, v)
		}
		return id, nil
	case float64:
		if v < 1 || v > maxSafeInteger || v != math.Trunc(v) {
			return 0, fmt.Errorf("%s cannot be read exactly from a JSON number; pass it as a string", key)
		}
		return int64(v), nil
	default:
		return 0, fmt.Errorf("%s is required", key)
	}
}

// formatDecimal renders a number the way Binance accepts it: plain decimal
// digits, never scientific notation (%g gives 1e-05 or 2.5e+07, which Binance
// rejects, leaving the caller without e.g. a stop loss).
func formatDecimal(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}
