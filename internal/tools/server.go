package tools

import (
	"log/slog"

	"github.com/mark3labs/mcp-go/server"

	"github.com/dmotta/binance-mcp-go/internal/port"
	"github.com/dmotta/binance-mcp-go/internal/version"
)

// Server identity, reported in the MCP initialize handshake. A single source of
// truth lets operators inventory exactly which server and version is running
// (OWASP MCP09:2025, Shadow MCP Servers).
const (
	ServerName    = "binance-mcp"
	ServerVersion = version.Version
)

// Options configures the hardened MCP server.
type Options struct {
	// AuditLogger receives one structured record per tools/call (MCP08).
	// nil discards audit records.
	AuditLogger *slog.Logger
	// ReadOnly removes every state-changing tool (trading, account changes,
	// transfers), leaving only market and account reads (MCP02 least privilege).
	ReadOnly bool
}

// NewServer builds the MCP server with every security control enabled and all
// tools registered. Both main and the tests construct the server here, so the
// test suite always exercises the production configuration.
func NewServer(b port.BinancePort, opts Options) *server.MCPServer {
	hooks := &server.Hooks{}
	newAuditor(opts.AuditLogger).register(hooks)

	s := server.NewMCPServer(ServerName, ServerVersion,
		// Enforce each tool's declared inputSchema (types, enums, patterns,
		// bounds) on the server: the schema is a contract, not a hint the model
		// may ignore. Violations become tool errors the model can see and
		// correct, and the handler — and therefore Binance — is never reached.
		// OWASP MCP05:2025 (Command Injection & Execution) / MCP03.
		server.WithInputSchemaValidation(),
		// A panicking handler must not take down the server process.
		server.WithRecovery(),
		server.WithHooks(hooks),
	)
	RegisterAll(s, b)

	if opts.ReadOnly {
		s.DeleteTools(StateChangingTools()...)
	}
	return s
}
