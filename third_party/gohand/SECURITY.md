# Security

## Reporting a vulnerability
**Do not report vulnerabilities in public issues.** Use GitHub's private reporting: the **Security** tab of
https://github.com/SARTHAK2511/GoHand, then **Report a vulnerability**. Include what you found, how to reproduce it
and the version or commit. This is a small volunteer project: expect an acknowledgement within a few days.
Problems in Microsoft Freehand itself belong to [that project](https://github.com/microsoft/FreeHand), not here.

## What counts
Like Freehand, GoHand has no sandbox: the model's commands run with the permissions of whoever started it, and
nothing asks before one runs. By design and out of scope: anything a command the model runs does, and the model being
steered by hostile content into running one.

In scope, for example: GoHand leaking API keys or OAuth tokens (logs, state files, error text, request headers sent to
the wrong host), executing code from a directory before the model asks for it, unsafe permissions on stored
credentials, or memory-safety/denial-of-service bugs in the SSE, JSON or WebSocket parsers.

Run it in a container for untrusted tasks. Never commit credentials; keys come from environment variables.
