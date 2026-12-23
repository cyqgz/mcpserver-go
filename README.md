# mcpserver-go

A [Model Context Protocol](https://modelcontextprotocol.io/) (MCP) server written in Go. It runs over stdio and exposes tools for fetching the latest stock and Bitcoin prices, plus a demo prompt and resource.

## Features

- **`stock_price`** — arguments: `symbol` (required). Returns the latest regular-market price and currency from Yahoo Finance.
- **`bitcoin_price`** — arguments: `currency` (optional, defaults to `USD`). Returns the latest Bitcoin price from CoinGecko. Supports `USD`, `EUR`, `GBP`, `JPY`, `AUD`, and `CAD` (case-insensitive).
- **MCP App UI** — both price tools return structured content and link to `ui://mcp-server/price-dashboard.html` via `_meta.ui.resourceUri`. MCP Apps-compatible hosts (such as MCP Inspector) render the embedded dashboard from `ui.html`.
- **`prompt_test`** — demo prompt that expands `title` into `Hello, <title>!`.
- **`http://resource.com/test`** — demo resource with MIME type `application/json`.

Both price tools are marked read-only, validate their inputs, and use a 10-second HTTP timeout. Tool results include both a text summary (for text-only clients) and `structuredContent` (`symbol`, `price`, `currency`, `asOf` for stocks; `price`, `currency`, `asOf` for Bitcoin).

## Build and run

Requires Go 1.25 or newer.

```sh
go build -o mcp-server .
./mcp-server
```

The server communicates with an MCP client over stdin/stdout; logs are written to stderr. At runtime, the price tools call the public CoinGecko and Yahoo Finance APIs, so network access is required.

### MCP client configuration

Example configuration for an MCP client such as Claude Desktop:

```json
{
  "mcpServers": {
    "mcpserver-go": {
      "command": "/absolute/path/to/mcp-server"
    }
  }
}
```

## Development

```sh
gofmt -l *.go
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

Tests use in-memory MCP transports and `httptest` servers with stubbed fetchers, so they do not access the network.
