package main

import _ "embed"

// priceDashboardHTML is the self-contained MCP Apps view served at priceDashboardURI.
//
//go:embed ui.html
var priceDashboardHTML string
