# AGENTS.md

Single-package Go module (`mcp-server`, package `main`) exposing an MCP server over stdio using `github.com/modelcontextprotocol/go-sdk`.

## Commands

- Format check: `gofmt -l *.go` (expect no output)
- Vet: `go vet ./...`
- Test: `go test ./...`; race: `go test -race ./...`
- Focused test: `go test -run TestOfficialMCPServer -v .`
- Build: `go build ./...`

CI (`.github/workflows/ci.yml`) runs format check, vet, `go test -race ./...`, and build on pushes to `main` and pull requests.

## Architecture & conventions

- `main.go` holds everything. `main` handles SIGINT/SIGTERM and runs `newMCPServer()` on `&mcp.StdioTransport{}`. `newMCPServerWithPriceFetchers(fetchBitcoin, fetchStock)` builds the SDK server and registers all MCP features; fetchers take `context.Context` and receive the request context.
- Price fetchers follow a two-layer pattern: `getBitcoinPrice`/`getStockPrice` call shared `httpClient` (10s timeout) with production URLs; `fetchBitcoinPrice`/`fetchStockPrice` accept an explicit client and endpoint/base URL so `httptest` tests stay deterministic and network-free. Preserve this seam for new external APIs.
- Because the server speaks MCP over stdout, send diagnostics with `log.Printf`/`log.Println` (stderr). Never write to stdout outside the SDK transport.
- `main_test.go` asserts MCP contracts: tools `stock_price` and `bitcoin_price`, read-only tool annotations, prompt `prompt_test`, resource `http://resource.com/test` (`application/json`), and tool result text prefixes. Update tests deliberately if changing these.
- Optional tool inputs need `omitempty` in the `json` tag: `jsonschema-go` marks non-omitempty struct fields as required (this is why `Currency` has `omitempty`). Handlers still validate trimmed/blank input before calling fetchers.
- `bitcoin_price` defaults an empty currency to `USD` and only accepts USD, EUR, GBP, JPY, AUD, CAD (case-insensitive); the CoinGecko request URL is derived from `supportedBitcoinCurrencies`. `stock_price` rejects a blank symbol.
- `fetchStockPrice` must keep sending `User-Agent: mcp-server/1.0` (Yahoo rejects requests without it), escape the symbol path, and validate HTTP status, `chart.error`, empty results, non-positive price, and missing currency. `fetchBitcoinPrice` must validate HTTP status and a present positive price.
- Tests use `mcp.NewInMemoryTransports()` and `httptest` stubs; never add tests that call the live CoinGecko/Yahoo APIs.
