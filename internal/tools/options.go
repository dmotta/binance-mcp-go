package tools

import (
	"context"

	"github.com/dmotta/binance-mcp-go/internal/port"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerCreateOptionOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_option_order", "Create an options order", `{
		"type":"object",
		"required":["symbol","side","quantity","price"],
		"properties":{
			"symbol":   {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":     {"type":"string","enum":["BUY","SELL"]},
			"quantity": {"type":"number","exclusiveMinimum":0},
			"price":    {"type":"number","exclusiveMinimum":0}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.CreateOptionOrder(ctx, port.OptionOrderParams{
			Symbol:   getString(req, "symbol"),
			Side:     getString(req, "side"),
			Quantity: formatDecimal(getFloat(req, "quantity")),
			Price:    formatDecimal(getFloat(req, "price")),
		})
		if err != nil {
			return resultErr("create_option_order failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerGetOptionChain(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_option_chain", "Get option chain for an underlying asset", `{
		"type":"object",
		"required":["underlying"],
		"properties":{
			"underlying": {"type":"string","pattern":"^[A-Za-z0-9]{1,20}$"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.GetOptionChain(ctx, getString(req, "underlying"))
		if err != nil {
			return resultErr("get_option_chain failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerGetOptionPositions(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_option_positions", "Get all open option positions", `{"type":"object","properties":{}}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.GetOptionPositions(ctx)
		if err != nil {
			return resultErr("get_option_positions failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerGetOptionInfo(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_option_info", "Get details for a specific option symbol", `{
		"type":"object",
		"required":["symbol"],
		"properties":{
			"symbol": {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.GetOptionInfo(ctx, getString(req, "symbol"))
		if err != nil {
			return resultErr("get_option_info failed: %v", err)
		}
		return resultJSON(res)
	})
}
