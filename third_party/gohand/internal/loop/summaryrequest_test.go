package loop

import (
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/compaction"
)

func TestSummaryRequestIsolatesInput(t *testing.T) {
	a := &Agent{cfg: obj("model", "m"), items: []any{"x"}, prompt: "P", reqEnds: []int{1}}
	v := newSummaryRequest(a)
	if len(v.items()) != 0 || v.prompt() != compaction.System || len(v.tools()) != 0 || len(v.requestEnds()) != 0 {
		t.Fatalf("request input is not empty: %v %q %v %v", v.items(), v.prompt(), v.tools(), v.requestEnds())
	}
	v.cfg().Set("model", "other") // a copy of the config: the agent's is untouched
	if got, _ := a.cfg.Get("model"); got != "m" {
		t.Fatalf("agent cfg changed: %v", got)
	}
	v.setRequestEnds([]int{7}) // an attribute the request owns is set on the request
	if len(a.reqEnds) != 1 || a.reqEnds[0] != 1 || v.requestEnds()[0] != 7 {
		t.Fatalf("request_ends leaked: agent %v request %v", a.reqEnds, v.requestEnds())
	}
	if w := (&view{a: a}); len(w.items()) != 1 || w.prompt() != "P" { // no override: reads through to the agent
		t.Fatal("plain view must read the agent")
	}
}
