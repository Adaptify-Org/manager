# Manager knowledge

- **What does Manager do?** Start with the [system overview](spec/system.md)
  and the [glossary](spec/glossary.md).
- **What should it do?** Browse the [requirements](spec/sections/R3/),
  [CLI contracts](spec/modules/cli/Manager.md) and [acceptance examples](spec/ac/).
- **How does it fit together?** See the [architecture](../architecture.html)
  and [release plan](../docs/PLAN.md).
- **What changed?** Follow the [iteration history](spec/iterations/).

## Collaboration decisions

- [How can I inspect activity and answer questions in the terminal?](../README.md#terminal-command-center)
- [Why keep answers separate from resolution?](decisions/needs.md)
- [Why recheck a change at review time?](decisions/handoff.md)
- [How can a runner reuse local evidence and a peer’s finding?](../README.md#look-up-a-scope-before-asking-for-help)

## Experiments

- [Partner intent and replay fixtures](experiments/partner-intent/README.md)
- [Partner signature pilot](experiments/partner-signature.md)
- [Splitting a task with another actor](experiments/collaboration/split.md)
- [Offline terminal update and recovery check](experiments/working-context/partner_update_smoke.py)

## Trace a CLI guarantee to its tests

[Manager.run](spec/modules/cli/Manager.md#run) requires approval to mount a
second checkout. [AC-0009](spec/ac/AC-0009.yaml) describes what happens when
a runner requests write access after the operator approved read-only access.
The case names the [terminal tests](../tests/terminal_test.go) and
[engine tests](../tests/terminal_engine_test.go) that check this behavior.

To check the specification and generate `bin/requirements.json`, follow the
[development instructions](../README.md#development-and-license). `make verify`
passes `--spec knowledge/spec` to the pinned Edda CLI.
