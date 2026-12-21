# Support export workspace

Read-only view of a support export: 8 customers (C01-C08), 24 tickets (T101-T124) and 96 messages (M001-M096). Every ID, timestamp, status and message body is copied exactly from the export. Nothing has been summarised, paraphrased or removed.

## Layout

- accounts/<customer_id>-<name>.md: one file per customer. Each has the customer's plan, then every ticket with its full conversation in time order. Internal agent notes (public=false) are labelled "INTERNAL NOTE".
- customers.tsv: one row per customer, with ticket counts by status and their ticket IDs.
- tickets.tsv: one row per ticket, with the customer name and plan, the message count, the first and last message times, and the latest public message.
- messages.tsv: every message in time order, with its ticket_id and customer_id. "visibility" is public or internal. It is the export's public field: true means public, false means internal.
- raw/: byte-for-byte copies of the original export files (customers.jsonl, tickets.jsonl, messages.jsonl). These are the source of truth.

## Finding things

- Search all files for an ID (C04, T112, M050) to find every place it appears.
- Open or pending tickets: filter the status column of tickets.tsv.
- The TSV files open in any spreadsheet program.

## Things to know about the data

- All timestamps are UTC and fall between 2026-11-01T00:00:00Z and 2026-11-02T04:15:00Z.
- Message IDs are numbered by ticket, not by time. Sort by the "at" column to see the order things happened.
- Each ticket has exactly 4 messages. The last one is always an internal "Flag for next shift." note.
- The export has no ticket creation or update times, no agent names, no assignees, no priorities and no contact details. This workspace cannot provide them.
- These fields are derived from the export, not stored in it: the ticket counts, first_message_at, last_message_at, last_public_author, last_public_body and the customer_id column in messages.tsv.
