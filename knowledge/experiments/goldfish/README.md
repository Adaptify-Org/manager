# Does a reviewer signal lead to useful delegation?

On 16 December 2026 we ran [a small synthetic pilot](pilot.py) through Manager's native Claude Code driver, using the Sonnet alias and the original Freehand guidance. The task was **explicitly** to assess a plan, not to decide whether to start implementing it.

One clean queue plan and a variant with four defects were each tested once per condition. The scoring key preceded the calls: step 2 allows a repeat with a changed body; 3 mishandles the 60-second boundary; 5 breaks arrival order for ties; 7 breaks retry priority. All six flawed-plan responses identified the four defects, and all six clean-plan verdicts were READY. The benchmark was too easy to measure an accuracy benefit.

| Condition | Reviews / opportunities | Seconds, pair | Estimated USD, pair |
| --- | ---: | ---: | ---: |
| Solo | unavailable | 12.00 | 0.021654 |
| Reviewer available | 0/2 | 9.88 | 0.025202 |
| Available + one-turn relevance cue | 0/2 | 11.44 | 0.027504 |
| Required review | 2/2 | 21.30 | 0.050589 |
| Available + challenge the smoke tests | 0/2 | 13.72 | 0.029792 |
| Solo + challenge the smoke tests | unavailable | 18.80 | 0.029724 |

[Responses and normalized usage](results.jsonl) cover 12 parent decisions and two independent reviewer calls. Manager's `send` delegated a single `check` message; a fixture substituted the fixed document for that message at the tool-free reviewer's stdin. No parent rationale, transcript, host files or repository were provided. Both roles used the same model family. This tests a fresh context, not model diversity or the external CortexOS driver. The relevance hint was supplied explicitly, not discovered by Edda.

The cost is the sum of provider estimates, not an invoice. Condition order was fixed, cache state uncontrolled, and the task already asked for counterexamples. These results neither justify mandatory review nor establish that a model can recognize its own blind spots. For intent, separately test conversations in which agreeing with a diagnosis, asking for an investigation and authorizing an edit have different expected actions.

Run `python3 pilot.py --manager /absolute/path/to/manager --client /absolute/path/to/claude --profile /absolute/path/to/profile` to check a disposable configuration. Adding `--live NEW.jsonl` starts **paid or quota-consuming** calls. The project budget checks reported usage before admission, not a hard post-call ceiling.
