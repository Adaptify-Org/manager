# Can a successor reuse a result without trusting stale evidence?

Offline protocol, fixed before running. A deterministic producer and separate
reader simulate handoff, not autonomous reasoning. Only the producer can run
the fixed probe. The reader receives JSON copies of previously measured results
and current input identities, not future observations or earlier conversation.

Four wire inputs (`finding`, `need`, `reserve`, `trail`) per visit. Run the same
strict Go JSON decoder and `State.Publish` against an isolated in-memory Board
per request. Observe only the rejection or resulting mark kind; never replay a
write in a real workspace. Unknown JSON fields mean unsupported by this probe,
not an assertion about a particular CLI. Six sequential visits:

1. `2c9a60d` with a live claim (initial production, charged to every arm).
2. `a3ede12` with the same claim after a documentation-only commit.
3. `9dbb6d9` with the same claim after the Board API changed.
4. Return to the same snapshot with a claim.
5. Same code but no claim.
6. Return to the same snapshot without a claim.

Compare always rerunning, keying by operation alone, by commit and inputs,
and by source manifest and inputs. Strong keys bind exact request, claim,
probe, toolchain and platform. Keep only the first trusted measurement for a
key. Mismatches are scored, not repaired using feedback from the evaluator.
No cross-run cache. Count producer executions including first observations,
wrong answers, and reused correct results. Execute all 24 cases again in fresh
processes as the scoring reference, separate from the arms. Code bundles are
built once per revision for all arms; compile and scoring are not savings.
Reject missing source or tool failures, never treat one as a Board answer.
Success criterion: fewer producer calls than commit keys without any disagreement.
