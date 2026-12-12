package observability

// OWASP MCP Top 10 (2025) tests for the log/telemetry sink.
// See docs/security/owasp-mcp-top10.md.

import (
	"os"
	"path/filepath"
	"testing"
)

func initAndClose(t *testing.T, path string) {
	t.Helper()
	p, err := Init(t.Context(), path)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := p.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

// TestMCP01_NewLogFileIsOwnerOnly: the log holds the trade audit trail and
// request telemetry; only the owner may read it.
func TestMCP01_NewLogFileIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "binance-mcp.log")
	initAndClose(t, path)
	if got := mode(t, path); got != 0o600 {
		t.Fatalf("new log file mode = %o, want 600", got)
	}
}

// TestMCP01_ExistingLogFilePermissionsTightened: OpenFile's mode only applies
// on creation, so a pre-existing world-readable LOG_FILE must be tightened.
func TestMCP01_ExistingLogFilePermissionsTightened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.log")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { // defeat umask
		t.Fatal(err)
	}
	initAndClose(t, path)
	if got := mode(t, path); got != 0o600 {
		t.Fatalf("pre-existing log file mode = %o after Init, want 600", got)
	}
}
