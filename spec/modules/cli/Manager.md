# Manager

Purpose: Register and run Actors within each project. Report Actor status across the Manager home or for one selected project.
Owns:
- projects (teams and their Process histories)

## select

    select(actors, defaults, requested) -> Ok(selection) | Err(unknown)

Requires: none

Ensures:
- Uses the default start list for an empty request. Otherwise returns each requested Actor once in the order it first appears (AC-0001)
- Rejects the whole selection before registration if any Actor is unknown (AC-0002)

Stamp: 26f01eaa0d8f

## plan

    plan(project, team, actors) -> Ok(preview) | Err(conflict)
    reads   projects

Requires: none

Ensures:
- Previews the same registrations, starts, grants, pending restarts and conflicts as up without changing storage or workers (AC-0003)

Stamp: d1632066c34f

## run

    run(project, command, actors) -> Ok(status) | Err(reason)
    reads   projects
    changes projects

Requires: none

Ensures:
- Manages registrations and Processes in one project. Stops, restarts and shutdown preserve registrations and history and leave other projects running (AC-0004)
- Selecting another approved model for a new task keeps the same runner and workspace and assigns a new Process ID (AC-0008)
- A runner can mount a second checkout only for commands covered by an operator decision for that runner, project, engine, volume and access mode (AC-0009)
- A running model task sees its own measured usage and time left as the last item of each Manager tool result. External clients and manager call see none (AC-0011)
- A model task with a saved shell workspace starts on the Actor's own MEMORY.md notes as untrusted data, or on a line saying there are none yet. Only the model receives them. Other envelopes stay unchanged (AC-0013)
- A model task on a development copy leaves a record of its request, shell calls, answer and end, which later runs of the same instance read but cannot change (AC-0016)
- A failed task's result keeps its error code and adds a cause beside it: a fixed reason word, a place named only from the request's schema, or the failed Manager tool. Events, history, stats and the run record show the same cause
- What an engine itself said about a failed run, the end of its stderr and its error message, stays in a private file in the project's folder that only the operator's trace names
- A refused task's result names the broken rule beside its code in a fixed word. A refusal that hides whether something exists gives one word for the missing case and for another Actor's, project's or runner's

Stamp: 21731c712b91

## candidate

    candidate(project, id, file) -> Ok(handover) | Err(reason)
    reads   projects

Requires: none

Ensures:
- Writes the Git bundle of any candidate that a succeeded review recorded in the project's registry, whichever Actor or development project it came from, to file as a new file with mode 0600. Prints one JSON object with status succeeded, the candidate, its base commit and the bytes written (AC-0015)
- Reads the bundle's header itself, runs no Git on it and never prints the base commit's subject. No model or peer tool reaches it (AC-0015)
- Answers every refusal as one JSON object with status refused and one error code, and exits nonzero. A copy that fails answers status failed with write_failed and removes the partial file only while it is still the one Manager created (AC-0015)
- Answers invalid_request unless given exactly an id and a file, and registry_unavailable when the project or the Manager home cannot be read (AC-0015)
- Answers candidate_unavailable and writes nothing for a malformed, unknown or cleared id, or for a stored bundle that is not a private regular file with exactly the expected Git header (AC-0015)
- Answers file_invalid when file is not absolute and clean or its folder is missing or reached through a link, file_in_manager_home when it would sit inside the Manager home, and file_exists when anything, a link included, is already there (AC-0015)

Stamp: 3702b735dc0c

## show

    show(project, query) -> Ok(report) | Err(reason)
    reads   projects

Requires: none

Ensures:
- Reports idle and running Actors, registration details and recorded lifecycle events in the selected project without changing it (AC-0005)
- Plain manager ps lists Actors across unarchived projects in the Manager home. An explicit project or manager compose ps limits the report to that team (AC-0006)
- Reports model Actor state separately from task activity. An online Agent with no tasks is idle and occupies no task slots (AC-0007)
- Live stats show a running task's tokens, estimated cost, model calls, context size and limit, and deadline as partial. Totals, averages and peaks count only final counts, and a task that ended without them reports its tokens as missing (AC-0010)
- Inspect names the Claude CLI engine when an Actor's private profile selects it, without the profile's paths
- Inspect lists a model Actor's providers by name, account and model, and stats can group runs by provider, without private paths
- Inspect reports supports_candidate_handover for an Actor with separate instances, a persistent shell and a development project, and supports_session_capture when that Actor is also a model Actor (AC-0015)

Stamp: d7c4f227df3d

## login

    login(project, account) -> Ok(ready) | Err(reason)
    reads   projects

Requires: none

Ensures:
- Runs the account's own Docker Agent setup on the operator's terminal with the account's chatgpt subfolder as its config folder, and prints ready only when the sign-in file is there afterwards
- Passes the setup only TERM, LANG and the LC_ variables of the operator's environment, beside what every engine start gets
- Cleans the subfolder before and after the setup as before an engine start, and refuses with login_folder_unclean or connection_unsafe as such a start would
- Answers account_unknown for an account the project's connections do not define, and connection_invalid for one that is not a Docker Agent account a chatgpt/ provider names, running nothing
- Answers login_required when the setup ends without a sign-in, login_failed when it exits non-zero, keeping an earlier sign-in, and engine_unavailable when the engine cannot start

Stamp: f2ac9b98677a
