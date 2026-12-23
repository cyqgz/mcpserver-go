package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	serverName    = "mcp-server"
	serverVersion = "v1.0.0"
	userAgent     = "mcp-server/1.0"
	httpTimeout   = 10 * time.Second

	yahooFinanceBaseURL = "https://query1.finance.yahoo.com/v8/finance/chart/"

	// MCP Apps UI resource declared by both price tools via _meta.ui.resourceUri.
	priceDashboardURI = "ui://mcp-server/price-dashboard.html"
	mcpAppMIMEType    = "text/html;profile=mcp-app"
)

var (
	// These are the currencies requested from CoinGecko and accepted by bitcoin_price.
	supportedBitcoinCurrencies = []string{"USD", "EUR", "GBP", "JPY", "AUD", "CAD"}
	coinGeckoEndpoint          = "https://api.coingecko.com/api/v3/simple/price?ids=bitcoin&vs_currencies=" +
		strings.ToLower(strings.Join(supportedBitcoinCurrencies, ","))
	// A shared client reuses connections and bounds every API call with a timeout.
	httpClient = &http.Client{Timeout: httpTimeout}
)

// BitcoinPriceArguments is the input schema for the bitcoin_price tool.
type BitcoinPriceArguments struct {
	// omitempty makes the currency optional in the generated JSON schema.
	Currency string `json:"currency,omitempty" jsonschema:"The currency to get the Bitcoin price in (USD, EUR, GBP, etc)"`
}

// StockPriceArguments is the input schema for the stock_price tool.
type StockPriceArguments struct {
	Symbol string `json:"symbol" jsonschema:"The ticker symbol (for example, AAPL or MSFT)"`
}

// StockPriceResult is the structured content returned by the stock_price tool.
type StockPriceResult struct {
	Symbol   string  `json:"symbol" jsonschema:"The ticker symbol"`
	Price    float64 `json:"price" jsonschema:"The latest stock price"`
	Currency string  `json:"currency" jsonschema:"The currency of the price"`
	AsOf     string  `json:"asOf" jsonschema:"The time the price was retrieved"`
}

// BitcoinPriceResult is the structured content returned by the bitcoin_price tool.
type BitcoinPriceResult struct {
	Currency string  `json:"currency" jsonschema:"The currency of the price"`
	Price    float64 `json:"price" jsonschema:"The latest Bitcoin price"`
	AsOf     string  `json:"asOf" jsonschema:"The time the price was retrieved"`
}

// CoinGeckoResponse contains the currency fields returned by the CoinGecko API.
type CoinGeckoResponse struct {
	Bitcoin map[string]float64 `json:"bitcoin"`
}

// YahooFinanceResponse models the fields needed from Yahoo Finance's chart API.
type YahooFinanceResponse struct {
	Chart struct {
		Result []struct {
			Meta struct {
				Currency           string  `json:"currency"`
				RegularMarketPrice float64 `json:"regularMarketPrice"`
			} `json:"meta"`
		} `json:"result"`
		Error *struct {
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}

type bitcoinPriceFetcher func(ctx context.Context, currency string) (float64, error)
type stockPriceFetcher func(ctx context.Context, symbol string) (float64, string, error)

// main creates the MCP server and runs it over stdin/stdout.
func main() {
	log.Println("Starting MCP Server...")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server := newMCPServer()

	log.Println("MCP Server is now running and waiting for requests...")
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("Server error: %v", err)
	}
}

func newMCPServer() *mcp.Server {
	// Production uses the real API fetchers; tests can replace them with stubs.
	return newMCPServerWithPriceFetchers(getBitcoinPrice, getStockPrice)
}

// newMCPServerWithPriceFetchers builds the server with injectable price fetchers.
// Injecting these dependencies keeps MCP tests deterministic and network-free.
func newMCPServerWithPriceFetchers(
	fetchBitcoin bitcoinPriceFetcher,
	fetchStock stockPriceFetcher,
) *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{Name: serverName, Version: serverVersion},
		&mcp.ServerOptions{
			Instructions: "Use stock_price to look up the latest stock price for a ticker symbol " +
				"and bitcoin_price to look up the latest Bitcoin price in USD, EUR, GBP, JPY, AUD, or CAD.",
		},
	)

	// Register "stock_price" tool
	mcp.AddTool(server, &mcp.Tool{
		Name:        "stock_price",
		Description: "Get the latest stock price for a ticker symbol",
		Annotations: &mcp.ToolAnnotations{
			Title:        "Get Stock Price",
			ReadOnlyHint: true,
		},
		Meta: mcp.Meta{
			"ui": map[string]any{
				"resourceUri": priceDashboardURI,
			},
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, arguments StockPriceArguments) (*mcp.CallToolResult, StockPriceResult, error) {
		log.Printf("Received request for stock_price tool with symbol: %s", arguments.Symbol)

		symbol := strings.TrimSpace(arguments.Symbol)
		if symbol == "" {
			return nil, StockPriceResult{}, fmt.Errorf("stock symbol is required")
		}

		price, currency, err := fetchStock(ctx, symbol)
		if err != nil {
			return nil, StockPriceResult{}, fmt.Errorf("error fetching stock price: %w", err)
		}

		asOf := time.Now().Format(time.RFC1123)
		return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: fmt.Sprintf("The current stock price for %s is %.2f %s (as of %s)",
						symbol,
						price,
						currency,
						asOf)},
				},
			}, StockPriceResult{
				Symbol:   symbol,
				Price:    price,
				Currency: currency,
				AsOf:     asOf,
			}, nil
	})

	// Register "bitcoin_price" tool
	mcp.AddTool(server, &mcp.Tool{
		Name:        "bitcoin_price",
		Description: "Get the latest Bitcoin price in various currencies",
		Annotations: &mcp.ToolAnnotations{
			Title:        "Get Bitcoin Price",
			ReadOnlyHint: true,
		},
		Meta: mcp.Meta{
			"ui": map[string]any{
				"resourceUri": priceDashboardURI,
			},
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, arguments BitcoinPriceArguments) (*mcp.CallToolResult, BitcoinPriceResult, error) {
		log.Printf("Received request for bitcoin_price tool with currency: %s", arguments.Currency)

		// An omitted currency defaults to USD; unsupported currencies are rejected.
		currency, err := normalizeBitcoinCurrency(arguments.Currency)
		if err != nil {
			return nil, BitcoinPriceResult{}, err
		}

		price, err := fetchBitcoin(ctx, currency)
		if err != nil {
			return nil, BitcoinPriceResult{}, fmt.Errorf("error fetching Bitcoin price: %w", err)
		}

		asOf := time.Now().Format(time.RFC1123)
		return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: fmt.Sprintf("The current Bitcoin price is %.2f %s (as of %s)",
						price,
						currency,
						asOf)},
				},
			}, BitcoinPriceResult{
				Currency: currency,
				Price:    price,
				AsOf:     asOf,
			}, nil
	})

	// Register a prompt that expands a title into a user-role message.
	server.AddPrompt(&mcp.Prompt{
		Name:        "prompt_test",
		Description: "This is a test prompt",
		Arguments: []*mcp.PromptArgument{
			{Name: "title", Description: "The title to submit", Required: true},
			{Name: "description", Description: "The description to submit"},
		},
	}, func(_ context.Context, request *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		log.Println("Received request for prompt_test")
		return &mcp.GetPromptResult{
			Description: "description",
			Messages: []*mcp.PromptMessage{
				{
					Role:    "user",
					Content: &mcp.TextContent{Text: fmt.Sprintf("Hello, %s!", request.Params.Arguments["title"])},
				},
			},
		}, nil
	})

	// Register a static resource that clients can discover and read by URI.
	server.AddResource(&mcp.Resource{
		URI:         "http://resource.com/test",
		Name:        "resource_test",
		Description: "This is a resource for testing purposes",
		MIMEType:    "application/json",
	}, func(_ context.Context, request *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		log.Printf("Received request for resource: %s", request.Params.URI)
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{
				{
					URI:      request.Params.URI,
					MIMEType: "application/json",
					Text:     "This is a demonstration resource",
				},
			},
		}, nil
	})
	log.Println("Successfully added resource: http://resource.com/test")

	// Register the MCP Apps view referenced by both price tools' _meta.ui.resourceUri.
	server.AddResource(&mcp.Resource{
		URI:         priceDashboardURI,
		Name:        "price_dashboard",
		Description: "Interactive dashboard that displays stock and Bitcoin price results",
		MIMEType:    mcpAppMIMEType,
		Meta: mcp.Meta{
			"ui": map[string]any{
				"prefersBorder": true,
			},
		},
	}, func(_ context.Context, request *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		log.Printf("Received request for resource: %s", request.Params.URI)
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{
				{
					URI:      request.Params.URI,
					MIMEType: mcpAppMIMEType,
					Text:     priceDashboardHTML,
					Meta: mcp.Meta{
						"ui": map[string]any{
							"prefersBorder": true,
						},
					},
				},
			},
		}, nil
	})
	log.Printf("Successfully added MCP App resource: %s", priceDashboardURI)

	return server
}

// normalizeBitcoinCurrency trims and upper-cases the currency, defaults an empty
// value to USD, and rejects currencies the CoinGecko request does not fetch.
func normalizeBitcoinCurrency(currency string) (string, error) {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		currency = "USD"
	}
	if !slices.Contains(supportedBitcoinCurrencies, currency) {
		return "", fmt.Errorf("unsupported currency: %s (supported: %s)",
			currency, strings.Join(supportedBitcoinCurrencies, ", "))
	}
	return currency, nil
}

// getBitcoinPrice retrieves the current Bitcoin price from CoinGecko.
func getBitcoinPrice(ctx context.Context, currency string) (float64, error) {
	return fetchBitcoinPrice(ctx, httpClient, coinGeckoEndpoint, currency)
}

// fetchBitcoinPrice performs the CoinGecko request against an explicit endpoint so
// tests can point it at a local server.
func fetchBitcoinPrice(ctx context.Context, client *http.Client, endpoint, currency string) (float64, error) {
	currency, err := normalizeBitcoinCurrency(currency)
	if err != nil {
		return 0, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, fmt.Errorf("creating CoinGecko request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", userAgent)

	// CoinGecko returns all supported currencies in one response.
	resp, err := client.Do(request)
	if err != nil {
		return 0, fmt.Errorf("error making request to CoinGecko API: %w", err)
	}
	defer resp.Body.Close()

	// A non-200 response does not contain the price payload expected below.
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("CoinGecko returned HTTP status %s", resp.Status)
	}

	// Read the complete response before decoding it as JSON.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("error reading response body: %w", err)
	}

	var coinGeckoResp CoinGeckoResponse
	if err := json.Unmarshal(body, &coinGeckoResp); err != nil {
		return 0, fmt.Errorf("error parsing JSON response: %w", err)
	}

	price, ok := coinGeckoResp.Bitcoin[strings.ToLower(currency)]
	if !ok || price <= 0 {
		return 0, fmt.Errorf("CoinGecko returned no price for %s", currency)
	}

	return price, nil
}

// getStockPrice retrieves the latest regular-market price from Yahoo Finance.
func getStockPrice(ctx context.Context, symbol string) (float64, string, error) {
	return fetchStockPrice(ctx, httpClient, yahooFinanceBaseURL, symbol)
}

// fetchStockPrice performs the Yahoo Finance request against an explicit base URL
// so tests can point it at a local server.
func fetchStockPrice(ctx context.Context, client *http.Client, baseURL, symbol string) (float64, string, error) {
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return 0, "", fmt.Errorf("stock symbol is required")
	}

	// PathEscape prevents a ticker value from changing the URL structure.
	endpoint := baseURL + url.PathEscape(symbol) + "?interval=1m&range=1d"

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, "", fmt.Errorf("creating Yahoo Finance request: %w", err)
	}
	// Yahoo Finance can reject requests without a descriptive user agent.
	request.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(request)
	if err != nil {
		return 0, "", fmt.Errorf("requesting Yahoo Finance: %w", err)
	}
	defer resp.Body.Close()

	// A non-200 response does not contain the chart payload expected below.
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("Yahoo Finance returned HTTP status %s", resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, "", fmt.Errorf("reading Yahoo Finance response: %w", err)
	}

	var yahooResp YahooFinanceResponse
	if err := json.Unmarshal(body, &yahooResp); err != nil {
		return 0, "", fmt.Errorf("parsing Yahoo Finance response: %w", err)
	}
	// Yahoo Finance reports symbol or request failures inside the JSON response.
	if yahooResp.Chart.Error != nil {
		return 0, "", fmt.Errorf("Yahoo Finance error: %s", yahooResp.Chart.Error.Description)
	}
	// A valid response should contain at least one chart result.
	if len(yahooResp.Chart.Result) == 0 {
		return 0, "", fmt.Errorf("Yahoo Finance returned no chart data for symbol %s", symbol)
	}

	// The result's meta object contains the latest price and its currency.
	meta := yahooResp.Chart.Result[0].Meta
	if meta.RegularMarketPrice <= 0 {
		return 0, "", fmt.Errorf("Yahoo Finance returned no regular market price for symbol %s", symbol)
	}
	if meta.Currency == "" {
		return 0, "", fmt.Errorf("Yahoo Finance returned no currency for symbol %s", symbol)
	}

	return meta.RegularMarketPrice, meta.Currency, nil
}
