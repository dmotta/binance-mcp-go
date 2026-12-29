package tools

import (
	"context"

	"github.com/dmotta/binance-mcp-go/internal/port"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerCreateSpotOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_spot_order", "Create spot market or limit orders", `{
		"type":"object",
		"required":["symbol","side","type","quantity"],
		"properties":{
			"symbol":   {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":     {"type":"string","enum":["BUY","SELL"]},
			"type":     {"type":"string","enum":["MARKET","LIMIT","LIMIT_MAKER"]},
			"quantity": {"type":"number","exclusiveMinimum":0},
			"price":    {"type":"number","exclusiveMinimum":0}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		qty := getFloat(req, "quantity")
		p := port.CreateSpotOrderParams{
			Symbol:   getString(req, "symbol"),
			Side:     getString(req, "side"),
			Type:     getString(req, "type"),
			Quantity: formatDecimal(qty),
		}
		if price := getFloat(req, "price"); price > 0 {
			p.Price = formatDecimal(price)
		}
		res, err := b.CreateSpotOrder(ctx, p)
		if err != nil {
			return resultErr("create_spot_order failed: %v", err)
		}
		return resultJSON(res)
	})
}
