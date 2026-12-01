-- +goose Up
ALTER TABLE agent_keys ADD COLUMN discovery_only boolean NOT NULL DEFAULT false,
 ADD CONSTRAINT discovery_key_digest CHECK (NOT discovery_only OR octet_length(key_hash) = 33);

-- +goose Down
-- Remove discovery credentials before reverting to a schema where rotation
-- would grant them full runtime access.
ALTER TABLE agent_keys ADD CONSTRAINT no_discovery_keys CHECK (NOT discovery_only);
ALTER TABLE agent_keys DROP CONSTRAINT discovery_key_digest, DROP COLUMN discovery_only;
