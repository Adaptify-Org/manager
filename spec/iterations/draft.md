# Iteration draft -- feature/terminal-mode

Adds: none.
Born: none.
Supersedes: none.
Retires: none.
Renames: none.
Never: none new.
Decisions:
- chose an instruction that names `$MANAGER_NOTES` for a run with a host shell, on either engine, over the one instruction every run shared because that one names `$HOME/MEMORY.md`, the operator's own home there, so the notes went where Manager never reads them.
- chose leaving a process that outlives its command's leader after the tool server died over killing its group by id because once the leader has ended and been reaped nothing proves the group is still that command's.
- chose a theme on a terminal only, with standard output and standard error both terminals, NO_COLOR unset and TERM not dumb, and --plain to turn it off, over a flag to turn it on because the operator at a terminal asked for it, and scripts and tests read the plain output byte for byte.
- chose the terminal's own 16 colours, bold and dim over colours of our own because those follow a light or a dark terminal without asking it anything, and need no dependency.
- chose dim for code spans and fenced blocks over a colour of their own because green, red and amber mean only ok, error and warning, and the accent only what the person acts on.
- chose rendering the answer's Markdown a line at a time, once the line is complete, over the whole answer at its end because the answer keeps streaming, and a whole line is the least that tells a heading, a fence or a span.
- chose a footer of the meter's numbers on one dim line, with the cost still marked est, over the meter line because the meter's words are there for scripts, and the cost is an estimate from list prices.
- chose hiding the shell's tool name in a recorded run over its own line because each command's line already shows the call, and a call without a record keeps its name's line.
- chose amber for a notice that the conversation was lost or ended over red because the session goes on and only its next turn starts over, and red is the turn's own failure, which follows on its own line.
- chose showing a themed command and answer as written, a tab and a backslash kept and any other control character in reverse video in caret notation, over the escapes and doubled backslashes of the plain output because the operator reads and copies them, and the face alone tells a control character from the model's text.
- chose measuring a line in terminal columns with a small table of wide characters from Unicode's East Asian width, emoji among them, and combining marks as none, over a new dependency because the table erring wide only cuts a line a column early.
- chose following connection_requires_version_3 with the rewrite and the README heading in text for a person, through the one map from a refusal to what to do next, over a new code or a cause in JSON because the code already names the refusal, an application keeps reading it unchanged, and the operator at a terminal learned only the word.
- chose a teammate with a shell working on a message through send over a separate tool to start one because the operator said "subagent should just be agent to agent communication through manager", and it adds no tool, grant or way to reach an Actor.
- chose a reply's copy from the sender, the teammate, the project and the thread, under the tag manager-send-v1, over a request's workspace_id because the copy follows who asks and on what, and no message can name another sender's copy.
- chose the sender's task's project, else the teammate's only one, else a refusal that names them, over a guess because a copy of the wrong project does work no one asked for.
- chose Manager's own line first in every reply of a teammate with a shell, as its own item, naming who answered, its Process, its thread and its change, over a line after the answer only when the copy changed because the answer's text can read like Manager's line, and only a place cannot be forged.
- chose the Process and the change on each send's line in text mode, from the sender's record, over nothing because the operator's view must not depend on what a teammate writes, and the theme shows a change by its first 12 digits so the line fits.
- chose keeping Actor messaging unavailable for a teammate the sender may not reach over a code and cause because it hides whether that Actor exists, as send did before.
- chose keeping list in a reply's tools over removing it because the ask named send, request, inbox and board, and list only shows who exists.
- chose counting at its measured usage only a reply whose Process records that its sender's end stopped it over inferring that from a sender and an end of stopped or exited because a crash that recovery finds and a manager stop by anyone end a reply the same way.
- chose a forced stop marking its runs' replies before the kill, waiting at most a second for the registry, over no record because a reply killed with its sender would fail closed, and an operator who ends Manager must not wait on a lock.
- chose marking every reply the registry still shows active, one whose engine had just finished and waited to write its end included, over telling those apart because the forced end keeps Manager from writing either's end, only the operator forces it, and each loses at most one model call's usage.
- chose recording the boot in each listed entry and sparing an entry from another boot or naming none over the start time alone because Linux counts a start time in ticks since boot, so after a reboot a new process can match a stale entry by id and start time.
- chose kern.bootsessionuuid on macOS over kern.boottime because a UUID drawn at each boot names one boot exactly, and a boot time is a reading of a clock that can be set.
- chose refusing a command whose entry cannot record the boot over listing it without one because no reader would then end its group, and a second Ctrl-C must.
- chose ending a text session's turn on SIGHUP or SIGTERM as a second Ctrl-C does over the stop of a first Ctrl-C because before it a closed terminal left the engine and its teammates running in process groups of their own, and no one is left to wait for a slow stop.
- chose recovery killing the groups an abandoned Process listed, with the kill list's start-time check, over leaving them because a killed Manager stops nothing itself, and the check spares any group whose leader changed.
- chose telling a teammate with a shell that the message is a teammate's request to carry out within its own role and grants over treating the message as data because a brief is work to do, and only what it quotes from files or other agents stays data.
- chose listing a reply's engine with its sender's tool server only when that server lists itself over always because an echo worker or an external client lists nothing, and an engine that cannot be listed is killed at once.
- chose the meter adding, apart from the sender's own numbers, the replies under its turn at any depth, at least for a reply without a final reading and the cost for how many report it, over the sender's alone because a turn that sent coders showed cents while its cost sat in trace, and over folding them in because the context and cache share are the sender's.
- chose a line of its own for the teammates in the themed footer over the footer's one line because beside the sender's ordinary numbers, about 65 columns, they would pass 100.
- chose telling the agent after the first command's answer and the application in a `copy` field of the result when a regular copy stays behind its branch over staying silent because the copy can sit days behind with one local commit, and only Manager knows it.
- chose five words for why a copy stays, `local_changes`, `other_refs`, `diverged`, `move_leftover` and `unproven`, over one word per check because each asks a different action, and a word resting on a `.git/FETCH_HEAD` that differs from Manager's own record would trust what a command wrote.
- chose a `refs` line from the move's script over its failure for a detached HEAD, a stash or another ref because the move still needs exactly what it needed, and the reason can then be told apart from an error.
- chose naming no copy when Manager holds no record of its commit over a guess because `base` is what `$MANAGER_BASE` gives, and such a copy has none.
- chose moving a copy whose content is the tree of a commit the branch holds after the copy's commit over only its start or a recorded candidate because a squash of a candidate holds that content under another commit, a capture carries only content, and the copy otherwise stayed behind for good.
- chose reading at most the branch's newest 10,000 commits for that tree, and `unproven` past them, over an unbounded walk because each costs Git about 90 bytes to print, so the bound stays under 1 MiB, and a copy further behind loses nothing by staying.
- chose leaving a teammate's kept copy on its own Process, as `copy` in its result and trace, over Manager's first line or the answer because the first line says what the sender must read before the answer, and the teammate's own shell answer already tells it.
- chose resolving a sent change only among replies to the same sender Actor over a lookup across senders or per sender instance because a lead's next turn is a new Process, the copy already belongs to sender, recipient, project and thread, and no sender may read another's change.
- chose an internal review with checks none for a sent change, its source rule lifted only for that sender, over a new kind of handoff because the review path already stages, checks the source and records a candidate, and an application's review of a reply stays refused.
- chose `handoff_unavailable` with a cause per refusal of a sent change over new codes because the review path answers that code already, and the cause and next step tell the sender what to change.
- chose a thread on a sent change naming only the reply's instance over a review copy that continues because the review path makes a fresh copy for each review and holds no continuity to keep.
- chose giving a host-shell sender the command that takes a candidate in Manager's first line over the send tool's description because the line holds the exact candidate when there is one, and the description is the same for every send.
- chose the command carrying `MANAGER_HOME`, this executable and the project's flag as the session named it, recorded when the session starts, over the bare `manager candidate` because a host shell's commands never get `MANAGER_HOME`, and a folder's project needs its file's path, which Manager otherwise never keeps.
Meaning: Manager.login, Manager.session, Manager.show.
