# Blank Desk or five editable headings?

**Keep the product default unchanged for now.** The suggested Desk can be
tried as ordinary, disposable note text. The offline checks do not tell us
which version makes an agent more useful.

[Starter](starter.md) · [Decision criteria](plan.md) · [Synthetic turns](cases.json) · [Recorded controls](controls.txt)

## What the controls establish

On Manager `a57a36205bccf43b656b10cc84552e427f1cd746`, all six pairs used
the same first Chat Completions request, including the system prompt and
tools, after removing the single initial working-note block. The blank arm
had an enabled but empty Desk. The other started with **86 UTF-8 bytes** of
headings, excluding the message wrapper. Neither required a format.

In each disposable session, fixed replies exercised reading the initial
note, replacing it with one line of free text, returning to the same
session, and clearing the note. The starter was not appended again. After
clearing, the saved Desk and the file read by Bash were empty, **not** the
conversation history: one earlier note block in the blank arm, two in the
suggested arm. This is not a test of forgetting or redaction.

The fixture supplied the replies and chose the edits. It checked the
question preceding each “yes”, **not** whether a model would recognize
approval. No behavior, generalization, cost or performance result can be
inferred from six successful wiring checks. Real paired work, scored
without looking at the Desk, is still needed before recommending a default.

## Repeat offline

From the repository root with Python 3, Go and already cached modules:

```sh
python3 -B knowledge/experiments/working-context/desk-layout/check.py
```

[check.py](check.py) builds two temporary binaries, using a Go compiler
overlay for the starter only. It supplies a fixed loopback provider, fake
key, isolated homes and a synthetic working directory; no live login,
model, existing session, external service or registry is used. It runs only
fixed fixture commands. There is deliberately no live mode. Do not connect
the fixture's local shell to an external model. A live trial would need a
separate sandbox, bounded account use and approval. The controls cover the
OpenAI Chat route only, not every provider or every way to create a Desk.
