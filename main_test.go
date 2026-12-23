package main

import (
	"context"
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
		func(currency string) (float64, error) {
			requestedCurrency = currency
			return 12345.67, nil
		},
		func(symbol string) (float64, string, error) {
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
	}
	for _, name := range []string{"bitcoin_price", "stock_price"} {
		if !gotNames[name] {
			t.Errorf("tool %q was not registered", name)
		}
	}

	t.Run("stock_price", func(t *testing.T) {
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
	})

	t.Run("bitcoin_price", func(t *testing.T) {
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
		if len(resources.Resources) != 1 {
			t.Fatalf("got %d resources, want 1", len(resources.Resources))
		}
		if resources.Resources[0].URI != "http://resource.com/test" {
			t.Errorf("got resource URI %q, want %q", resources.Resources[0].URI, "http://resource.com/test")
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
	})
}
