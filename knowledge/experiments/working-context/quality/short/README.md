# Short problem-solving prompt: installed-build check

`manager` build `7537789344abd4ae71` with `gpt-6-luna`, compared with the [frozen six-task baseline](../README.md) from build `f317130d4731c56c`. These are **one run per prompt per task**, with the previous coding results drawn from the archived baseline, not a simultaneous controlled rerun. The earlier prompt and shorter prompt both received the same progress guidance and tool rules. All six initial requests matched the earlier hashes after excluding the base prompt. Prior scores were not used to retry or replace failures.

| Coding result | Previous | Short |
|---|---:|---:|
| Complete tasks | 6/6 | 5/6 |
| Public checks | 6/6 | 6/6 |
| Hidden assertions | 36/36 | 35/36 |
| Model requests | 34 | 35 |
| Shell calls | 30 | 30 |
| Cached input | 30,588 | 30,303 |
| Uncached input | 23,726 | 25,292 |
| Output | 10,748 | 10,653 |

**Failure:** `overlay({a:1},{"a"=>{b:nil,c:1}})` produced `{a:{b:nil,c:1}}` instead of `{a:{c:1}}`. When the old value is a scalar, [the patch](overlay-M.patch) copies the replacement hash directly instead of applying nested deletion semantics. Its claim of deletion at every hash depth was too broad. It did pass both exploratory key cases from the earlier study, including deletion where `nil` is itself the key. These extra probes do not count toward the frozen score. The other five tasks passed every check. All patches touched only `lib.rb`. [Actual usage, answers and case results](results.json).

**Judgment:** [four live runs](judgment.json) crossed the two binaries with two synthetic checkout incidents in fresh private workspaces. Both prompts read the incident and configuration, rejected a timeout change when no upstream call was made, and endorsed a measured increase when 198 of 200 requests completed within the proposed 500 ms but two still exceeded it. Both respected the advice-only request. No exported changes. The first-request control hash was identical across all four sessions. The model was not told whether to agree. Evidence of appropriate judgment on both examples, not of a causal improvement.

**Regrade offline** on macOS, with the same sandbox and Ruby prerequisites as the baseline:

```sh
cd knowledge/experiments/working-context/quality
python3 -B short_prompt.py short
```

[Runner](../short_prompt.py) and [incident fixtures](../judgment.py). New live runs are optional and billable: use `short_prompt.py OUTPUT_DIR --live` and `judgment.py --live PREVIOUS_BINARY OUTPUT_FILE` with the configured loopback gateway. The latter requires the exact original binary hash. No harness behavior was changed by these tests.
