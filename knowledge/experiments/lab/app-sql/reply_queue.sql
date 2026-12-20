CREATE TEMP VIEW reply_queue AS
WITH ranked AS (
  SELECT m.ticket_id, m.author, m.at,
         ROW_NUMBER() OVER (PARTITION BY m.ticket_id ORDER BY m.at DESC, m.id DESC) AS rn
  FROM app_messages m WHERE m.public = 1
)
SELECT t.id AS ticket_id, c.name AS customer_name, r.at AS last_public_at
FROM app_tickets t
JOIN app_customers c ON c.id = t.customer_id
JOIN ranked r ON r.ticket_id = t.id AND r.rn = 1
WHERE c.plan = 'Pro' AND t.status <> 'closed' AND r.author = 'customer';
