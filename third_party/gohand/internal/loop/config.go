package loop

import (
	"github.com/SARTHAK2511/GoHand/internal/compaction"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

const Version = "0.1.5"

// UserAgent is Agent.user_agent.
const UserAgent = "freehand/" + Version

// DefaultConfig is DEFAULT_CONFIG as a fresh ordered object (the compaction and _doc values are fresh too).
func DefaultConfig() *jsonx.Object {
	doc := jsonx.NewObject()
	for i := 0; i+1 < len(docPairs); i += 2 {
		doc.Set(docPairs[i], docPairs[i+1])
	}
	return obj(
		"model", "gpt-6-astra",
		"api_base", "https://api.openai.com/v1",
		"provider", "openai-responses",
		"api_key_env", "OPENAI_API_KEY",
		"auth", "auto",
		"stream", true,
		"prompt_cache_key", true,
		"reasoning_effort", "high",
		"reasoning_summary", nil,
		"service_tier", nil,
		"progress_updates", false,
		"max_output_tokens", nil,
		"parallel_tool_calls", true,
		"keep_reasoning_items", true,
		"compaction", compaction.DefaultsObject(),
		"workdir", "/app",
		"bash_timeout_s", int64(120),
		"tool_output_max_chars", int64(40000),
		"image_max_bytes", int64(4000000),
		"status_line", true,
		"max_turns", int64(1000),
		"max_cost_usd", nil,
		"pricing_per_token", nil,
		"context_window", nil,
		"shell_environment_policy", nil,
		"send_reasoning", "auto",
		"request_extra", nil,
		"accounts", nil,
		"retry_budget_s", nil,
		"request_max_retries", int64(4),
		"stream_max_retries", int64(5),
		"unbounded_connection_retries", true,
		"stream_idle_timeout_ms", int64(300000),
		"_doc", doc,
	)
}

const descriptionDoc = "Required: a clear, concise description of what this command does, in active voice and in the " +
	"person's language. Never use words like 'complex' or 'risk'; just describe what it does. " +
	"Use plain words, not internal reasoning. Do not echo the command's text, flags or file paths: " +
	"the person often reads this description without seeing the command. " +
	"For simple commands (git, npm, standard CLI tools), keep it brief (about 5–10 English words, " +
	"or similarly concise in the person's language): " +
	"ls → 'List files in current directory'; git status → 'Show working tree status'; " +
	"npm install → 'Install package dependencies'. " +
	"For commands harder to parse at a glance (pipes, obscure flags, etc.), add enough context to " +
	"clarify what they do: find . -name '*.tmp' -delete → 'Find and delete temporary files recursively'; " +
	"git reset --hard origin/main → 'Discard all local changes and match remote main'; " +
	"curl -s url | jq '.data[]' → 'Fetch JSON from URL and extract data array elements'."

// ToolSpecs is tool_specs(user): the one tool, bash.
func ToolSpecs(user string) []any {
	props := obj(
		"command", obj("type", "string"),
		"timeout_s", obj("type", "integer", "description", "seconds before the command is killed"),
		"description", obj("type", "string", "description", descriptionDoc),
	)
	return []any{obj(
		"type", "function",
		"name", "bash",
		"description", "Run a bash command (bash -lc) as "+user+" in the workdir from config.json. Returns combined stdout+stderr and the "+
			"exit code; the process group is killed after timeout_s seconds (default from config.json). For a job that "+
			"should keep running, start it detached and log to a file: nohup CMD > LOG 2>&1 &  then read LOG later.",
		"parameters", obj(
			"type", "object",
			"properties", props,
			"required", []any{"command", "description"},
			"additionalProperties", false,
		),
	)}
}

// RequiredArgs is REQUIRED_ARGS.
var requiredArgs = map[string][]string{"bash": {"command"}}

// NoResult is NO_RESULT.
const NoResult = "[harness] this tool call has no result: the agent process stopped before it returned"

// InvalidArguments is invalid_arguments(name, args): why a tool call cannot run as given, or "" (None).
func InvalidArguments(name any, args any) string {
	o, ok := args.(*jsonx.Object)
	if !ok {
		return str(name) + ": arguments must be a JSON object; nothing was run"
	}
	n := ""
	if name != nil {
		n = str(name)
	} else {
		n = "None"
	}
	var missing []string
	for _, k := range requiredArgs[n] {
		if _, isStr := get(o, k).(string); !isStr {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		recv := dumpsASCII(args)
		if r := []rune(recv); len(r) > 500 {
			recv = string(r[:500])
		}
		return n + ": missing or invalid argument(s) " + join(missing, ", ") + "; nothing was run. Received: " + recv
	}
	if n == "bash" {
		t := get(o, "timeout_s")
		if t != nil {
			switch x := t.(type) {
			case bool, int64, float64:
			case string:
				if !isDigitsStr(x) {
					return "bash: timeout_s must be a number of seconds; nothing was run"
				}
			default:
				if _, big := t.(interface{ Sign() int }); !big {
					return "bash: timeout_s must be a number of seconds; nothing was run"
				}
			}
		}
	}
	return ""
}

func join(s []string, sep string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += sep
		}
		out += x
	}
	return out
}

// isDigitsStr is t.strip().isdigit().
func isDigitsStr(s string) bool {
	t := trimPy(s)
	if t == "" {
		return false
	}
	for _, r := range t {
		if !isPyDigit(r) {
			return false
		}
	}
	return true
}
