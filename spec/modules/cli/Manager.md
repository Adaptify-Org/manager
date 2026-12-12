# Manager

Purpose: Operate registered Actors in one project.
Owns:
- projects (teams and their Process histories)

## select

    select(actors, defaults, requested) -> Ok(selection) | Err(unknown)

Requires: none

Ensures:
- Uses the default start list when the request is empty. Otherwise returns the requested Actors once each in order or refuses an unknown Actor before registration

Stamp: c9cb81095a5a

## plan

    plan(project, team, actors) -> Ok(preview) | Err(conflict)
    reads   projects

Requires: none

Ensures:
- Previews the same registrations, starts, grants, pending restarts and conflicts as up without changing storage or workers

Stamp: bef15fb81885

## run

    run(project, command, actors) -> Ok(status) | Err(reason)
    reads   projects
    changes projects

Requires: none

Ensures:
- Controls Processes and registrations for a single project, preserving history across stops, restarts and shutdown

Stamp: db361a179f5f

## show

    show(project, query) -> Ok(report) | Err(reason)
    reads   projects

Requires: none

Ensures:
- Reports Actor status, registration details and recorded lifecycle events in the selected project

Stamp: 7305b83ad1f0
