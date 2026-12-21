# What did the delivery shorthand leave out?

Freeze before inspecting the assertions in Manager `9dbb6d9`'s existing inbox tests.
Source consulted: README lines 2365–2390 and internal/inbox/inbox.go. The
README describes replacing a keyed update, urgency and oldest-message time.
A possible interpretation is that the latest submission's metadata decides.
The implementation suggests a replacement can inherit urgency or age. My
working claim is that a reader who distinguishes effective queue metadata from
the latest submitted metadata will predict delivery better. The baseline is
my interpretation, not a measured model mistake or the whole manual.

Score all Queue.Inspect invocations during the pinned inbox tests, including
those inside Claim. Compare ordered ready IDs for automatic inspection and
all returned IDs for manual inspection, plus the Ready count in either mode.
Group identical inputs separately to expose repeated examples. Both policies
see current unowned versions, their topics and current watch, not payloads.
A current ID without a recorded submission uses effective metadata in both
arms and must be counted. Freeze both rules before reading cases. These are
scripted calculations from measured state, not voluntary reasoning or a
proof of savings. Never read a live inbox or start a model.
