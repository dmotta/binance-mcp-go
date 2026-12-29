package main

// Static OWASP MCP Top 10 (2025) checks over the module's own source code.
// They fail the build when a change introduces a dangerous capability, instead
// of relying on a reviewer to spot it. See docs/security/owasp-mcp-top10.md.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	binance "github.com/adshao/go-binance/v2"
	"github.com/adshao/go-binance/v2/futures"
	"github.com/adshao/go-binance/v2/options"
)

// productionFiles parses every non-test Go file of this module.
func productionFiles(t *testing.T) map[string]*ast.File {
	t.Helper()
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".claude", "testdata", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files[path] = f
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 10 {
		t.Fatalf("parsed only %d files; the walk is broken", len(files))
	}
	return files
}

// selectors returns every "pkg.Name" / "x.Name" selector name used in f, plus
// composite-literal keys (e.g. InsecureSkipVerify: true).
func identifiersUsed(f *ast.File) map[string]bool {
	used := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			used[x.Sel.Name] = true
		case *ast.KeyValueExpr:
			if id, ok := x.Key.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	return used
}

// ═══ MCP05:2025 — Command Injection & Execution ══════════════════════════════

// TestMCP05_NoCodeExecutionCapabilities: the server must never be able to run
// commands or load code, whatever a (possibly prompt-injected) model asks for.
func TestMCP05_NoCodeExecutionCapabilities(t *testing.T) {
	banned := map[string]string{
		"os/exec":        "spawns processes",
		"plugin":         "loads code at runtime",
		"unsafe":         "bypasses memory safety",
		"net/http/pprof": "exposes debug endpoints",
		"text/template":  "evaluates templates (use only with trusted input)",
	}
	for path, f := range productionFiles(t) {
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if why, bad := banned[p]; bad {
				t.Errorf("%s imports %q, which %s", path, p, why)
			}
		}
	}
}

// ═══ MCP07:2025 — Insufficient Authentication & Authorization ════════════════

// TestMCP07_NoInboundNetworkListener: the server is stdio-only. Its trust
// boundary is the local process that launched it; an unauthenticated network
// listener (SSE / streamable HTTP / raw socket) would expose trading tools to
// anyone who can reach the port.
func TestMCP07_NoInboundNetworkListener(t *testing.T) {
	banned := []string{
		"Listen", "ListenTCP", "ListenUnix", "ListenPacket",
		"ListenAndServe", "ListenAndServeTLS", "Serve", "ServeTLS",
		"NewSSEServer", "ServeSSE", "NewStreamableHTTPServer", "NewHTTPServer",
	}
	for path, f := range productionFiles(t) {
		used := identifiersUsed(f)
		for _, name := range banned {
			if used[name] {
				t.Errorf("%s uses %s: the MCP server must not accept network connections", path, name)
			}
		}
	}
	main, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), "server.ServeStdio(") {
		t.Error("main.go no longer serves over stdio")
	}
}

// TestMCP07_TLSVerificationNeverDisabled: outbound calls carry signed trading
// requests; certificate verification must never be turned off.
func TestMCP07_TLSVerificationNeverDisabled(t *testing.T) {
	for path, f := range productionFiles(t) {
		if identifiersUsed(f)["InsecureSkipVerify"] {
			t.Errorf("%s sets InsecureSkipVerify", path)
		}
	}
}

// TestMCP01_OnlyTheHardenedHTTPClientIsUsed: every request carries the API key,
// so every client must come from httpmw.NewHTTPClient, which refuses redirects.
func TestMCP01_OnlyTheHardenedHTTPClientIsUsed(t *testing.T) {
	for path, f := range productionFiles(t) {
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, _ := sel.X.(*ast.Ident)
			if pkg == nil || pkg.Name != "http" || filepath.ToSlash(path) == "internal/httpmw/client.go" {
				return true
			}
			if sel.Sel.Name == "Client" || sel.Sel.Name == "DefaultClient" {
				t.Errorf("%s uses http.%s; use httpmw.NewHTTPClient", path, sel.Sel.Name)
			}
			return true
		})
	}
	main, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(main)
	if !strings.Contains(src, "httpmw.NewHTTPClient(") {
		t.Error("main.go does not build its client with httpmw.NewHTTPClient")
	}
	for _, c := range []string{"spotClient", "futuresClient", "optsClient"} {
		if !strings.Contains(src, c+".HTTPClient = httpClient") {
			t.Errorf("%s does not use the hardened HTTP client", c)
		}
	}
}

// TestMCP07_AllBinanceEndpointsUseHTTPS checks the endpoints actually selected
// for production and testnet, for every client main.go builds.
func TestMCP07_AllBinanceEndpointsUseHTTPS(t *testing.T) {
	prevSpot, prevFut := binance.UseTestnet, futures.UseTestnet
	t.Cleanup(func() { binance.UseTestnet, futures.UseTestnet = prevSpot, prevFut })

	for _, testnet := range []bool{false, true} {
		binance.UseTestnet, futures.UseTestnet = testnet, testnet
		urls := map[string]string{
			"spot":    binance.NewClient("k", "s").BaseURL,
			"futures": futures.NewClient("k", "s").BaseURL,
			"options": options.NewClient("k", "s").BaseURL,
		}
		for name, u := range urls {
			if !strings.HasPrefix(u, "https://") {
				t.Errorf("testnet=%t %s endpoint %q is not HTTPS", testnet, name, u)
			}
		}
	}
}

// ═══ MCP04:2025 — Software Supply Chain Attacks & Dependency Tampering ═══════
// (CI additionally runs `go mod verify` and govulncheck.)

// TestMCP04_NoDependencyReplacement: a `replace` directive silently swaps a
// dependency's source (e.g. for a fork or a local path), bypassing go.sum
// verification against the public checksum database.
func TestMCP04_NoDependencyReplacement(t *testing.T) {
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(mod), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "replace") {
			t.Errorf("go.mod:%d has a replace directive: %s", i+1, strings.TrimSpace(line))
		}
	}
	sum, err := os.Stat("go.sum")
	if err != nil || sum.Size() == 0 {
		t.Error("go.sum is missing or empty; dependency hashes are not pinned")
	}
}

// TestMCP04_ModulePathMatchesRepository: `go install` and `go get` refuse a
// module whose declared path differs from where it is published, which pushes
// users to unverified ways of getting the binary.
func TestMCP04_ModulePathMatchesRepository(t *testing.T) {
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	const want = "module github.com/dmotta/binance-mcp-go"
	if first, _, _ := strings.Cut(string(mod), "\n"); strings.TrimSpace(first) != want {
		t.Errorf("go.mod declares %q, want %q", first, want)
	}
}

// TestMCP04_ExternalToolsArePinned: tools run in CI must be pinned to a version,
// never @latest, so a compromised release cannot enter the pipeline unreviewed.
func TestMCP04_ExternalToolsArePinned(t *testing.T) {
	entries, err := os.ReadDir(".github/workflows")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(".github/workflows", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if c := strings.Index(line, "#"); c >= 0 {
				line = line[:c] // ignore YAML comments
			}
			if strings.Contains(line, "@latest") {
				t.Errorf("%s:%d runs an unpinned @latest tool", e.Name(), i+1)
			}
		}
	}
}
