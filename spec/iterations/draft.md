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
- chose Manager's own line after the answer, naming the Process and the change, over a JSON result because the reply stays the text send always returned, and the line comes from Manager outside the teammate's answer, as the meter line does.
- chose keeping Actor messaging unavailable for a teammate the sender may not reach over a code and cause because it hides whether that Actor exists, as send did before.
- chose keeping list in a reply's tools over removing it because the ask named send, request, inbox and board, and list only shows who exists.
- chose counting a reply cut short by its sender's end at its measured usage over a gap that refuses its Actor for the day because the sender chose when it ended, not the teammate.
- chose listing a reply's engine with its sender's tool server only when that server lists itself over always because an echo worker or an external client lists nothing, and an engine that cannot be listed is killed at once.
- chose the meter line counting the sender's own task only over adding its teammates' usage because that was left out of scope, and trace shows the tree.
Meaning: Manager.login, Manager.session, Manager.show.
