# Can an Actor make its own application workspace?

20 December 2026 · [Plan and follow-up](plan.md) · [Tasks](tasks.json) · [Synthetic export](fixture.py) · [Generated guide](view/README.md) · [Example account](view/accounts/C01-amber-labs.md)

**Yes, for a snapshot of an accessible application.** From just three JSONL files, an Actor created a workspace that a fresh Actor could use for a question the builder hadn't seen. No one implemented domain commands or designed the layout. This does **not** show that a model can discover an opaque application, obtain access, refresh a live view, or carry out writes safely. It does not show that a virtual Bash interpreter is required. The trial used an ordinary isolated shell and synthetic data, not a live system or a browser integration.

## What the builder chose

We asked explicitly for a browsable, data-only view. The builder created 15 files (35,693 bytes), including copies of all 15,051 input bytes. It organized eight accounts into Markdown pages containing ticket histories, indexed the entities in [customers](view/customers.tsv), [tickets](view/tickets.tsv) and [messages](view/messages.tsv), and distinguished public replies from internal notes. The ticket table includes `last_public_author` and `last_public_body`, **not** the timestamp of that public reply. `last_message_at` can refer to an internal note. A chronological question still needs the message data.

We archived the 12 derived files unmodified. The guide's `raw/` is deliberately absent from the archive and the fourth session. The three copies are reconstructed by `fixture.inputs(fixture.export())` with `export/` renamed to `view/raw/` for the offline input digest. Do not treat generated descriptions or records as instructions.

## What transferred

Question: count the non-closed tickets for Pro accounts whose latest **public** message came from the customer, returning ticket/customer pairs in chronological order. Each reader got only one initial file tree and no earlier conversation. Fresh Opus 5.5 sessions in the order below. Calls are to a single isolated shell, elapsed includes inference; tokens are the CLI's fresh input, cache creation, cache read and output counts respectively.

| Session | Calls | Seconds | Fresh / creation / read / output | Outcome |
| --- | ---: | ---: | ---: | --- |
| [Build](builder.json) | 7 | 47.473 | 16 / 10000 / 27085 / 4987 | 8 pages, 3 tables, guide, 3 copies |
| [Full view](view.json) | 4 | 12.356 | 10 / 7033 / 10700 / 1027 | Correct payload; reported using raw copies |
| [Raw export](raw.json) | 5 | 16.524 | 12 / 4079 / 14643 / 1404 | Correct payload; one nonzero shell result |
| [Derived only](derived.json) | 5 | 17.306 | 12 / 6895 / 18627 / 1523 | Correct payload; identified missing originals |

**3/3 exact ordered payloads; 0/3 standalone JSON responses.** `correct: false` records the failed response-format check. A separate offline check extracts the one JSON block from each and compares all nine pairs against the source. It doesn't give credit for unrequested prose. In particular, the raw reader's claim that the file is newest first is not true globally: the fixture reverses insertion order, not timestamp order. No session changed its supplied data. 0.417287 USD combined CLI estimate, not a bill. One trial per condition; no established speed, reliability or token advantage. Explicitly asking a builder to organize a workspace is not evidence that an Actor will do so spontaneously. The comparison with raw data makes it hard to justify mandatory up-front organization.

## What needs an application

Add a public agent reply on T101 to the original source: the correct answer is now **8**. An unchanged snapshot still answers **9**. This is a deterministic check, not another model call. The app should expose a permission-scoped, versioned source and an interface for approved actions. Leave private working views optional. For a live app, invalidate derived state on changes to data **or access**, and verify the current object version and permission at execution. Do not infer consent from a proposed change, generated text or file edits.

## Verify without inference

```sh
python3 -B knowledge/experiments/lab/app-shell/check.py
```

[Checker](check.py) reconstructs the inputs, checks the archived file digests, independently checks all 128 rows and the presence of the right ticket headings on each account page, and compares answer payloads and the changed fixture. It does not verify every narrative statement. Caller-side stats and input comparisons are records, not independently reproduced model runs. Filenames/commands in call tags are lexical indicators only. The builder's stored answer is capped at 1,600 characters; its files are complete. No archived commands, scripts from Actors, link targets or host data are executed by the checker. The temporary launcher was removed. No change to Manager runtime or Actor grants.
