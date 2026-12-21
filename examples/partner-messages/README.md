# Two Manager terminals, one Actor network

Use distinct registered MCP Actors on a shared Manager network. No second
messaging system, shared chat history, daemon, or `manager up` is needed.
From the repository root, choose an unused project name and register the
[example](compose.yaml) once:

```sh
manager -p pair compose apply examples/partner-messages/compose.yaml
```

Open two live GoHand terminals using the same Manager home. They can have
different models or folders. Use `manager --chatgpt` for an existing Manager
sign-in, or `manager tui` for the folder's normal connection. In the partner
input of each terminal, enter its own command and review the grants:

| Terminal | Command |
| --- | --- |
| First | `/connect pair builder` |
| Second | `/connect pair reviewer` |

Confirm with **y**. Ask the builder: “List reachable Actors. Ask reviewer
whether an empty input should be rejected, and tell me the reply.”
When the other terminal shows **/reply**, open `/reply` to review the question.
With a draft, press Esc first. Press **y** for one model reply, **n** to
decline without a provider request, or Esc to defer. A terminal question
waits at most two minutes (less if the caller stops or times out). Incoming
questions do not interrupt the main conversation. The reply uses the
receiver's selected connection, without tools, local files, personal chat
history or automatic follow-on messages. It cannot inspect a diff unless the
sender includes it. Model calls may be billed. The caller's provider and saved
chat can see message text and replies. The registry records tool usage, not
message bodies. Only send content appropriate for the recipient.

The [Agentfile](Agentfile) grants **list** and **send**. This permits direct
messages to reachable Actors, including starting a model Actor reply without
additional sender approval. A terminal recipient still reviews incoming
questions. For operator approval on the sending side, use **list, request**
in a separate sender Agentfile instead of **list, send**. Use the existing
[permission commands](../../README.md#ask-before-messaging-a-teammate).
Only `send` recipients are discoverable. Ordinary stdio MCP clients don't
accept incoming questions. A second terminal cannot take an occupied name.
Add another identity, assignment and Actor to the same Compose file for each
additional terminal, then apply before connecting. Reconnect after revision
changes. Each messaging attachment is a foreground Actor Process.

`/connect off` disconnects. Changing model or session, restarting, or closing
the terminal also disconnects. `/team pair` is independent read-only status;
`/team off` does not disconnect messaging. Neither transfers personal Bash
access or provider credentials to another Actor. Live Bash itself still runs
as the OS user and is not a security sandbox.
