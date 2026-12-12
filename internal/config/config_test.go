package config

// OWASP MCP Top 10 (2025) tests for configuration handling.
// See docs/security/owasp-mcp-top10.md.

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const (
	testKey       = "AKIA-SPOT-KEY-123"
	testSecret    = "sEcReT-spot-456"
	testFutKey    = "AKIA-FUT-KEY-789"
	testFutSecret = "sEcReT-fut-000"
)

func setCreds(t *testing.T) {
	t.Helper()
	t.Setenv("BINANCE_API_KEY", testKey)
	t.Setenv("BINANCE_SECRET_KEY", testSecret)
	t.Setenv("BINANCE_FUTURES_API_KEY", testFutKey)
	t.Setenv("BINANCE_FUTURES_SECRET_KEY", testFutSecret)
	t.Setenv("BINANCE_READ_ONLY", "")
	t.Setenv("LOG_FILE", t.TempDir()+"/test.log")
}

// ═══ MCP01:2025 — Token Mismanagement & Secret Exposure ══════════════════════

// TestMCP01_ConfigNeverPrintsCredentials: a Config passed to any fmt verb or
// structured logger by accident must not leak keys into logs or errors.
func TestMCP01_ConfigNeverPrintsCredentials(t *testing.T) {
	setCreds(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, nil))
	logger.Info("startup", "config", cfg)
	logger.Info("startup", "config", *cfg)

	renderings := map[string]string{
		"%v":       fmt.Sprintf("%v", cfg),
		"%+v":      fmt.Sprintf("%+v", cfg),
		"%#v":      fmt.Sprintf("%#v", cfg),
		"%s":       fmt.Sprintf("%s", cfg),
		"%v value": fmt.Sprintf("%v", *cfg),
		"%#v val":  fmt.Sprintf("%#v", *cfg),
		"Println":  fmt.Sprintln(cfg),
		"error":    fmt.Errorf("bad config: %v", cfg).Error(),
		"slog":     logged.String(),
	}
	for verb, out := range renderings {
		for _, secret := range []string{testKey, testSecret, testFutKey, testFutSecret} {
			if strings.Contains(out, secret) {
				t.Errorf("%s leaks credential %q: %s", verb, secret, out)
			}
		}
	}
	// The redacted form must still be useful for debugging.
	if !strings.Contains(fmt.Sprint(cfg), "Testnet:") {
		t.Errorf("redacted Config lost non-secret fields: %s", cfg)
	}
}

// ═══ MCP02:2025 — Privilege Escalation via Scope Creep ═══════════════════════

func TestMCP02_ReadOnlyFlagParsing(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"", false}, {"true", true}, {"1", true}, {"TRUE", true}, {"false", false}, {"0", false},
	} {
		setCreds(t)
		t.Setenv("BINANCE_READ_ONLY", tc.value)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("BINANCE_READ_ONLY=%q: %v", tc.value, err)
		}
		if cfg.ReadOnly != tc.want {
			t.Errorf("BINANCE_READ_ONLY=%q → ReadOnly=%t, want %t", tc.value, cfg.ReadOnly, tc.want)
		}
	}
}

// TestMCP02_ReadOnlyFlagFailsClosed: a typo in a security flag must stop the
// server, not silently grant full trading access.
func TestMCP02_ReadOnlyFlagFailsClosed(t *testing.T) {
	for _, v := range []string{"yes", "on", "readonly", "tru", " true"} {
		setCreds(t)
		t.Setenv("BINANCE_READ_ONLY", v)
		if cfg, err := Load(); err == nil {
			t.Errorf("BINANCE_READ_ONLY=%q accepted (ReadOnly=%t); must refuse to start", v, cfg.ReadOnly)
		}
	}
}

// ═══ MCP07:2025 — Insufficient Authentication & Authorization ════════════════

// TestMCP07_MissingCredentialsFailClosed: the server refuses to start without
// credentials rather than running in a half-authenticated state.
func TestMCP07_MissingCredentialsFailClosed(t *testing.T) {
	for _, missing := range []string{"BINANCE_API_KEY", "BINANCE_SECRET_KEY"} {
		setCreds(t)
		t.Setenv(missing, "")
		if _, err := Load(); err == nil {
			t.Errorf("Load succeeded with %s unset", missing)
		} else if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), testSecret) {
			t.Errorf("config error leaks a credential: %v", err)
		}
	}
}
