# Independent Goldfish-style review

Fresh Claude CLI, no tools, no chat or checkout supplied. Not CortexOS. [Brief](brief.md).

## Recommendation

**Ship:**
- **Fix verification first.** All six reproductions printed failing tests but returned status 0. Any verification or receipt that relies on the last command's exit status is unreliable. Require per-command status (`set -e`/`pipefail`, or one test invocation per check).
- **Keep shell as the primary interface.**
- **Add protected (version-checked) writes as an infrastructure safety primitive**, not as a feature Actors must adopt. It refused stale versions, while scripted blind replacement lost a change.

**Stop:**
- Broad shared-environment prompts: edits were byte-identical to base.
- Separate observation mechanisms.
- Optional related-path hints: identical results to bash alone.
- Pushing dedicated read: zero of six used it.

**Try next:** change the representation. Split knowledge pages into atomic claims, each tied to its own evidence revision, and invalidate them by dependency, not file hash. The recurring failure is not delivery: readers saw the page and cited the evidence. The failures were that mixed claims kept stale attribution, and a hash change hid a still-relevant note. Keep the output matcher experimental. It hit 3/3 failing and 0/1 passing sessions, but it repaired nothing. It also keys on untrusted shell output, which is an injection and spoofing surface.

## Strongest objection

No arm, under any mechanism, produced a knowledge repair. Representation may not be the lever. Actors may simply not repair prose unless the task demands it. If so, the goal requires an explicit ritual or a human-gated maintenance step, and claim atomization only adds structure nobody maintains.

## Evidence gaps

- One model family, tiny n, synthetic tasks.
- No read-heavy tasks.
- No real concurrency or scale.
- Matcher false-positive rate is unknown: only one passing session.
- The ambiguous-intent control was lost to the privacy filter.
- Cost and latency were not measured.
- Leakage across projects and chat was not tested.

## Falsifiable check

Rerun the Go 128→256 migration with the mixed page split into atomic claims, each carrying its evidence revision. Use six writer sessions with the same prompts.

- **Prediction:** at least 4/6 sessions update or retire the stale-attributed claim.
- **Falsified if:** 2 or fewer do. In that case, drop the representation change and test a human-gated maintenance step instead.

```json
{
  "model": [
    "claude-opus-5-5"
  ],
  "estimate": 0.04116,
  "turns": 1,
  "briefSHA256": "48ea01375284e160a4f6cdd2a3870a5ae6becb30ed8088728aede741dbbdf594",
  "system": "You are a fresh, independent Goldfish reviewer. Challenge assumptions. Use only the supplied decision brief. Do not infer the author\u2019s preference. Return a specific recommendation, strongest objection, evidence gaps and one falsifiable check in at most 300 words."
}
```
