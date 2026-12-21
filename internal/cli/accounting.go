package cli

import (
	"fmt"
	"io"

	stats "manager/internal/usage"
)

// Keep the provider's counters separate from the size of each visible
// component. Unobserved input cannot be inferred by subtracting estimates.
// Satisfies: F2.16.
func printAccounting(w io.Writer, run stats.Run, indent string, trace bool) {
	u := run.Usage
	if run.ElapsedMS != nil {
		fmt.Fprintf(w, "%selapsed=%dms\n", indent, *run.ElapsedMS)
	}
	if u != nil && u.Tokens != nil {
		t := u.Tokens
		cache := "cache_read"
		if trace {
			cache = "cached"
		}
		label := "tokens "
		if run.TokenStatus == "partial" {
			label = "partial tokens "
		}
		fmt.Fprintf(w, "%s%s input=%d %s=%s cache_write=%s output=%d reasoning=%s\n",
			indent, label, t.Input, cache, number(t.CacheRead), number(t.CacheWrite), t.Output, number(t.Reasoning))
		if trace && *run.Tokens > 0 {
			fmt.Fprintf(w, "%s%.1f%% of tokens were input", indent, 100*float64(t.Input)/float64(*run.Tokens))
			if run.NonCached != nil && t.Input > 0 {
				fmt.Fprintf(w, ", %.1f%% of input was cached, input excluding cache reads=%d",
					100*float64(*t.CacheRead)/float64(t.Input), *run.NonCached)
			}
			fmt.Fprintln(w)
		}
	} else {
		reason := "no provider counts returned"
		if u != nil && u.Partial && run.ElapsedMS == nil {
			reason = "the task ended before its final provider counts"
		}
		switch run.TokenStatus {
		case "pending":
			reason = "pending provider result"
		case "no_record":
			reason = "no usage record"
		case "unavailable":
			reason = "provider counters unavailable through this driver"
		case "invalid":
			reason = "incomplete or inconsistent provider counters"
		}
		fmt.Fprintln(w, indent+"tokens ", reason)
	}
	if u == nil {
		return
	}
	if run.Driver != "mcp" {
		fmt.Fprintf(w, "%sestimated_usd=%s", indent, cost(u.CostUSD))
		if u.Attempts > 0 {
			fmt.Fprint(w, " attempts=", u.Attempts)
		}
		if u.AnswerBytes != nil {
			fmt.Fprint(w, " answer_bytes=", *u.AnswerBytes)
		}
		if u.Repeated {
			fmt.Fprint(w, " repeated session prompt")
		}
		if u.ModelCalls > 0 {
			fmt.Fprint(w, " model_calls=", u.ModelCalls)
		}
		if u.ContextTokens != nil || u.ContextLimit != nil {
			fmt.Fprintf(w, " context=%s/%s", number(u.ContextTokens), number(u.ContextLimit))
		}
		fmt.Fprintln(w)
	}
	if len(u.Tools) > 0 {
		fmt.Fprint(w, indent+"MCP calls ", tools(u.Tools))
		if u.MCP != nil {
			fmt.Fprint(w, " successful_results=", u.MCP.Results)
			if u.MCP.WorkspaceBytes != nil {
				fmt.Fprint(w, " workspace_bytes=", *u.MCP.WorkspaceBytes)
			}
		}
		fmt.Fprintln(w)
	}
	if len(run.Context) == 0 {
		return
	}
	if !trace {
		fmt.Fprint(w, indent+"bytes ")
		for _, c := range run.Context {
			fmt.Fprintf(w, " %s=%d", c.Part, c.Bytes)
		}
		fmt.Fprintln(w)
		return
	}
	fmt.Fprintln(w, indent+"Visible context            bytes    ~tokens")
	for _, c := range run.Context {
		if c.Bytes > 0 {
			fmt.Fprintf(w, "%s  %-21s %8d %10d\n", indent, c.Part, c.Bytes, c.RoughTokens)
		}
	}
	if total := run.ContextTotal; total != nil {
		fmt.Fprintf(w, "%s  %-21s %8d %10d\n", indent, "Visible total (once)", total.Bytes, total.RoughTokens)
	}
	if u.MCP != nil {
		fmt.Fprintln(w, indent+"MCP sizes describe responses served to the client.")
		if u.MCP.Results > 0 && run.Driver != "mcp" {
			fmt.Fprintln(w, indent+"After a tool returns, the model may process earlier input again.")
		}
	}
}
