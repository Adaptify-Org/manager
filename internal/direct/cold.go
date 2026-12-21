package direct

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	"manager/internal/harness"
	"manager/internal/provider"
)

// ColdBoard builds a fresh, memory-only responder. No preferences, saved
// sessions, login, workspace discovery, catalog fetches or terminal. The
// operator supplies the whole route at launch. SubmitBoard is called only
// after admission, with the authenticated label and scoped Board callback.
func ColdBoard(owner, protocol, base, key, model string) (*Chat, error) {
	if owner == "" || !validModelID(model) || (protocol != "openai-chat" && protocol != "openai-responses" && protocol != "anthropic") {
		return nil, errors.New("expected an explicit API provider and model")
	}
	if _, err := provider.ModelWindow(base, key, model); err != nil {
		return nil, err
	}
	if protocol == "anthropic" {
		base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
	}
	var id [8]byte
	rand.Read(id[:])
	c := &conversation{
		Harness: &harness.Harness{Boundaries: harness.Boundaries{MaxToolCalls: 12}},
		launch:  options{owner: owner, protocol: protocol, chatOnly: true, ephemeral: true},
		engine:  &engine{protocol: protocol, base: base, key: key, lookup: func(context.Context) int64 { return 0 }, state: new(engineState)},
		modelID: model, streaming: true,
	}
	return &Chat{c: c, ID: fmt.Sprintf("%x", id), Model: model, Mode: "Board only"}, nil
}
