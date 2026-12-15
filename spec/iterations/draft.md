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
Meaning: Manager.session.
