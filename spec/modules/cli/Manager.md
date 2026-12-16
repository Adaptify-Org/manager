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
- A request chooses a model, and an account of its provider, for a new task on the same instance and workspace with a new Process ID. A model no approved account serves, or whose account is signed out, is refused with model_unavailable before a Process exists (AC-0017)
- An instance can mount a second checkout only for commands covered by an operator decision for that instance, project, account, model, volume and access mode (AC-0009)
- A running model task sees its own measured usage and time left as the last item of each Manager tool result. External clients and manager call see none (AC-0011)
- A model task with a saved shell workspace starts on the Actor's MEMORY.md notes, or a line saying there are none yet, as untrusted data only the model gets. On a development copy it leaves a record of its request, shell calls, answer and end that later runs of the instance read but cannot change (AC-0013, AC-0016)
- A failed or refused task's result keeps its code and adds a cause: a fixed reason word, a place named only from the request's schema, the failed Manager tool or the account checked. A refusal that hides whether something exists shares one word. Events, history, stats and the run record show it
- What an engine itself said about a failed run, the end of its stderr and its error message, stays in a private file in the project's folder that only the operator's trace names
Stamp: 6ae8a2d5ef33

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
- Inspect names the Claude CLI engine when an Actor's private profile selects it, without the profile's paths. Under --check, inspect and ps follow connection_requires_version_3 with what to do
- Inspect lists a model Actor's accounts by name and provider in the operator's order, each with its readiness under --check, and stats group runs by account and model, without private paths. The Actor's readiness reads the account of its own model, so another signed-out account never blocks it.
- Inspect reports supports_candidate_handover for an Actor with separate instances, a persistent shell and a development project, and supports_session_capture when that Actor is also a model Actor (AC-0015)

Stamp: 44c64720f705

## session

    session(project, actor, turns) -> Ok(answers) | Err(reason)
    reads   projects
    changes projects

Requires: none

Ensures:
- Holds one conversation with a model Actor, each turn a task with its own Process. In text mode Ctrl-C ends the running turn and keeps the conversation; with --resume it says the turn runs in the detached session and names manager stop. With none running it ends the conversation
- In text mode a second Ctrl-C, SIGHUP or SIGTERM during a turn kills the engine's process group, Manager's tool server and each command group the server lists, says only what it killed and what no signal reaches, and exits 130, 129 or 143. A run's end kills any command group its tool server left
- In text mode shows on standard error each shell command a recorded run starts, its exit, and one meter line after every turn that ran. A JSON client's events stay as before, and standard output too unless a terminal without NO_COLOR, TERM=dumb or --plain shows the theme
- In text mode shows every field of a permission prompt, and unthemed commands and exits, with each control character as an escape and a backslash doubled; the theme uses caret notation. A line answers a prompt only if it arrives while the prompt is on screen, and no prompt starts for a cancelled turn
- In text mode --model and --account choose the model and the account of every turn. Each message a turn sends shows as one line from the sender's record: teammate, thread, how its reply ended, Process and change. That teammate's permission requests prompt in the session, naming who asks
- Runs an Actor whose private connection grants host_shell only in the operator's foreground text session: each shell command runs as the operator through the operator's login shell, in the folder the session started in, with its run record and notes under the Manager home
- Refuses such an Actor on every application route with host_shell_refused and a reason before anything starts, and a text session says what to do instead, as after connection_requires_version_3. It does not check that a person is typing

Stamp: 6e9672ac0836

## login

    login(project, account) -> Ok(ready) | Err(reason)
    reads   projects

Requires: none

Ensures:
- Runs the account's own Docker Agent setup on the operator's terminal with the account's chatgpt subfolder as its config folder, and prints ready only when the sign-in file is there afterwards
- Passes the setup only TERM, LANG and the LC_ variables of the operator's environment, beside what every engine start gets
- Cleans the subfolder before and after the setup as before an engine start, and refuses with login_folder_unclean or connection_unsafe as such a start would
- Answers account_unknown for an account the project's connections do not define, and connection_invalid for one that is not a Docker Agent account of provider chatgpt, running nothing
- Answers login_required when the setup ends without a sign-in, login_failed when it exits non-zero, keeping an earlier sign-in, and engine_unavailable when the engine cannot start
- Follows connection_requires_version_3 with what to do, as connection check does: rewrite the private connections file in the version 3 form docs/reference.md shows

Stamp: f1ebcf0624a0
