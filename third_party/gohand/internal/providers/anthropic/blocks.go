package anthropic

import "github.com/SARTHAK2511/GoHand/internal/jsonx"

// The Python SDK builds the final message with pydantic models: a block's keys come out in the model's field order
// (the fields the stream set), then keys the model does not know in arrival order. These are the field orders of
// the SDK's (anthropic 1.17.0) beta content blocks.
var blockFields = map[string][]string{
	"text":                                   {"citations", "text", "type"},
	"thinking":                               {"signature", "thinking", "type"},
	"redacted_thinking":                      {"data", "type"},
	"tool_use":                               {"id", "input", "name", "type", "caller", "toolset_name"},
	"server_tool_use":                        {"id", "input", "name", "type", "caller"},
	"web_search_tool_result":                 {"content", "tool_use_id", "type", "caller"},
	"web_fetch_tool_result":                  {"content", "tool_use_id", "type", "caller"},
	"advisor_tool_result":                    {"content", "tool_use_id", "type"},
	"code_execution_tool_result":             {"content", "tool_use_id", "type"},
	"bash_code_execution_tool_result":        {"content", "tool_use_id", "type"},
	"text_editor_code_execution_tool_result": {"content", "tool_use_id", "type"},
	"tool_search_tool_result":                {"content", "tool_use_id", "type"},
	"mcp_tool_use":                           {"id", "input", "name", "server_name", "type"},
	"mcp_tool_result":                        {"content", "is_error", "tool_use_id", "type"},
	"container_upload":                       {"file_id", "type"},
	"compaction":                             {"content", "encrypted_content", "type", "signature", "tool_changes"},
	"mcp_tool_listing":                       {"mcp_server_name", "tools", "type"},
	"fallback":                               {"from", "to", "trigger", "type"},
}

var stopDetailsFields = []string{"category", "explanation", "type"}

func inOrder(o Obj, fields []string) Obj {
	out := jsonx.NewObject()
	for _, f := range fields {
		if v, ok := o.Get(f); ok {
			out.Set(f, v)
		}
	}
	o.Each(func(k string, v any) bool {
		if _, ok := out.Get(k); !ok {
			out.Set(k, v)
		}
		return true
	})
	return out
}

func orderBlock(o Obj) Obj {
	t, _ := get(o, "type").(string)
	if f, ok := blockFields[t]; ok {
		return inOrder(o, f)
	}
	return o
}
