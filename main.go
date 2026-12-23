package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Content is the request format used by the prompt test.
type Content struct {
	Title       string  `json:"title" jsonschema:"The title to submit"`
	Description *string `json:"description,omitempty" jsonschema:"The description to submit"`
}

// BitcoinPriceArguments is the input schema for the bitcoin_price tool.
type BitcoinPriceArguments struct {
	Currency string `json:"currency" jsonschema:"The currency to get the Bitcoin price in (USD, EUR, GBP, etc)"`
}

// StockPriceArguments is the input schema for the stock_price tool.
type StockPriceArguments struct {
	Symbol string `json:"symbol" jsonschema:"The ticker symbol (for example, AAPL or MSFT)"`
}

// CoinGeckoResponse contains the currency fields returned by the CoinGecko API.
type CoinGeckoResponse struct {
	Bitcoin struct {
		USD float64 `json:"usd"`
		EUR float64 `json:"eur"`
		GBP float64 `json:"gbp"`
		JPY float64 `json:"jpy"`
		AUD float64 `json:"aud"`
		CAD float64 `json:"cad"`
	} `json:"bitcoin"`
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

// main creates the MCP server and runs it over stdin/stdout.
func main() {
	log.Println("Starting MCP Server...")

	server := newMCPServer()

	// Start the server
	log.Println("MCP Server is now running and waiting for requests...")
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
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
	fetchBitcoinPrice func(string) (float64, error),
	fetchStockPrice func(string) (float64, string, error),
) *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "mcp-server", Version: "v1.0.0"},
		nil,
	)

	// Register "stock_price" tool
	mcp.AddTool(server, &mcp.Tool{
		Name:        "stock_price",
		Description: "Get the latest stock price for a ticker symbol",
	}, func(_ context.Context, _ *mcp.CallToolRequest, arguments StockPriceArguments) (*mcp.CallToolResult, any, error) {
		log.Printf("Received request for stock_price tool with symbol: %s", arguments.Symbol)

		symbol := arguments.Symbol
		if symbol == "" {
			return nil, nil, fmt.Errorf("stock symbol is required")
		}

		price, currency, err := fetchStockPrice(symbol)
		if err != nil {
			return nil, nil, fmt.Errorf("error fetching stock price: %w", err)
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: fmt.Sprintf("The current stock price for %s is %.2f %s (as of %s)",
					symbol,
					price,
					currency,
					time.Now().Format(time.RFC1123))},
			},
		}, nil, nil
	})

	// Register "bitcoin_price" tool
	mcp.AddTool(server, &mcp.Tool{
		Name:        "bitcoin_price",
		Description: "Get the latest Bitcoin price in various currencies",
	}, func(_ context.Context, _ *mcp.CallToolRequest, arguments BitcoinPriceArguments) (*mcp.CallToolResult, any, error) {
		log.Printf("Received request for bitcoin_price tool with currency: %s", arguments.Currency)

		// Keep the existing behavior: an omitted currency defaults to USD.
		currency := arguments.Currency
		if currency == "" {
			currency = "USD"
		}

		// The fetcher is injected so production and tests can use different implementations.
		price, err := fetchBitcoinPrice(currency)
		if err != nil {
			return nil, nil, fmt.Errorf("error fetching Bitcoin price: %w", err)
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: fmt.Sprintf("The current Bitcoin price is %.2f %s (as of %s)",
					price,
					currency,
					time.Now().Format(time.RFC1123))},
			},
		}, nil, nil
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

	return server
}

// getBitcoinPrice retrieves the current Bitcoin price from CoinGecko.
func getBitcoinPrice(currency string) (float64, error) {
	// A timeout prevents a slow API response from blocking the MCP server indefinitely.
	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	// CoinGecko returns all supported currencies in one response.
	resp, err := client.Get("https://api.coingecko.com/api/v3/simple/price?ids=bitcoin&vs_currencies=usd,eur,gbp,jpy,aud,cad")
	if err != nil {
		return 0, fmt.Errorf("error making request to CoinGecko API: %w", err)
	}
	defer resp.Body.Close()

	// Read the complete response before decoding it as JSON.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("error reading response body: %w", err)
	}

	// Decode only the fields declared in CoinGeckoResponse.
	var coinGeckoResp CoinGeckoResponse
	err = json.Unmarshal(body, &coinGeckoResp)
	if err != nil {
		return 0, fmt.Errorf("error parsing JSON response: %w", err)
	}

	// Match the requested currency to the corresponding CoinGecko field.
	var price float64
	switch currency {
	case "USD", "usd":
		price = coinGeckoResp.Bitcoin.USD
	case "EUR", "eur":
		price = coinGeckoResp.Bitcoin.EUR
	case "GBP", "gbp":
		price = coinGeckoResp.Bitcoin.GBP
	case "JPY", "jpy":
		price = coinGeckoResp.Bitcoin.JPY
	case "AUD", "aud":
		price = coinGeckoResp.Bitcoin.AUD
	case "CAD", "cad":
		price = coinGeckoResp.Bitcoin.CAD
	default:
		return 0, fmt.Errorf("unsupported currency: %s", currency)
	}

	return price, nil
}

// getStockPrice retrieves the latest regular-market price from Yahoo Finance.
func getStockPrice(symbol string) (float64, string, error) {
	// PathEscape prevents a ticker value from changing the URL structure.
	endpoint := "https://query1.finance.yahoo.com/v8/finance/chart/" +
		url.PathEscape(symbol) + "?interval=1m&range=1d"

	request, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, "", fmt.Errorf("creating Yahoo Finance request: %w", err)
	}
	// Yahoo Finance can reject requests without a descriptive user agent.
	request.Header.Set("User-Agent", "mcp-server/1.0")

	client := &http.Client{Timeout: 10 * time.Second}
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
	if meta.RegularMarketPrice == 0 {
		return 0, "", fmt.Errorf("Yahoo Finance returned no regular market price for symbol %s", symbol)
	}
	if meta.Currency == "" {
		return 0, "", fmt.Errorf("Yahoo Finance returned no currency for symbol %s", symbol)
	}

	return meta.RegularMarketPrice, meta.Currency, nil
}
