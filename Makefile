EDDA_DIR ?= ../edda
EDDA_COMMIT := 203c0ec25891ae2183a9f53383b17fa323488729
EDDA := node "$(EDDA_DIR)/bin/edda.mjs"
GO_FILES := $(shell find agent cmd internal runtime tests -type f -name '*.go' | sort)

.PHONY: test verify edda package test-gohand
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
	$(EDDA) check --root . --spec knowledge/spec
	$(EDDA) view . --spec knowledge/spec --json --run bin/tests.jsonl > bin/requirements.json

# Local nested module: keep the upstream tests isolated from login credentials,
# Git configuration and shell profiles. Run in the foreground for signal tests.
test-gohand:
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	cd third_party/gohand; \
	env -i HOME="$$tmp" USER=test PATH="$$PATH" TMPDIR="$$tmp" GOCACHE="$$(go env GOCACHE)" GOPROXY=off go test -race -count=1 ./...; \
	go vet ./...

# Interactive benchmark or explicit LIVE=1; staged targets otherwise only preview.
BENCH_PY := benchmarks/.venv/bin/python
BENCHMARK ?= terminal-bench-2.1
ATTEMPTS ?= 1
STAGE ?= smoke
.PHONY: bench bench-rstan bench-setup bench-build bench-check bench-smoke bench-pilot bench-light bench-full bench-compare bench-screen bench-test
bench-setup:
	python3.12 -m venv benchmarks/.venv
	$(BENCH_PY) -m pip install -r benchmarks/requirements.txt

.PHONY: bench-login bench-logout
bench-login bench-logout:
	@$(BENCH_PY) benchmarks/bench_auth.py $(@:bench-%=%)

bench-build:
	./benchmarks/build.sh

bench: bench-build
	@$(BENCH_PY) benchmarks/run.py smoke --attempts 3 --interactive

bench-rstan: bench-build
	@$(BENCH_PY) benchmarks/run.py smoke --task rstan-to-pystan --attempts 3 --interactive

.PHONY: bench-rstan-memory bench-rstan-memory-check
bench-rstan-memory bench-rstan-memory-check:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/memory_lab/rstan.py $(if $(filter bench-rstan-memory-check,$@),--check)

.PHONY: bench-rstan-box bench-rstan-box-check
bench-rstan-box bench-rstan-box-check:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/memory_lab/rstan.py --box $(if $(filter bench-rstan-box-check,$@),--check)

.PHONY: bench-rstan-32gb bench-rstan-32gb-check
bench-rstan-32gb bench-rstan-32gb-check:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/memory_lab/rstan.py --box --large $(if $(filter bench-rstan-32gb-check,$@),--check)

bench-check: bench-build
	$(BENCH_PY) benchmarks/run.py check

bench-smoke bench-pilot bench-light bench-full: $(if $(filter 1,$(LIVE)),bench-build)
	$(BENCH_PY) benchmarks/run.py $(@:bench-%=%) --benchmark '$(BENCHMARK)' --attempts '$(ATTEMPTS)' $(if $(TASK),--task '$(TASK)') $(if $(filter 1,$(LIVE)),--live)

bench-compare:
	$(BENCH_PY) benchmarks/compare.py --benchmark '$(BENCHMARK)' --stage '$(STAGE)' $(if $(JOB),'$(JOB)')

bench-screen:
	@$(BENCH_PY) benchmarks/screen.py $(if $(TB_JOB),--tb '$(TB_JOB)') $(if $(SWE_JOB),--swe '$(SWE_JOB)')

.PHONY: bench-fast bench-fast-check
bench-fast bench-fast-check: bench-build
	@$(BENCH_PY) benchmarks/fast.py $(if $(filter bench-fast-check,$@),--mock,--interactive) $(if $(TASK),--task '$(TASK)')

.PHONY: bench-search bench-search-check
bench-search bench-search-check:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/context_lab/evaluate.py --search --tasks handoff_release $(if $(filter bench-search-check,$@),--glm-check,--glm)

.PHONY: bench-output bench-output-check bench-output-measure
bench-output-measure:
	@$(BENCH_PY) benchmarks/output_lab/measure.py

bench-output bench-output-check:
	@$(BENCH_PY) benchmarks/output_lab/build.py
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/context_lab/evaluate.py --preview --tasks build_log,release_log $(if $(filter bench-output-check,$@),--glm-check,--glm)

.PHONY: bench-recovery bench-recovery-check
bench-recovery bench-recovery-check:
	@$(BENCH_PY) benchmarks/output_lab/build.py
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/context_lab/evaluate.py --recovery --tasks receipt $(if $(filter bench-recovery-check,$@),--glm-check,--glm)

.PHONY: bench-coding bench-coding-check
bench-coding bench-coding-check:
	@$(BENCH_PY) benchmarks/output_lab/build.py
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/context_lab/evaluate.py --coding $(if $(filter bench-coding-check,$@),--glm-check,--glm)

.PHONY: bench-memory bench-memory-check
bench-memory bench-memory-check:
	@if [ "$@" = bench-memory ] && [ ! -t 0 ]; then echo "Run make bench-memory in Manager's embedded terminal. No trials started." >&2; exit 1; fi
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/memory_lab/evaluate.py $(if $(filter bench-memory,$@),--live)

.PHONY: bench-goldfish bench-goldfish-check
bench-goldfish bench-goldfish-check:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/goldfish_lab/evaluate.py $(if $(filter bench-goldfish-check,$@),--check,--claude)

.PHONY: bench-planning bench-planning-check
bench-planning bench-planning-check:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/planning_lab/evaluate.py $(if $(filter bench-planning-check,$@),--check,--claude)

.PHONY: bench-goldfish-smoke bench-goldfish-smoke-check
bench-goldfish-smoke bench-goldfish-smoke-check:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/smoke_lab/run_pair.py $(if $(filter bench-goldfish-smoke-check,$@),--check,--interactive)

# One paired batch of about an hour: make bench-goldfish-batch BATCH=1 (1-5, optional TRIES=2). Paid GLM low.
.PHONY: bench-goldfish-batch bench-goldfish-pool
bench-goldfish-batch:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/smoke_lab/run_pair.py --interactive --batch $(or $(BATCH),1) --attempts $(or $(TRIES),3)
bench-goldfish-pool:
	@PYTHONPATH=benchmarks $(BENCH_PY) benchmarks/smoke_lab/run_pair.py --pool

.PHONY: bench-wait
bench-wait:
	@MANAGER_WAIT_FIXTURE=1 go test -count=1 -run '^TestWaitSpeed$$' -v ./internal/direct

bench-test:
	$(BENCH_PY) -m unittest discover -s benchmarks
