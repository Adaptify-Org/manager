-- Synthetic help desk only. One viewer, represented by the allowed account set.
CREATE TABLE customers(id TEXT PRIMARY KEY, name TEXT, plan TEXT);
CREATE TABLE tickets(id TEXT PRIMARY KEY, customer_id TEXT REFERENCES customers, status TEXT, subject TEXT);
CREATE TABLE messages(id TEXT PRIMARY KEY, ticket_id TEXT REFERENCES tickets, author TEXT, at TEXT, public INTEGER, body TEXT);
CREATE INDEX history ON messages(ticket_id, public, at DESC, id DESC);
CREATE TABLE allowed(customer_id TEXT PRIMARY KEY REFERENCES customers);

CREATE VIEW app_customers AS
SELECT c.id, c.name, c.plan FROM customers c JOIN allowed a ON a.customer_id = c.id;
CREATE VIEW app_tickets AS
SELECT t.id, t.customer_id, t.status FROM tickets t JOIN app_customers c ON c.id = t.customer_id;
CREATE VIEW app_messages AS
SELECT m.id, m.ticket_id, m.author, m.at, m.public
FROM messages m JOIN app_tickets t ON t.id = m.ticket_id;
