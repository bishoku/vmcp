-- Control-plane only. No runtime config revision trigger.
CREATE TABLE management_mcp_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    version bigint NOT NULL DEFAULT 1,
    grants jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(grants) = 'object')
);
INSERT INTO management_mcp_settings DEFAULT VALUES;
