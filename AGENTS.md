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

- `main.go` holds the server; `ui.go` embeds `ui.html` (`//go:embed`) as `priceDashboardHTML`. `main` handles SIGINT/SIGTERM and runs `newMCPServer()` on `&mcp.StdioTransport{}`. `newMCPServerWithPriceFetchers(fetchBitcoin, fetchStock)` builds the SDK server and registers all MCP features; fetchers take `context.Context` and receive the request context.
- Price fetchers follow a two-layer pattern: `getBitcoinPrice`/`getStockPrice` call shared `httpClient` (10s timeout) with production URLs; `fetchBitcoinPrice`/`fetchStockPrice` accept an explicit client and endpoint/base URL so `httptest` tests stay deterministic and network-free. Preserve this seam for new external APIs.
- Because the server speaks MCP over stdout, send diagnostics with `log.Printf`/`log.Println` (stderr). Never write to stdout outside the SDK transport.
- `main_test.go` asserts MCP contracts: tools `stock_price` and `bitcoin_price`, read-only annotations, `_meta.ui.resourceUri`, prompt `prompt_test`, resources `http://resource.com/test` (`application/json`) and `ui://mcp-server/price-dashboard.html` (`text/html;profile=mcp-app`), text result prefixes, and structured content. Update tests deliberately if changing these.
- Optional tool inputs need `omitempty` in the `json` tag: `jsonschema-go` marks non-omitempty struct fields as required (this is why `Currency` has `omitempty`). Handlers still validate trimmed/blank input before calling fetchers.
- Both price tools declare `_meta.ui.resourceUri = priceDashboardURI` and return typed output structs that populate `structuredContent` (keep text content as the fallback). The UI is a self-contained MCP App: keep assets inline (no CDN/external origins unless declared in `_meta.ui.csp`), keep the `ui/initialize` → `ui/notifications/initialized` handshake, and send `ui/notifications/size-changed` or hosts may render the iframe at 0 height.
- `bitcoin_price` defaults an empty currency to `USD` and only accepts USD, EUR, GBP, JPY, AUD, CAD (case-insensitive); the CoinGecko request URL is derived from `supportedBitcoinCurrencies`. `stock_price` rejects a blank symbol.
- `fetchStockPrice` must keep sending `User-Agent: mcp-server/1.0` (Yahoo rejects requests without it), escape the symbol path, and validate HTTP status, `chart.error`, empty results, non-positive price, and missing currency. `fetchBitcoinPrice` must validate HTTP status and a present positive price.
- Tests use `mcp.NewInMemoryTransports()` and `httptest` stubs; never add tests that call the live CoinGecko/Yahoo APIs. Client-side `StructuredContent` numbers may arrive as `json.Number`; use the `structuredFloat` helper in tests.
