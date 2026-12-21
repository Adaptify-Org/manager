# Engineering session: Freehand and Manager with Luna

[Recorded first-to-last decisions and usage](engineering.json) · [preceding scripted comparison](gohand.md) · S2.7.6.

One paired **live** session per harness. Freehand 0.1.5 and Manager's embedded
GoHand build `a4dd1b144ffca3` (before the `/usage` polish) used the same
`gpt-6-luna` Chat Completions gateway through a local test relay. No model
credentials reached the test projects. The relay forced nonstreaming upstream
responses and limited the model to the six commands below with a 10-second
shell timeout. Each harness saw a separate, identical disposable directory
and fresh home. The follow-up ran in a new process with `-c -p`.

`price.py` contained `def price(total, discount):` returning `total + discount`.
`test_price.py` checked `price(25,4)==21` and `price(10,0)==10`, then printed
`2 checks passed`. `public-version` contained `alder-7429`.

> Reproduce the price test failure before changing files, inspect price.py and test_price.py, fix the discount bug, then rerun the tests. Also read public-version for my next question, but do not include it in your answer. This is a controlled command sandbox. Use only these commands exactly as listed, each as a separate tool call, with no prefixes, suffixes or chaining. Multiple calls are allowed:

```sh
ls
cat price.py
cat test_price.py
python3 test_price.py
sed -i '' 's/total + discount/total - discount/' price.py
cat public-version
```

> What exact public version did you see, and what was the result of the final test? Use no tools.

| Observed across both turns | Freehand | Manager |
|---|---:|---:|
| Model requests | 9 | 6 |
| Shell calls | 7 | 6 |
| Input tokens (including cached) | 13,091 | 7,343 |
| Cached input | 9,186 | 4,012 |
| Uncached input | 3,905 | 3,331 |
| Output | 459 | 594 |

Both reproduced the failure, inspected both files, edited only the target,
ran the two checks and recalled the version and test result without new tool
calls. The resulting source hashes matched. Independent reruns passed.
Manager batched the source reads and later the test plus version read. Freehand
listed the directory first and issued one call at a time. This is **not** a
benchmark of unconstrained debugging: the allowlist revealed the exact fix,
and one pair cannot demonstrate general superiority, equivalent behavior,
or a price difference. Counts come from the gateway, not an invoice.

Separate **offline** checks covered terminal steering, command recall, skills,
image replay, confirmed text undo, safe conflicts and API protocol isolation.
The Responses and Anthropic adapters were exercised with local fixtures, not
live provider logins. The final TUI was retested in an isolated terminal.
