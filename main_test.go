package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOfficialMCPServer(t *testing.T) {
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	var requestedCurrency string
	var requestedSymbol string

	serverSession, err := newMCPServerWithPriceFetchers(
		func(_ context.Context, currency string) (float64, error) {
			requestedCurrency = currency
			return 12345.67, nil
		},
		func(_ context.Context, symbol string) (float64, string, error) {
			requestedSymbol = symbol
			return 234.56, "USD", nil
		},
	).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connecting server: %v", err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(
		&mcp.Implementation{Name: "mcp-server-test", Version: "v1.0.0"},
		nil,
	)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("connecting client: %v", err)
	}
	defer clientSession.Close()

	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("listing tools: %v", err)
	}
	if len(tools.Tools) != 2 {
		t.Fatalf("got %d tools, want 2", len(tools.Tools))
	}

	gotNames := map[string]bool{}
	for _, tool := range tools.Tools {
		gotNames[tool.Name] = true
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %q missing read-only annotation", tool.Name)
		}
		uiMeta, ok := tool.Meta["ui"].(map[string]any)
		if !ok || uiMeta["resourceUri"] != priceDashboardURI {
			t.Errorf("tool %q _meta.ui.resourceUri = %#v, want %q", tool.Name, tool.Meta["ui"], priceDashboardURI)
		}
	}
	for _, name := range []string{"bitcoin_price", "stock_price"} {
		if !gotNames[name] {
			t.Errorf("tool %q was not registered", name)
		}
	}

	t.Run("stock_price", func(t *testing.T) {
		requestedSymbol = ""
		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "stock_price",
			Arguments: map[string]any{
				"symbol": "AAPL",
			},
		})
		if err != nil {
			t.Fatalf("calling stock_price tool: %v", err)
		}
		if result.IsError {
			t.Fatalf("stock_price tool returned an error: %v", result.GetError())
		}
		if requestedSymbol != "AAPL" {
			t.Errorf("got requested symbol %q, want %q", requestedSymbol, "AAPL")
		}
		if len(result.Content) != 1 {
			t.Fatalf("got %d content items, want 1", len(result.Content))
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("got content type %T, want *mcp.TextContent", result.Content[0])
		}
		const prefix = "The current stock price for AAPL is 234.56 USD (as of "
		if !strings.HasPrefix(text.Text, prefix) {
			t.Errorf("got text %q, want prefix %q", text.Text, prefix)
		}
		structured, ok := result.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("got structured content type %T, want map[string]any", result.StructuredContent)
		}
		if structured["symbol"] != "AAPL" || structuredFloat(t, structured["price"]) != 234.56 || structured["currency"] != "USD" {
			t.Errorf("unexpected stock structured content: %#v", structured)
		}
		if asOf, _ := structured["asOf"].(string); asOf == "" {
			t.Errorf("stock structured content missing asOf: %#v", structured)
		}
	})

	t.Run("stock_price requires symbol", func(t *testing.T) {
		requestedSymbol = ""
		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "stock_price",
			Arguments: map[string]any{
				"symbol": "   ",
			},
		})
		if err != nil {
			t.Fatalf("calling stock_price tool: %v", err)
		}
		if !result.IsError {
			t.Fatal("expected an error result for a blank symbol")
		}
		if requestedSymbol != "" {
			t.Errorf("price fetcher was called with %q for a blank symbol", requestedSymbol)
		}
		if text := toolResultText(t, result); !strings.Contains(text, "stock symbol is required") {
			t.Errorf("got error text %q, want stock symbol is required", text)
		}
	})

	t.Run("bitcoin_price", func(t *testing.T) {
		requestedCurrency = ""
		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "bitcoin_price",
			Arguments: map[string]any{
				"currency": "EUR",
			},
		})
		if err != nil {
			t.Fatalf("calling bitcoin_price tool: %v", err)
		}
		if result.IsError {
			t.Fatalf("bitcoin_price tool returned an error: %v", result.GetError())
		}
		if requestedCurrency != "EUR" {
			t.Errorf("got requested currency %q, want %q", requestedCurrency, "EUR")
		}
		if len(result.Content) != 1 {
			t.Fatalf("got %d content items, want 1", len(result.Content))
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("got content type %T, want *mcp.TextContent", result.Content[0])
		}
		const prefix = "The current Bitcoin price is 12345.67 EUR (as of "
		if !strings.HasPrefix(text.Text, prefix) {
			t.Errorf("got text %q, want prefix %q", text.Text, prefix)
		}
		structured, ok := result.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("got structured content type %T, want map[string]any", result.StructuredContent)
		}
		if structuredFloat(t, structured["price"]) != 12345.67 || structured["currency"] != "EUR" {
			t.Errorf("unexpected Bitcoin structured content: %#v", structured)
		}
	})

	t.Run("bitcoin_price defaults to USD", func(t *testing.T) {
		requestedCurrency = ""
		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "bitcoin_price",
		})
		if err != nil {
			t.Fatalf("calling bitcoin_price tool: %v", err)
		}
		if result.IsError {
			t.Fatalf("bitcoin_price tool returned an error: %v", result.GetError())
		}
		if requestedCurrency != "USD" {
			t.Errorf("got requested currency %q, want %q", requestedCurrency, "USD")
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("got content type %T, want *mcp.TextContent", result.Content[0])
		}
		const prefix = "The current Bitcoin price is 12345.67 USD (as of "
		if !strings.HasPrefix(text.Text, prefix) {
			t.Errorf("got text %q, want prefix %q", text.Text, prefix)
		}
		structured, ok := result.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("got structured content type %T, want map[string]any", result.StructuredContent)
		}
		if structured["currency"] != "USD" {
			t.Errorf("got structured currency %v, want USD", structured["currency"])
		}
	})

	t.Run("bitcoin_price rejects unsupported currency", func(t *testing.T) {
		requestedCurrency = ""
		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "bitcoin_price",
			Arguments: map[string]any{
				"currency": "XYZ",
			},
		})
		if err != nil {
			t.Fatalf("calling bitcoin_price tool: %v", err)
		}
		if !result.IsError {
			t.Fatal("expected an error result for an unsupported currency")
		}
		if requestedCurrency != "" {
			t.Errorf("price fetcher was called with %q for an unsupported currency", requestedCurrency)
		}
		if text := toolResultText(t, result); !strings.Contains(text, "unsupported currency: XYZ") {
			t.Errorf("got error text %q, want unsupported currency: XYZ", text)
		}
	})

	t.Run("prompt", func(t *testing.T) {
		prompts, err := clientSession.ListPrompts(ctx, nil)
		if err != nil {
			t.Fatalf("listing prompts: %v", err)
		}
		if len(prompts.Prompts) != 1 {
			t.Fatalf("got %d prompts, want 1", len(prompts.Prompts))
		}
		if prompts.Prompts[0].Name != "prompt_test" {
			t.Errorf("got prompt name %q, want %q", prompts.Prompts[0].Name, "prompt_test")
		}

		result, err := clientSession.GetPrompt(ctx, &mcp.GetPromptParams{
			Name: "prompt_test",
			Arguments: map[string]string{
				"title": "test",
			},
		})
		if err != nil {
			t.Fatalf("getting prompt: %v", err)
		}
		if len(result.Messages) != 1 {
			t.Fatalf("got %d prompt messages, want 1", len(result.Messages))
		}
		if result.Messages[0].Role != "user" {
			t.Errorf("got prompt role %q, want %q", result.Messages[0].Role, "user")
		}
		text, ok := result.Messages[0].Content.(*mcp.TextContent)
		if !ok {
			t.Fatalf("got prompt content type %T, want *mcp.TextContent", result.Messages[0].Content)
		}
		const want = "Hello, test!"
		if text.Text != want {
			t.Errorf("got prompt text %q, want %q", text.Text, want)
		}
	})

	t.Run("resource", func(t *testing.T) {
		resources, err := clientSession.ListResources(ctx, nil)
		if err != nil {
			t.Fatalf("listing resources: %v", err)
		}
		if len(resources.Resources) != 2 {
			t.Fatalf("got %d resources, want 2", len(resources.Resources))
		}
		byURI := map[string]*mcp.Resource{}
		for _, resource := range resources.Resources {
			byURI[resource.URI] = resource
		}

		demo, ok := byURI["http://resource.com/test"]
		if !ok {
			t.Fatal("demo resource http://resource.com/test was not registered")
		}
		if demo.MIMEType != "application/json" {
			t.Errorf("got demo resource MIME type %q, want %q", demo.MIMEType, "application/json")
		}
		dashboard, ok := byURI[priceDashboardURI]
		if !ok {
			t.Fatalf("UI resource %q was not registered", priceDashboardURI)
		}
		if dashboard.MIMEType != mcpAppMIMEType {
			t.Errorf("got dashboard MIME type %q, want %q", dashboard.MIMEType, mcpAppMIMEType)
		}

		result, err := clientSession.ReadResource(ctx, &mcp.ReadResourceParams{
			URI: "http://resource.com/test",
		})
		if err != nil {
			t.Fatalf("reading resource: %v", err)
		}
		if len(result.Contents) != 1 {
			t.Fatalf("got %d resource contents, want 1", len(result.Contents))
		}
		content := result.Contents[0]
		if content.URI != "http://resource.com/test" {
			t.Errorf("got content URI %q, want %q", content.URI, "http://resource.com/test")
		}
		if content.MIMEType != "application/json" {
			t.Errorf("got MIME type %q, want %q", content.MIMEType, "application/json")
		}
		const want = "This is a demonstration resource"
		if content.Text != want {
			t.Errorf("got resource text %q, want %q", content.Text, want)
		}

		dashboardResult, err := clientSession.ReadResource(ctx, &mcp.ReadResourceParams{
			URI: priceDashboardURI,
		})
		if err != nil {
			t.Fatalf("reading dashboard resource: %v", err)
		}
		if len(dashboardResult.Contents) != 1 {
			t.Fatalf("got %d dashboard contents, want 1", len(dashboardResult.Contents))
		}
		dashboardContent := dashboardResult.Contents[0]
		if dashboardContent.URI != priceDashboardURI {
			t.Errorf("got dashboard content URI %q, want %q", dashboardContent.URI, priceDashboardURI)
		}
		if dashboardContent.MIMEType != mcpAppMIMEType {
			t.Errorf("got dashboard content MIME type %q, want %q", dashboardContent.MIMEType, mcpAppMIMEType)
		}
		if !strings.Contains(dashboardContent.Text, "<!DOCTYPE html>") ||
			!strings.Contains(dashboardContent.Text, "ui/initialize") {
			t.Errorf("dashboard content does not look like an MCP App view")
		}
	})
}

func structuredFloat(t *testing.T, value any) float64 {
	t.Helper()
	switch v := value.(type) {
	case float64:
		return v
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			t.Fatalf("converting structured number %v: %v", v, err)
		}
		return f
	default:
		t.Fatalf("got structured number type %T, want float64 or json.Number", value)
		return 0
	}
}

func toolResultText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) != 1 {
		t.Fatalf("got %d content items, want 1", len(result.Content))
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("got content type %T, want *mcp.TextContent", result.Content[0])
	}
	return text.Text
}

func TestFetchBitcoinPrice(t *testing.T) {
	tests := []struct {
		name      string
		currency  string
		status    int
		body      string
		wantPrice float64
		wantErr   string
	}{
		{
			name:      "success",
			currency:  "EUR",
			status:    http.StatusOK,
			body:      `{"bitcoin":{"usd":65000,"eur":60000}}`,
			wantPrice: 60000,
		},
		{
			name:      "normalizes currency",
			currency:  " gbp ",
			status:    http.StatusOK,
			body:      `{"bitcoin":{"gbp":52000}}`,
			wantPrice: 52000,
		},
		{
			name:      "defaults empty currency to USD",
			currency:  "",
			status:    http.StatusOK,
			body:      `{"bitcoin":{"usd":65000}}`,
			wantPrice: 65000,
		},
		{
			name:     "unsupported currency",
			currency: "XYZ",
			status:   http.StatusOK,
			body:     `{"bitcoin":{"xyz":1}}`,
			wantErr:  "unsupported currency: XYZ",
		},
		{
			name:     "missing price",
			currency: "USD",
			status:   http.StatusOK,
			body:     `{"bitcoin":{}}`,
			wantErr:  "returned no price",
		},
		{
			name:     "zero price",
			currency: "USD",
			status:   http.StatusOK,
			body:     `{"bitcoin":{"usd":0}}`,
			wantErr:  "returned no price",
		},
		{
			name:     "http error",
			currency: "USD",
			status:   http.StatusInternalServerError,
			body:     `{}`,
			wantErr:  "HTTP status 500",
		},
		{
			name:     "invalid json",
			currency: "USD",
			status:   http.StatusOK,
			body:     `not-json`,
			wantErr:  "parsing JSON response",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("User-Agent"); got != userAgent {
					t.Errorf("User-Agent = %q, want %q", got, userAgent)
				}
				if got := r.Header.Get("Accept"); got != "application/json" {
					t.Errorf("Accept = %q, want application/json", got)
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()

			price, err := fetchBitcoinPrice(context.Background(), server.Client(), server.URL, tt.currency)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got error %v, want error containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("fetchBitcoinPrice() error = %v", err)
			}
			if price != tt.wantPrice {
				t.Errorf("fetchBitcoinPrice() price = %v, want %v", price, tt.wantPrice)
			}
		})
	}
}

func TestFetchBitcoinPriceContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := fetchBitcoinPrice(ctx, httpClient, "https://example.invalid/", "USD")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}
}

func TestFetchStockPrice(t *testing.T) {
	const (
		successBody = `{"chart":{"result":[{"meta":{"currency":"USD","regularMarketPrice":234.56}}]}}`
		basePath    = "/v8/finance/chart/"
	)
	tests := []struct {
		name         string
		symbol       string
		status       int
		body         string
		wantPath     string
		wantPrice    float64
		wantCurrency string
		wantErr      string
	}{
		{
			name:         "success",
			symbol:       "AAPL",
			status:       http.StatusOK,
			body:         successBody,
			wantPath:     basePath + "AAPL",
			wantPrice:    234.56,
			wantCurrency: "USD",
		},
		{
			name:         "trims symbol and escapes path",
			symbol:       " BRK/B ",
			status:       http.StatusOK,
			body:         successBody,
			wantPath:     basePath + "BRK%2FB",
			wantPrice:    234.56,
			wantCurrency: "USD",
		},
		{
			name:    "empty symbol",
			symbol:  "   ",
			status:  http.StatusOK,
			body:    successBody,
			wantErr: "stock symbol is required",
		},
		{
			name:    "http error",
			symbol:  "AAPL",
			status:  http.StatusInternalServerError,
			body:    `{}`,
			wantErr: "HTTP status 500",
		},
		{
			name:    "invalid json",
			symbol:  "AAPL",
			status:  http.StatusOK,
			body:    `not-json`,
			wantErr: "parsing Yahoo Finance response",
		},
		{
			name:    "chart error",
			symbol:  "AAPL",
			status:  http.StatusOK,
			body:    `{"chart":{"result":[],"error":{"description":"No data found"}}}`,
			wantErr: "No data found",
		},
		{
			name:    "no chart data",
			symbol:  "AAPL",
			status:  http.StatusOK,
			body:    `{"chart":{"result":[]}}`,
			wantErr: "no chart data",
		},
		{
			name:    "zero price",
			symbol:  "AAPL",
			status:  http.StatusOK,
			body:    `{"chart":{"result":[{"meta":{"currency":"USD","regularMarketPrice":0}}]}}`,
			wantErr: "no regular market price",
		},
		{
			name:    "missing currency",
			symbol:  "AAPL",
			status:  http.StatusOK,
			body:    `{"chart":{"result":[{"meta":{"regularMarketPrice":234.56}}]}}`,
			wantErr: "no currency",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("User-Agent"); got != userAgent {
					t.Errorf("User-Agent = %q, want %q", got, userAgent)
				}
				if tt.wantPath != "" && r.URL.EscapedPath() != tt.wantPath {
					t.Errorf("path = %q, want %q", r.URL.EscapedPath(), tt.wantPath)
				}
				if got := r.URL.Query().Get("interval"); got != "1m" {
					t.Errorf("interval = %q, want 1m", got)
				}
				if got := r.URL.Query().Get("range"); got != "1d" {
					t.Errorf("range = %q, want 1d", got)
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()

			price, currency, err := fetchStockPrice(
				context.Background(),
				server.Client(),
				server.URL+basePath,
				tt.symbol,
			)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got error %v, want error containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("fetchStockPrice() error = %v", err)
			}
			if price != tt.wantPrice {
				t.Errorf("fetchStockPrice() price = %v, want %v", price, tt.wantPrice)
			}
			if currency != tt.wantCurrency {
				t.Errorf("fetchStockPrice() currency = %q, want %q", currency, tt.wantCurrency)
			}
		})
	}
}
