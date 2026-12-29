package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/dmotta/binance-mcp-go/internal/port"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerCreateContractOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("create_contract_order", "Create a futures/contract order. STOP_MARKET and TAKE_PROFIT_MARKET are placed via the Algo Order API and return an algoId (NOT an orderId): list them with get_open_algo_orders and cancel them with cancel_algo_order, never with cancel_order.", `{
		"type":"object",
		"required":["symbol","side","type"],
		"properties":{
			"symbol":        {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"},
			"side":          {"type":"string","enum":["BUY","SELL"]},
			"type":          {"type":"string","enum":["MARKET","LIMIT","STOP_MARKET","TAKE_PROFIT_MARKET"]},
			"quantity":      {"type":"number","exclusiveMinimum":0,"description":"Required unless closePosition is true"},
			"price":         {"type":"number","exclusiveMinimum":0,"description":"Required for LIMIT orders; not accepted for any other type"},
			"stopPrice":     {"type":"number","exclusiveMinimum":0,"description":"Trigger price; required for STOP_MARKET and TAKE_PROFIT_MARKET, not accepted for any other type"},
			"reduceOnly":    {"type":"boolean","description":"Only reduce an existing position, never open or flip one"},
			"closePosition": {"type":"boolean","description":"Close the entire position when triggered (STOP_MARKET/TAKE_PROFIT_MARKET only); omit quantity and reduceOnly"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		p := port.ContractOrderParams{
			Symbol:        getString(req, "symbol"),
			Side:          getString(req, "side"),
			Type:          getString(req, "type"),
			ReduceOnly:    getBool(req, "reduceOnly"),
			ClosePosition: getBool(req, "closePosition"),
		}
		if qty := getFloat(req, "quantity"); qty > 0 {
			p.Quantity = formatDecimal(qty)
		}
		if price := getFloat(req, "price"); price > 0 {
			p.Price = formatDecimal(price)
		}
		if stopPrice := getFloat(req, "stopPrice"); stopPrice > 0 {
			p.StopPrice = formatDecimal(stopPrice)
		}
		res, err := b.CreateContractOrder(ctx, p)
		if err != nil {
			return resultErr("create_contract_order failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerClosePosition(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("close_position", "Close the entire futures position for a symbol at market. In hedge mode this closes both the LONG and the SHORT leg. Returns one order per closed leg.", `{
		"type":"object",
		"required":["symbol"],
		"properties":{
			"symbol": {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.ClosePosition(ctx, getString(req, "symbol"))
		if err != nil {
			// Some legs may have been closed: say so first, or a retry is blind.
			var closed strings.Builder
			for _, r := range res {
				fmt.Fprintf(&closed, " (one leg WAS closed: orderId=%d status=%s)", r.OrderID, r.Status)
			}
			return resultErr("close_position failed%s: %v", closed.String(), err)
		}
		return resultJSON(res)
	})
}

func registerGetOpenAlgoOrders(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_open_algo_orders", "List open futures conditional (algo) orders — the STOP_MARKET/TAKE_PROFIT_MARKET orders placed by create_contract_order. These do NOT appear in get_open_orders.", `{
		"type":"object",
		"properties":{
			"symbol": {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$","description":"Optional; restrict the result to one symbol"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.GetOpenAlgoOrders(ctx, getString(req, "symbol"))
		if err != nil {
			return resultErr("get_open_algo_orders failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerCancelAlgoOrder(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("cancel_algo_order", "Cancel a futures conditional (algo) order by its algoId — for the STOP_MARKET/TAKE_PROFIT_MARKET orders placed by create_contract_order. Regular orders are canceled with cancel_order instead.", `{
		"type":"object",
		"required":["algoId"],
		"properties":{
			"algoId": {"type":["string","integer"],"pattern":"^[1-9][0-9]{0,18}$","minimum":1,"maximum":9007199254740991,"description":"The algoId returned by create_contract_order or get_open_algo_orders. Pass it as a string: ids can exceed 2^53 and would be rounded as JSON numbers"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		algoID, err := getID(req, "algoId")
		if err != nil {
			return resultErr("cancel_algo_order failed: %v", err)
		}
		res, err := b.CancelAlgoOrder(ctx, algoID)
		if err != nil {
			return resultErr("cancel_algo_order failed: %v", err)
		}
		return resultJSON(res)
	})
}

func registerGetFuturesPositions(s *server.MCPServer, b port.BinancePort) {
	t := toolWithRawSchema("get_futures_positions", "Get open futures positions, optionally filtered by symbol", `{
		"type":"object",
		"properties":{
			"symbol": {"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$","description":"Optional; restrict the result to one symbol"}
		}
	}`)
	s.AddTool(t, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := b.GetFuturesPositions(ctx, getString(req, "symbol"))
		if err != nil {
			return resultErr("get_futures_positions failed: %v", err)
		}
		return resultJSON(res)
	})
}
