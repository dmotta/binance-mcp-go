package tools

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// toolWithRawSchema builds a mcp.Tool with a raw JSON input schema and applies
// the tool's risk annotations. It is the single choke point every tool passes
// through, so classification is enforced for all of them (see annotate), and
// so is strictness: undeclared arguments are rejected. Ignoring them would turn
// a misspelled safety argument (reduce_only for reduceOnly) into a live order
// without that safety.
func toolWithRawSchema(name, description string, schema string) mcp.Tool {
	body, ok := strings.CutPrefix(strings.TrimSpace(schema), "{")
	if !ok || strings.Contains(schema, "additionalProperties") {
		panic(fmt.Sprintf("tool %s: schema must be a JSON object and must not set additionalProperties itself", name))
	}
	t := mcp.NewToolWithRawSchema(name, description, json.RawMessage(`{"additionalProperties":false,`+body))
	annotate(&t)
	return t
}
