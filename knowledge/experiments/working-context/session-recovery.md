# Direct session recovery and inspection

S2.7.6. A [loopback test provider](session_stress.py) returned deterministic
text and synthetic usage. Each launch used temporary state, a fake credential,
no shell and no billable model. Run from the repository root:

```sh
python3 -B knowledge/experiments/working-context/session_stress.py "$PWD/bin/manager"
go test -race -count=1 -run 'Test(SessionLibrary|RetryAfterWrite|InterruptedStreamNotRetried|ModelDiscoveryAndPrivacy|DirectEffort)' ./internal/direct
```

- 100 prompts over ten launches: all 100 replies retained, each request kept
  the previous message list as its prefix, no extra summary requests.
- Eight large prompts over four launches with rolling summaries enabled:
  seven forced summaries, 15 provider requests. After another restart and
  `/context restore`, all eight original prompts and replies were present.
- An HTTP 503 immediately after the shell appended one line led to a third
  request identical to the failed one. The final answer arrived with one
  line on disk. HTTP 400, 429, 500 and 502 instead stopped after two requests.
  An interrupted stream did not retry or commit. Compare the [old result](evidence.md).
- A temporary interactive terminal filtered two conversations by title,
  switched, displayed the latest trace and forked. The picker showed two
  copies of that title. No completion was needed for any of those operations.
- The confirmed gateway catalog returned 32 IDs, including `gpt-6-luna`.
  Catalog presence was not treated as an account, price or quota guarantee.

This is a storage, ordering and recovery test, **not** an all-day live model
benchmark. The fake summary was not graded for semantic recall. File undo
remains process-local; forking a live conversation does not branch the files.
