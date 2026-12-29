package tools

import (
	"context"

	"github.com/dmotta/binance-mcp-go/internal/port"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerCancelOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("cancel_order", "Cancel a single order (spot or futures)", `{
		"type":"object",
		"required":["symbol","orderId"],
		"properties":{
			"symbol":  {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"orderId": {"type":["string","integer"],"pattern":"^[1-9][0-9]{0,18}$","minimum":1,"maximum":9007199254740991,"description":"Pass it as a string: ids can exceed 2^53 and would be rounded as JSON numbers"},
			"market":  {"type":"string","enum":["spot","futures"],"default":"spot"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		market := getString(req, "market")
		if market == "" {
			market = "spot"
		}
		orderID, err := getID(req, "orderId")
		if err != nil {
			return resultErr("cancel_order failed: %v", err)
		}
		res, err := b.CancelOrder(ctx, port.CancelOrderParams{
			Symbol:  getString(req, "symbol"),
			OrderID: orderID,
			Market:  market,
		})
		if err != nil {
			return resultErr("cancel_order failed (market=%s; if the order was created on the other market, retry with the matching 'market' parameter): %v", market, err)
		}
		return resultJSON(res)
	})
}

func registerGetOpenOrders(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_open_orders", "Get all open orders (spot or futures)", `{
		"type":"object",
		"properties":{
			"symbol": {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"market": {"type":"string","enum":["spot","futures"],"default":"spot"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		market := getString(req, "market")
		if market == "" {
			market = "spot"
		}
		res, err := b.GetOpenOrders(ctx, port.GetOpenOrdersParams{
			Symbol: getString(req, "symbol"),
			Market: market,
		})
		if err != nil {
			return resultErr("get_open_orders failed (market=%s): %v", market, err)
		}
		return resultJSON(res)
	})
}

func registerGetOrderStatus(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_order_status", "Get order status (spot or futures)", `{
		"type":"object",
		"required":["symbol","orderId"],
		"properties":{
			"symbol":  {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"orderId": {"type":["string","integer"],"pattern":"^[1-9][0-9]{0,18}$","minimum":1,"maximum":9007199254740991,"description":"Pass it as a string: ids can exceed 2^53 and would be rounded as JSON numbers"},
			"market":  {"type":"string","enum":["spot","futures"],"default":"spot"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		market := getString(req, "market")
		if market == "" {
			market = "spot"
		}
		orderID, err := getID(req, "orderId")
		if err != nil {
			return resultErr("get_order_status failed: %v", err)
		}
		res, err := b.GetOrderStatus(ctx, port.GetOrderStatusParams{
			Symbol:  getString(req, "symbol"),
			OrderID: orderID,
			Market:  market,
		})
		if err != nil {
			return resultErr("get_order_status failed (market=%s; if the order was created on the other market, retry with the matching 'market' parameter): %v", market, err)
		}
		return resultJSON(res)
	})
}

func registerGetMyTrades(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_my_trades", "Get account trade history (spot or futures)", `{
		"type":"object",
		"required":["symbol"],
		"properties":{
			"symbol": {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"limit":  {"type":"integer","default":100,"minimum":1,"maximum":1000},
			"market": {"type":"string","enum":["spot","futures"],"default":"spot"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		market := getString(req, "market")
		if market == "" {
			market = "spot"
		}
		res, err := b.GetMyTrades(ctx, port.GetMyTradesParams{
			Symbol: getString(req, "symbol"),
			Limit:  getInt(req, "limit", 100),
			Market: market,
		})
		if err != nil {
			return resultErr("get_my_trades failed (market=%s): %v", market, err)
		}
		return resultJSON(res)
	})
}

func registerCancelAllOrders(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("cancel_all_orders", "Cancel all open orders for a symbol (spot or futures)", `{
		"type":"object",
		"required":["symbol"],
		"properties":{
			"symbol": {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"market": {"type":"string","enum":["spot","futures"],"default":"spot"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		market := getString(req, "market")
		if market == "" {
			market = "spot"
		}
		res, err := b.CancelAllOrders(ctx, port.CancelAllOrdersParams{
			Symbol: getString(req, "symbol"),
			Market: market,
		})
		if err != nil {
			return resultErr("cancel_all_orders failed (market=%s): %v", market, err)
		}
		return resultJSON(res)
	})
}
