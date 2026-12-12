# OWASP MCP Top 10 (2025) — Security Test Coverage

This server is mapped against the [OWASP MCP Top 10](https://github.com/OWASP/www-project-mcp-top-10).
Every test is named `TestMCPxx_*` after the risk it covers, so the whole suite runs with:

```bash
go test -count=1 -run 'TestMCP' -v ./...
```

CI runs it as a dedicated step, plus `go mod verify` and a pinned `govulncheck`.

**Threat model in one line:** a language model — which may be under prompt injection — drives a
local stdio process that holds Binance credentials and can move money. The controls below limit what
that model can make the server do, and make sure that whatever it does is recorded without leaking
credentials.

## Coverage matrix

| Risk | Control in this server | Tests |
|---|---|---|
| **MCP01** Token Mismanagement & Secret Exposure | Credentials only from env; `Config` redacts itself in `%v`/`%+v`/`%#v`/`slog`; signatures redacted from spans, logs, tool errors and the audit trail; log file forced to `0600`; secret used only as an HMAC key | `config` `TestMCP01_ConfigNeverPrintsCredentials` · `observability` `TestMCP01_NewLogFileIsOwnerOnly`, `…ExistingLogFilePermissionsTightened` · `adapter` `TestMCP01_SecretNeverTransmitted` · `tools` `TestMCP01_UpstreamErrorWithSignedURLIsRedacted` |
| **MCP02** Privilege Escalation via Scope Creep | Every tool has an explicit risk class (`read` / `trade` / `account`); registering an unclassified tool panics (deny-by-default); opt-in `BINANCE_READ_ONLY=true` removes every state-changing tool; an invalid flag value refuses to start (fails closed) | `tools` `TestMCP02_*` (6) · `config` `TestMCP02_ReadOnlyFlagParsing`, `…FailsClosed` |
| **MCP03** Tool Poisoning | The exact manifest the model sees (names, descriptions, schemas, annotations) is pinned in `internal/tools/testdata/tool_manifest.golden.json`; descriptions scanned for hidden Unicode, markup and injection phrases; descriptions may only reference this server's own tools | `tools` `TestMCP03_*` (4) |
| **MCP04** Supply Chain & Dependency Tampering | No `replace` directives; `go.sum` pinned; CI runs `go mod verify` and `govulncheck` at a pinned version; no `@latest` in CI | root `TestMCP04_*` (2) + CI |
| **MCP05** Command Injection & Execution | Input schemas enforced **server-side** (`WithInputSchemaValidation`); every string argument is an `enum` or a `pattern`; numeric bounds (no negative quantities, transfers `> 0`, leverage 1–125); no `os/exec`, `plugin`, `unsafe`, `pprof` in the module; parameter pollution is URL-encoded, never interpreted | `tools` `TestMCP05_*` (4) · `adapter` `TestMCP05_ParameterPollutionIsEncodedNotInterpreted` · root `TestMCP05_NoCodeExecutionCapabilities` |
| **MCP06** Intent Flow Subversion | MCP annotations (`destructiveHint`, `readOnlyHint`, `idempotentHint`) let the host require human confirmation for every state-changing tool; results are structured JSON data | `tools` `TestMCP06_*` (2) |
| **MCP07** Insufficient Authentication & Authorization | stdio only — no inbound listener of any kind; TLS verification never disabled; every Binance endpoint (prod and testnet) is HTTPS; missing credentials refuse to start | root `TestMCP07_*` (3) · `config` `TestMCP07_MissingCredentialsFailClosed` |
| **MCP08** Lack of Audit and Telemetry | One structured, redacted, size-bounded record per `tools/call` (`mcp.tool_call`: session, request id, tool, risk, outcome, duration, args) — including calls **rejected by validation** and calls to **unknown tools** | `tools` `TestMCP08_*` (4) |
| **MCP09** Shadow MCP Servers | Single source of truth for server name/version reported at `initialize`; stdio-only (cannot become a network-reachable shadow server) | `tools` `TestMCP09_ServerIdentifiesItself` · root `TestMCP07_NoInboundNetworkListener` |
| **MCP10** Context Injection & Over-Sharing | No credential-like field in any type a tool can return (checked by reflection over `port.BinancePort`); result size bounded (`limit` ≤ 1000, klines ≤ 1500) so one call cannot flood the context window | `tools` `TestMCP10_*` (2) |

### The tests are not vacuous

Each control was disabled or broken in turn (17 mutations, e.g. turning off schema validation,
removing the audit hooks, inserting a zero-width character into a description, adding a
`replace` directive, adding an `APIKey` field to a result type). The suite caught every one of them.

## Not covered here — and why

These parts of the Top 10 are organizational or client-side, or they don't apply to a local stdio
server. They are listed so nobody reads the matrix as more than it claims.

- **Binance API key permissions (the most effective control for MCP01/MCP02):** create the key **without
  withdrawal permission** and with an **IP allowlist**. No code in this server can enforce that; it is
  configured in the Binance account.
- **MCP01** token rotation and short-lived tokens: Binance API keys are long-lived by design. Rotate
  them manually if exposure is suspected.
- **MCP03** cryptographically signed manifests (JWS/COSE): the golden manifest is the in-repo
  equivalent; signing would only matter if manifests were distributed separately.
- **MCP04** SBOM, signed releases, SHA-pinned GitHub Actions, Dependabot: recommended next steps.
- **MCP04** `govulncheck` reports **GO-2026-6911** at module level in `mcp-go` v0.54.1 (SSRF and
  credential leak in the **SSE client** transport). It is not reachable: this server uses only the
  stdio server transport, and `TestMCP07_NoInboundNetworkListener` forbids SSE. The fix requires
  `mcp-go` v1.5+, a major API change tracked separately from this suite.
- **MCP06** intent anchoring and independent guardrail models run in the **host/client**. The server's
  part is the risk annotations and read-only mode.
- **MCP07** client authentication: stdio has none by design. The trust boundary is the host process
  that launches the server. If this server is ever exposed over HTTP, it must adopt MCP authorization
  (OAuth 2.1) first — `TestMCP07_NoInboundNetworkListener` exists to force that decision.
- **MCP08** tamper-evident logs (hash chaining) and SIEM forwarding: not implemented. Records go to the
  local `LOG_FILE` (mode `0600`).
- **MCP09** central MCP registry and network discovery: organizational controls.
- **MCP10** context isolation between sessions: handled by the host. The server keeps no conversation
  state.

## Changing tools safely

Adding or changing a tool now requires three deliberate steps, each enforced by a test:

1. Classify it in `internal/tools/policy.go` (`TestMCP02_EveryToolIsClassified`).
2. Constrain every string argument with an `enum` or `pattern` (`TestMCP05_EveryStringArgumentIsConstrained`).
3. Regenerate the pinned manifest and review the diff in the pull request:

   ```bash
   go test ./internal/tools -run TestMCP03_ToolManifestIsPinned -update-manifest
   ```
