package tools

import (
	"context"

	"github.com/dmotta/binance-mcp-go/internal/port"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerCreateStopLossOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_stop_loss_order", "Create a stop loss order on the SPOT market only — it does NOT protect futures positions. For a futures stop-loss use create_contract_order with type=STOP_MARKET and reduceOnly or closePosition.", `{
		"type":"object",
		"required":["symbol","side","quantity","stopPrice"],
		"properties":{
			"symbol":    {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":      {"type":"string","enum":["BUY","SELL"]},
			"quantity":  {"type":"number","exclusiveMinimum":0},
			"stopPrice": {"type":"number","exclusiveMinimum":0}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.CreateStopLossOrder(ctx, port.StopOrderParams{
			Symbol:    getString(req, "symbol"),
			Side:      getString(req, "side"),
			Quantity:  formatDecimal(getFloat(req, "quantity")),
			StopPrice: formatDecimal(getFloat(req, "stopPrice")),
		})
		if err != nil {
			return resultErr("create_stop_loss_order failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerCreateTakeProfitOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_take_profit_order", "Create a take profit order on the SPOT market only — it does NOT apply to futures positions. For a futures take-profit use create_contract_order with type=TAKE_PROFIT_MARKET and reduceOnly or closePosition.", `{
		"type":"object",
		"required":["symbol","side","quantity","stopPrice"],
		"properties":{
			"symbol":    {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":      {"type":"string","enum":["BUY","SELL"]},
			"quantity":  {"type":"number","exclusiveMinimum":0},
			"stopPrice": {"type":"number","exclusiveMinimum":0}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.CreateTakeProfitOrder(ctx, port.StopOrderParams{
			Symbol:    getString(req, "symbol"),
			Side:      getString(req, "side"),
			Quantity:  formatDecimal(getFloat(req, "quantity")),
			StopPrice: formatDecimal(getFloat(req, "stopPrice")),
		})
		if err != nil {
			return resultErr("create_take_profit_order failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerCreateStopLimitOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_stop_limit_order", "Create a stop limit order (SPOT market only)", `{
		"type":"object",
		"required":["symbol","side","quantity","stopPrice","limitPrice"],
		"properties":{
			"symbol":     {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":       {"type":"string","enum":["BUY","SELL"]},
			"quantity":   {"type":"number","exclusiveMinimum":0},
			"stopPrice":  {"type":"number","exclusiveMinimum":0},
			"limitPrice": {"type":"number","exclusiveMinimum":0}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.CreateStopLimitOrder(ctx, port.StopLimitOrderParams{
			Symbol:     getString(req, "symbol"),
			Side:       getString(req, "side"),
			Quantity:   formatDecimal(getFloat(req, "quantity")),
			StopPrice:  formatDecimal(getFloat(req, "stopPrice")),
			LimitPrice: formatDecimal(getFloat(req, "limitPrice")),
		})
		if err != nil {
			return resultErr("create_stop_limit_order failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerCreateTrailingStopOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_trailing_stop_order", "Create a trailing stop order (SPOT market only). callbackRate is a PERCENTAGE (1.5 = 1.5%), valid range 0.1-20; the server converts it to BIPS (trailingDelta) internally — do NOT pre-convert.", `{
		"type":"object",
		"required":["symbol","side","quantity","callbackRate"],
		"properties":{
			"symbol":       {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":         {"type":"string","enum":["BUY","SELL"]},
			"quantity":     {"type":"number","exclusiveMinimum":0},
			"callbackRate": {"type":"number","minimum":0.1,"maximum":20,"description":"Trailing distance as a percent of price (unit: percent, NOT BIPS). Example: 1.5 means 1.5% (sent to Binance as trailingDelta=150 BIPS). Valid range: 0.1 to 20."}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.CreateTrailingStopOrder(ctx, port.TrailingStopOrderParams{
			Symbol:       getString(req, "symbol"),
			Side:         getString(req, "side"),
			Quantity:     formatDecimal(getFloat(req, "quantity")),
			CallbackRate: getFloat(req, "callbackRate"),
		})
		if err != nil {
			return resultErr("create_trailing_stop_order failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerCreateOCOOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_oco_order", "Create OCO order (SPOT market only)", `{
		"type":"object",
		"required":["symbol","side","quantity","price","stopPrice"],
		"properties":{
			"symbol":         {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":           {"type":"string","enum":["BUY","SELL"]},
			"quantity":       {"type":"number","exclusiveMinimum":0},
			"price":          {"type":"number","exclusiveMinimum":0},
			"stopPrice":      {"type":"number","exclusiveMinimum":0},
			"stopLimitPrice": {"type":"number","exclusiveMinimum":0}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		p := port.OCOOrderParams{
			Symbol:    getString(req, "symbol"),
			Side:      getString(req, "side"),
			Quantity:  formatDecimal(getFloat(req, "quantity")),
			Price:     formatDecimal(getFloat(req, "price")),
			StopPrice: formatDecimal(getFloat(req, "stopPrice")),
		}
		if slp := getFloat(req, "stopLimitPrice"); slp > 0 {
			p.StopLimitPrice = formatDecimal(slp)
		}
		res, err := b.CreateOCOOrder(ctx, p)
		if err != nil {
			return resultErr("create_oco_order failed: %v", err)
		}
		return resultJSON(res)
	})
}
