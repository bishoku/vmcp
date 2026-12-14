-- Key by immutable upstream UUID. Management documents use portable slugs.
ALTER TABLE virtual_servers ADD COLUMN upstream_metadata jsonb NOT NULL DEFAULT '{}'
    CHECK (jsonb_typeof(upstream_metadata) = 'object');
