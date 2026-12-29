package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type Config struct {
	APIKey    string
	SecretKey string
	// The futures testnet (testnet.binancefuture.com) issues its own API keys,
	// independent from the spot testnet. These default to APIKey/SecretKey.
	FuturesAPIKey    string
	FuturesSecretKey string
	LogFile          string
	Timeout          time.Duration
	Testnet          bool
	// ReadOnly exposes only read tools; every state-changing tool (orders,
	// leverage, transfers) is removed. Set with BINANCE_READ_ONLY=true.
	ReadOnly bool
}

// redacted is printed in place of any credential.
const redacted = "[REDACTED]"

// String implements fmt.Stringer so that %v, %+v and %s never print
// credentials. A Config accidentally passed to a logger or error message must
// not leak the API secret. OWASP MCP01:2025 (Token Mismanagement & Secret
// Exposure).
func (c Config) String() string {
	return fmt.Sprintf("Config{APIKey:%s SecretKey:%s FuturesAPIKey:%s FuturesSecretKey:%s LogFile:%s Timeout:%s Testnet:%t ReadOnly:%t}",
		redacted, redacted, redacted, redacted, c.LogFile, c.Timeout, c.Testnet, c.ReadOnly)
}

// GoString covers %#v, which bypasses String.
func (c Config) GoString() string { return c.String() }

// LogValue implements slog.LogValuer so structured logging is redacted too.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("api_key", redacted),
		slog.String("secret_key", redacted),
		slog.String("log_file", c.LogFile),
		slog.Duration("timeout", c.Timeout),
		slog.Bool("testnet", c.Testnet),
		slog.Bool("read_only", c.ReadOnly),
	)
}

// Environment returns the human-readable environment name reported by the
// get_server_info tool.
func (c *Config) Environment() string {
	if c.Testnet {
		return "testnet"
	}
	return "production"
}

func Load() (*Config, error) {
	apiKey := os.Getenv("BINANCE_API_KEY")
	secretKey := os.Getenv("BINANCE_SECRET_KEY")

	if apiKey == "" {
		return nil, fmt.Errorf("BINANCE_API_KEY is required")
	}
	if secretKey == "" {
		return nil, fmt.Errorf("BINANCE_SECRET_KEY is required")
	}

	logFile := os.Getenv("LOG_FILE")
	if logFile == "" {
		logFile = defaultLogPath()
	}

	timeoutSecs := 30
	if v := os.Getenv("TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			timeoutSecs = n
		}
	}

	// A typo in either flag must not silently select real money or full
	// trading access.
	testnet, err := strictBool("BINANCE_TESTNET")
	if err != nil {
		return nil, err
	}
	readOnly, err := strictBool("BINANCE_READ_ONLY")
	if err != nil {
		return nil, err
	}

	futAPIKey := os.Getenv("BINANCE_FUTURES_API_KEY")
	if futAPIKey == "" {
		futAPIKey = apiKey
	}
	futSecretKey := os.Getenv("BINANCE_FUTURES_SECRET_KEY")
	if futSecretKey == "" {
		futSecretKey = secretKey
	}

	return &Config{
		APIKey:           apiKey,
		SecretKey:        secretKey,
		FuturesAPIKey:    futAPIKey,
		FuturesSecretKey: futSecretKey,
		LogFile:          logFile,
		Timeout:          time.Duration(timeoutSecs) * time.Second,
		Testnet:          testnet,
		ReadOnly:         readOnly,
	}, nil
}

// strictBool reads a security-relevant boolean flag: unset is false, and an
// unparseable value fails closed (the server refuses to start) rather than
// falling back to a default.
func strictBool(name string) (bool, error) {
	v := os.Getenv(name)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean (true/false), got %q", name, v)
	}
	return b, nil
}

func defaultLogPath() string {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "binance-mcp.log")
	}
	dir := filepath.Join(cacheDir, "binance-mcp")
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "binance-mcp.log")
}
