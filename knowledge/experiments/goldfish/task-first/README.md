# What should I open tomorrow? · Task-first Manager

[Independent Goldfish review](review.md) · [Comparable harnesses and source links](harnesses.md) · [Follow-up: working Board probes and terminal mock](deep/README.md) · [Exactly what Opus received](brief.md) · [Lazy Swarm design](../../../decisions/lazy-swarm.md)

**Recommendation for discussion, not an implementation decision.** Give the person one thing to open: the work. Call it a Task in the terminal if that reads naturally. Test using the existing Board goal for its shared identity, not a second shared object with a second lifecycle. A private conversation can stay private forever.

## The important interaction

Open **Keep work running after the terminal closes**. See the latest intent, what was verified, what remains disputed and who is available. The next line might be:

```text
Private · To Steward ▾  > What still needs to survive a restart?
```

This should resume a private conversation scoped to *this outcome and this partner*, not the last chat in a directory. Show the last chosen recipient if still available. If absent, keep the draft and let the person pick; never redirect or broadcast. Changing recipient starts or resumes that recipient's own thread. The new partner sees authorized shared evidence and what the person explicitly sends, not another partner's private conversation. Publication and inviting another Actor are separate choices. Opening or drafting starts nothing.

This differs from always rebuilding a blank context from the Board. A returning partner can retain private nuance about the same work. The original conversation that included two unrelated topics is not that thread; bringing an excerpt over needs a deliberate choice. Do not silently classify a person's entire history.

## What the checkout supports

Checked in the modified working tree at `9dbb6d9`, not a claim about a clean checkout or installed release.

- [Private card](../../../../internal/direct/tasks.go) → [publish](../../../../internal/cli/center_tasks.go): the UI gets a goal ID but doesn't save a link on the card. The link needs the right [Board address and access boundary](../../../../runtime/inbox.go), not just an ID or a title. Opening must recheck access. A card edit is not an edit to shared intent.
- [Goals](../../../../internal/board/goals.go) outlive claims. One live holder is not a permanent owner or the default recipient. Reposting changed wording is a proposal, **not** an existing edit or versioning API. A revision should keep superseded evidence attributable without counting it as verification of the new intent.
- Only four recent marks are attached to a goal. [Rolling Board notes](../../../../internal/board/board.go) can still retain older marks temporarily. Neither list is a permanent evidence record. [Needs](../../../../internal/board/needs.go) currently clear the goal ID, so a question thread cannot be assigned to a goal by guesswork.
- [Board turns](../../../../internal/direct/engine.go) already clear peer history on an invited turn. A matching answer can resume the [originating session](../../../../runtime/participation.go). Goldfish identifies a possible privacy failure in a proposed composer, not a demonstrated transcript leak today.

## Smallest test before changing storage

Use a mock Board and scripted replies. Start with two topics in one private chat, share only one, get conflicting findings, revise the intended outcome and return after the original partner leaves. Ask five people to resume work and predict who sees their next line **before** sending. Separately compare ten follow-ups blind: authorized shared evidence alone versus that evidence plus the returning partner's private, same-outcome thread. Never transfer a mixed personal chat to a new recipient.

If three of five seek the old chat first or expect a broadcast, revisit navigation or recipient display. If the private thread wins six of ten comparisons, do not discard it on return. These are exploratory decision thresholds, not statistical proof. Any crossed privacy boundary, unapproved execution or stale result presented as current fails independently. The proposed usability experiment has not run.

## Review conditions

One fresh, tool-free Claude Opus 5.5 CLI turn over the selected brief. No checkout or prior chat supplied. The reviewer did not run code or observe users. The prompt, brief digest and CLI usage estimate are in the [raw review](review.md). The interpretation and modified comparison above are the Steward's, not the reviewer's.
