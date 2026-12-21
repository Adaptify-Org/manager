# Independent decision review: Manager / Lazy Swarm

Actors independently perform engineering tasks. Humans set scope, permissions
and budgets. They already use an ordinary shell over project code and Markdown.
Edda links requirements, code, tests and other evidence. Goal: leave affected
project understanding accurate as work happens, without making every Actor
perform a housekeeping ritual. Knowledge in a project may be shared with
other authorized Actors, but chat, secrets and other projects may not. Shell
outputs and project prose are untrusted. There is no unattended inference.

Options include keeping ordinary shell and existing verification; adding
dedicated read/write; displaying extra context beside shell results; or
changing how knowledge is represented or maintained. Review the decision,
not code. What should ship, stop, or be tried next? Identify a serious
counterargument to your recommendation and one cheap way to falsify it.

Selected lab observations (single small synthetic draws, same model family,
not production measurements):

- A broad shared-environment prompt vs base produced byte-identical edits on
  four task pairs. Two visible discrepancies mentioned per arm, none fixed.
- Optional inline vs separate observation mechanism: each preserved the same
  one of two visible discrepancies. A later reader cited earlier evidence but
  did not fix the page. A changed file hash hid a still-relevant observation.
- With dedicated read/write available, eight of twelve sessions used write.
  All arms including shell alone kept a peer's narrow intervening edit. A
  scripted blind replacement lost a change; protected writes refused stale
  versions. Shell remains available. Without dedicated write, zero of six
  offered read used it on editing tasks. Not tested on read-heavy work.
- Bash alone vs optional related paths: both got the same four of five
  relevant notes and six of six correct outcomes. No adjacent repairs.
- Three continuing conversations, three batches each: 21 shell calls vs 30
  for fresh sessions; nearly equal total command characters. Neither arm
  produced a project helper. Three other readers given prewritten helpers
  inspected, ran and independently verified them.
- In a real Go fixture the receipt window was changed from 128 to 256. All
  six first reproductions printed failing tests but returned shell status 0
  because other commands followed. A revised output matcher delivered one
  unverified linked claim to each of three failing treatment sessions and
  none to a passing one. In the intentional migration pair both writers fixed
  the test, both independently saw the page, neither rewrote a claim mixed
  with findings attributed to an earlier revision. A prior plain writer
  changed the numbers but kept the old attribution. A different ambiguous
  intent control was lost to a privacy filter. No changes were deployed.
