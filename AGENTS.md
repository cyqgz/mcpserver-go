# AGENTS.md

Single-package Go module (`mcp-server`, package `main`) exposing an MCP server over stdio using `github.com/modelcontextprotocol/go-sdk`.

## Commands

- Run tests: `go test ./...`
- Focused test: `go test -run TestOfficialMCPServer -v .`
- Build: `go build .`
- Vet: `go vet ./...`

No CI, linter, formatter, or codegen config exists; `go test` / `go vet` are the only verification steps.

## Architecture & conventions

- `main.go` holds everything: `main` runs `newMCPServer()` on `&mcp.StdioTransport{}`; `newMCPServerWithPriceFetchers` builds the SDK server and registers all MCP features.
- Dependencies are injected in `newMCPServerWithPriceFetchers(fetchBitcoinPrice, fetchStockPrice)`. Keep new external-API dependencies injectable through this seam so tests stay deterministic and network-free. `newMCPServer()` wires the real CoinGecko and Yahoo Finance fetchers.
- Because the server speaks MCP over stdout, send diagnostics with `log.Printf`/`log.Println` (stderr). Never write to stdout outside the SDK transport.
- Registered contracts are asserted by `main_test.go`: tools `stock_price` and `bitcoin_price`, prompt `prompt_test`, resource `http://resource.com/test` (`application/json`). Tool result text prefixes are also checked; update `main_test.go` deliberately if changing output formats.
- Defaults/validation: `bitcoin_price` treats an empty currency as `USD` and only supports USD, EUR, GBP, JPY, AUD, CAD (case-insensitive); `stock_price` rejects an empty symbol.
- `getStockPrice` must keep sending the `User-Agent: mcp-server/1.0` header (Yahoo rejects requests without it) and validate HTTP status, `chart.error`, empty results, zero price, and missing currency.
- Tests use `mcp.NewInMemoryTransports()` and stub fetchers; do not add tests that call the live CoinGecko/Yahoo APIs.
