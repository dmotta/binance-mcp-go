package tools

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/dmotta/binance-mcp-go/internal/redact"
)

// Audit outcomes recorded for every tools/call.
const (
	OutcomeOK       = "ok"       // handler succeeded
	OutcomeError    = "error"    // handler ran and returned a tool error
	OutcomeRejected = "rejected" // arguments failed input-schema validation; handler never ran
	OutcomeFailed   = "failed"   // protocol-level failure (unknown tool, panic, ...)
)

// AuditEvent is the slog message of every audit record.
const AuditEvent = "mcp.tool_call"

// maxAuditString bounds any single string written to the audit log, so a
// hostile argument cannot flood the log file.
const maxAuditString = 256

// maxAuditArgs bounds how many arguments one record holds, for the same reason.
// No tool declares anywhere near this many.
const maxAuditArgs = 32

// validationPrefix is how mcp-go (v0.54) prefixes input-schema validation
// failures. TestMCP08_RejectedCallIsAudited pins this coupling: if a library
// upgrade changes the message, that test fails instead of rejected calls being
// silently mis-audited as ordinary errors.
const validationPrefix = "input schema validation failed:"

// auditor writes one structured, redacted record per tools/call.
//
// OWASP MCP08:2025 (Lack of Audit and Telemetry): for a server that moves money
// on behalf of a language model, "which tool did the model call, with what
// arguments, and what happened" must be answerable after the fact. Records are
// written through hooks rather than handler middleware because mcp-go runs
// input-schema validation BEFORE middleware: a middleware would never see the
// rejected calls, which are exactly the suspicious ones.
type auditor struct {
	log    *slog.Logger
	starts sync.Map // *mcp.CallToolRequest -> time.Time
}

func newAuditor(log *slog.Logger) *auditor {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &auditor{log: log}
}

// register wires the auditor into a hook set.
func (a *auditor) register(h *server.Hooks) {
	h.AddBeforeCallTool(func(_ context.Context, _ any, req *mcp.CallToolRequest) {
		a.starts.Store(req, time.Now())
	})
	h.AddAfterCallTool(func(ctx context.Context, id any, req *mcp.CallToolRequest, result any) {
		outcome, detail := OutcomeOK, ""
		if res, ok := result.(*mcp.CallToolResult); ok && res.IsError {
			detail = resultText(res)
			outcome = OutcomeError
			if strings.HasPrefix(detail, validationPrefix) {
				outcome = OutcomeRejected
			}
		}
		a.write(ctx, id, req, outcome, detail)
	})
	h.AddOnError(func(ctx context.Context, id any, method mcp.MCPMethod, message any, err error) {
		req, ok := message.(*mcp.CallToolRequest)
		if !ok || method != mcp.MethodToolsCall {
			return
		}
		a.write(ctx, id, req, OutcomeFailed, err.Error())
	})
}

func (a *auditor) write(ctx context.Context, id any, req *mcp.CallToolRequest, outcome, detail string) {
	var durMs int64
	if v, ok := a.starts.LoadAndDelete(req); ok {
		durMs = time.Since(v.(time.Time)).Milliseconds()
	}
	risk, classified := RiskOf(req.Params.Name)
	if !classified {
		risk = "unknown"
	}
	attrs := []slog.Attr{
		slog.String("session_id", sessionID(ctx)),
		slog.String("request_id", auditString(fmt.Sprint(id))),
		slog.String("tool", auditString(req.Params.Name)),
		slog.String("risk", string(risk)),
		slog.String("outcome", outcome),
		slog.Int64("duration_ms", durMs),
		slog.Any("args", auditArgs(req.GetArguments())),
	}
	if detail != "" {
		attrs = append(attrs, slog.String("detail", auditString(detail)))
	}
	level := slog.LevelInfo
	if outcome != OutcomeOK {
		level = slog.LevelWarn
	}
	a.log.LogAttrs(ctx, level, AuditEvent, attrs...)
}

// auditArgs returns a log-safe copy of tool arguments: secret-looking keys are
// masked, string values are redacted and truncated. Argument values are never
// trusted — they come from the model, which may be under prompt injection.
func auditArgs(args map[string]any) map[string]any {
	keys := slices.Sorted(maps.Keys(args))
	out := make(map[string]any, min(len(keys), maxAuditArgs+1))
	if omitted := len(keys) - maxAuditArgs; omitted > 0 {
		keys = keys[:maxAuditArgs]
		out["_omitted_args"] = omitted
	}
	for _, k := range keys {
		v := args[k]
		key := auditString(k)
		if isSecretKey(k) {
			out[key] = "REDACTED"
			continue
		}
		switch val := v.(type) {
		case string:
			out[key] = auditString(val)
		case float64, int, int64, bool, nil:
			out[key] = val
		default:
			// Nested objects/arrays: store a bounded, redacted rendering
			// instead of the raw structure.
			out[key] = auditString(fmt.Sprint(val))
		}
	}
	return out
}

func isSecretKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range []string{"secret", "signature", "apikey", "api_key", "password", "token"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

func sessionID(ctx context.Context) string {
	if s := server.ClientSessionFromContext(ctx); s != nil {
		return s.SessionID()
	}
	return ""
}

func resultText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		switch tc := c.(type) {
		case mcp.TextContent:
			return tc.Text
		case *mcp.TextContent:
			return tc.Text
		}
	}
	return ""
}

// auditString makes an untrusted string safe to log: redacted, then bounded.
// The first cut keeps the cost of redacting a huge string constant. It cannot
// expose anything: a credential cut short is still redacted.
func auditString(s string) string {
	return truncate(redact.String(truncate(s, 16*maxAuditString)), maxAuditString)
}

// truncate bounds s to limit bytes without splitting a UTF-8 rune.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…(truncated)"
}
