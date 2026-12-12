package tools

import (
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"
)

// toolWithRawSchema builds a mcp.Tool with a raw JSON input schema and applies
// the tool's risk annotations. It is the single choke point every tool passes
// through, so classification is enforced for all of them (see annotate).
func toolWithRawSchema(name, description string, schema string) mcp.Tool {
	t := mcp.NewToolWithRawSchema(name, description, json.RawMessage(schema))
	annotate(&t)
	return t
}
