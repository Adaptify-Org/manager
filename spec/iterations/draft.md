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
Meaning: Manager.session.
