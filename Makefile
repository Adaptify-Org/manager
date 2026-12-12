EDDA_DIR ?= ../edda
EDDA_COMMIT := 203c0ec25891ae2183a9f53383b17fa323488729
EDDA := node "$(EDDA_DIR)/bin/edda.mjs"
GO_FILES := $(shell find agent cmd internal runtime tests -type f -name '*.go' | sort)

.PHONY: test verify edda package
test:
	go vet ./...
	go test -race ./...

# Build a local archive. GOOS and GOARCH default to the build host.
package:
	sh packaging/release/package.sh

verify: edda
	go vet ./...

# Edda is an optional development checkout. Normal builds use Go alone.
edda:
	@test -f "$(EDDA_DIR)/plugins/go/gotest/gotest.ts" || { echo "Set EDDA_DIR to an Edda checkout" >&2; exit 2; }
	@test "$$(git -C "$(EDDA_DIR)" rev-parse HEAD)" = "$(EDDA_COMMIT)" || { echo "Expected Edda $(EDDA_COMMIT)" >&2; exit 2; }
	mkdir -p bin .edda
	go test -race -count=1 -json ./... > bin/tests.jsonl || { cat bin/tests.jsonl; exit 1; }
	EDDA_RUN="$(CURDIR)/bin/tests.jsonl" node "$(EDDA_DIR)/plugins/go/gotest/gotest.ts" go.mod $(GO_FILES) > .edda/ctrf.json
	$(EDDA) check --root .
	$(EDDA) view . --json --run bin/tests.jsonl > bin/requirements.json
