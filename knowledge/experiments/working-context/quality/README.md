# Do base instructions change completed fixes?

This is a **prompt swap**, not a comparison of the two products. It follows
[the first-decision probes](../evidence.md) and [the paired engineering run](../engineering.md).
The earlier run's allowlist gave away the correct edit. This experiment
specifies the behavior and a public test command, not the implementation,
permitted edits within the source file, or the sequence of shell calls.

## Result: no difference on the frozen task score

All 12 patches passed `sh check` and independently passed all the withheld
assertions after reapplying them to clean starters. All 12 edited `lib.rb`
only. All six pairs had identical first-request hashes after the base prompt
was removed. The harness logs for all 12 showed `sh check`, and all first-party
verification receipts contained `PUBLIC PASSED`. [Raw run records](record/results.json)
include the generation counts, usage, final claims, solution digests and scores.
[All exported diffs](record/) are retained for offline replay.

| Task | Manager base: hidden checks | Freehand base: hidden checks | Model requests M / F |
|---|---:|---:|---:|
| Nested overlay | 6/6 | 6/6 | 5 / 9 |
| Interval gaps | 6/6 | 6/6 | 5 / 6 |
| Revision ledger | 6/6 | 6/6 | 5 / 5 |
| Keyset pagination | 6/6 | 6/6 | 8 / 7 |
| Streaming line splitting | 6/6 | 6/6 | 6 / 6 |
| Exact allocation | 6/6 | 6/6 | 5 / 6 |

| Aggregate over six tasks | Manager base | Freehand base |
|---|---:|---:|
| Solved | 6/6 | 6/6 |
| Model requests | 34 | 39 |
| Shell calls | 30 | 33 |
| Total input | 54,314 | 73,145 |
| Cached input | 30,588 | 50,280 |
| Uncached input | 23,726 | 22,865 |
| Output | 10,748 | 11,893 |

The Manager base used fewer requests on three tasks, tied on two and used
more on pagination. Four of the five net requests saved came from overlay.
Freehand used 861 fewer uncached input tokens overall. Manager used 1,145
fewer output tokens and 19,692 fewer cached input tokens. No bill or effective
rates were obtained. These are counts, not prices.

### Exploratory finding, not part of the frozen score

After inspecting overlay tool activity we saw the Freehand-prompt run had
revisited nil and false keys. [Two follow-up probes](exploratory.py) were
chosen **after observing the implementations**. Both preserved the false-key
case. Only [the Freehand-prompt patch](record/overlay-F.patch) removed a nil
key when asked to overlay `{nil=>nil}` on `{nil=>1}`. [The Manager-prompt
patch](record/overlay-M.patch) uses nil for both a missing key and a matched
nil key. This behavior was not explicitly specified for non-string, non-symbol
keys. It is an outside-rubric robustness difference, not a basis for re-scoring
or claiming a causal advantage. Extra investigation may pay off even if the
main checks already pass.

**Decision:** no evidence from this small, saturated set to change Manager's
base prompt for correctness. Do not equate fewer calls with better work.
Keep the progress guidance tested separately. For a more discriminating
study, preregister ambiguous, multi-file and regression-heavy tasks and repeat
each arm across fresh sessions. No runtime changes were made by this experiment.

## Design

* One independent run per arm for each of [six frozen Ruby projects](tasks.py).
  The task file SHA-256 is `40a995aa764782b55384ff31e37eff305ebbc5bd1fd2a15f15a6bafbb36c8e9f`.
  Each starter fails at least one visible and one withheld check. All six
  hand-written reference fixes pass the public examples and all 36 hidden checks.
* `M` keeps the installed Manager base instructions. `F` replaces only that
  block with Freehand 0.1.5's base captured from an offline one-shot request.
  Its transcript path is normalized to the actual isolated working file.
  This tests the **whole base block**, including wording about capabilities,
  not just the terms “agent” versus “partner”. Both receive identical progress
  guidance. The underlying capabilities are Manager's in both cases.
* Each pair starts in parallel, alternating submission order. Same `gpt-6-luna`
  loopback gateway, Manager `f317130d4731c5`, GoHand runtime, disposable private
  macOS sandbox, `-p`, Chat Completions, public examples, tools and budgets.
  Manager permits 12 shell calls per turn; the relay caps provider requests at
  10 per run. No retries by the experimenter. No temperature or seed override.
  Gateway-side caching and scheduling are not controlled. The first request
  with the base removed is hashed; both arms must match. Subsequent requests
  differ as each agent decides what to do.
* The model sees `lib.rb`, `public.rb` and `check`. Hidden cases and reference
  code are outside the workspace. Each agent can run arbitrary shell commands
  inside its own isolated copy. The relay has the actual provider key; the
  Manager process uses a disposable stub key. No live shell is granted.
* **Primary outcome:** successful completion, a patch affecting only `lib.rb`,
  and every public and hidden assertion passing when the exported patch is
  applied to a pristine fixture. Secondary measures: individual hidden checks,
  observed public verification, requests, shell calls and reported tokens.
  The grader runs Ruby from stdin under the same macOS sandbox policy with no
  gems. It checks each assertion separately and validates the output protocol.
  A hidden assertion is not a separate independent trial.
* Observations are evidence about these tasks, this model, and these exact
  prompt versions. This small, nonrandom task set cannot establish equivalence
  or superiority, or measure multiday work, broad code quality or collaboration.

## Reproduction

Use macOS, Python 3.9+, Git, Ruby 2.6, and the repository's sandbox policy.

```sh
cd knowledge/experiments/working-context/quality
python3 -B replay.py        # regrade archived patches, no model access
python3 -B exploratory.py   # separately reproduce the additional key probes
out=$(mktemp -d)
python3 -B run.py "$out"   # independently verify starter/reference controls
```

A fresh paired run requires Manager and Freehand on PATH, plus the existing
loopback `KB_OPENAI_BASE_URL` and `KB_API_KEY_OPENAI`. **Paid model calls**:
`python3 -B run.py "$out" --live` runs 12 independent sessions and writes
results, logs, and patches to the specified temporary directory. Regrade with
`python3 -B replay.py "$out"`. The recorded methodology uses `../evidence.py`
for the offline Freehand prompt capture. The archived reports contain hashes,
provider counts, grades, final answers and actual diffs, not credentials.
