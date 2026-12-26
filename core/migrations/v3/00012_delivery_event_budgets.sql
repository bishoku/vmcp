-- Drain old writers before upgrading. Count encrypted bytes, including the
-- envelope. Session notification streams have no operation and no such budget.
ALTER TABLE mcp_operations
    ADD COLUMN event_count integer NOT NULL DEFAULT 0,
    ADD COLUMN event_bytes bigint NOT NULL DEFAULT 0;

UPDATE mcp_operations AS o
SET event_count = totals.events, event_bytes = totals.bytes
FROM (
    SELECT s.operation_id, count(*) AS events, sum(octet_length(e.payload)) AS bytes
    FROM mcp_streams s JOIN mcp_events e ON e.stream_id = s.id
    WHERE s.operation_id IS NOT NULL
    GROUP BY s.operation_id
) AS totals
WHERE o.id = totals.operation_id;
