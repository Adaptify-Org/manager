# Independent Goldfish review · Task-first Manager

Fresh Opus CLI, one turn, no tools, chat history or checkout. [Supplied brief](brief.md). The cost is a CLI estimate, not a bill.

# Review: what a person should open in Manager

## Verdict

**Do not add Task as a new primary object, and do not keep conversations primary.** The persistent, openable identity should be the **shared outcome**, which means extending the existing Board goal. Two things hang off it:

- **The person's private card** is a private view onto that outcome. It must actually store the goal ID, which today it does not.
- **Executions** are attempts, each stamped with the version of the intent they served.

The real decision here is not what the object is called. It is **who receives the one sentence the person types**. The candidate leaves that unanswered.

## Counterexamples to the candidate as framed

1. **"Task emerges from a chat" plus a linked conversation leaks the unshared outcome.** The private session spans two topics. Today, opted-in continuation uses the originating Actor's own session. So a sentence typed into the shared outcome resumes a context that contains the unrelated, never-shared outcome. Any design that routes through that session fails the stress case.
2. **"A Task can have many contributors" makes one sentence ambiguous.** It could go to all of them, to the Actor that left, or to the newcomer. If no single recipient is defined, the system will either broadcast, which spends without consent, or guess.
3. **Changing the desired outcome breaks identity.** Deduplication matches on author, scope, parent and text. Edited intent therefore becomes a new goal or an orphaned one. The returning old attempt has nothing to tell it that its target moved, so stale evidence reads as progress.
4. **Conflicting evidence is truncated.** Only the last four marks are kept, so one Actor's evidence can silently evict the other's.
5. **Long-lived responsibilities hit the 32-goal cap.** The cap is also shared by everyone contributing to the Board.

## Recommendation (falsifiable)

When someone opens an outcome, show:
- the current intent and its prior versions;
- evidence grouped by intent version, with conflicts side by side and attributed;
- present contributors, with departed Actors marked;
- the person's private notes.

The composer shows **exactly one addressee** before sending. By default this is the partner the person last chose for this outcome. The message goes into a context **seeded from the outcome's shared state, not from any personal session**.

What must never happen:
- The other outcome reaches anyone.
- A departed Actor receives the message.
- A stale attempt is counted against the new intent.
- Opening the outcome or typing a draft starts a model.

## Strongest objection to my own recommendation

A fresh context seeded from shared state may feel like filing a ticket, not continuing a conversation. It discards the nuance the person built up privately, which is exactly what they valued. It is possible that the honest unit is "my conversation about X," and that sharing should stay a thin, separate act.

## Uncertain

- Whether an intent change should revise the outcome or fork it.
- How to show evidence that some Actors cannot access.
- Whether one person's choice of partner should be visible to others.

## Smallest behavior worth testing

1. Store the goal ID on the private card.
2. Opening the card shows the intent version alongside the evidence for that version.
3. The composer requires an explicit addressee chip.
4. Sending creates a context scoped to the outcome, never resuming the originating session.

## Cheap test that would make me reject this

Run five people through the stress case with a scripted mock (no models needed). Then blind-compare ten replayed follow-ups: answers from the outcome-seeded context versus answers from session continuation.

Reject the recommendation if any of these happen:
- At least 3 of 5 people go looking for the chat first, not the outcome.
- At least 3 of 5 expect their sentence to reach all contributors.
- Outcome-seeded answers are judged worse in at least 6 of 10 comparisons.

If so, conversations should stay primary, with outcomes as published excerpts.

```json
{
  "model": [
    "claude-opus-5-5"
  ],
  "estimate_usd": 0.06289600000000001,
  "turns": 1,
  "duration_ms": 24630,
  "briefSHA256": "13d9757e365876243933460406605c92ddf93515fc77b9872e04856b0c33f0a5",
  "system": "You are a fresh, independent Goldfish reviewer. Use only the supplied decision brief. Do not infer the author’s preference. Identify concrete counterexamples, state what is uncertain, and make a decisive, falsifiable recommendation. Review only. At most 550 words."
}
```
