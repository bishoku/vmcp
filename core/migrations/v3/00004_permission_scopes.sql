-- Only disable assignments that lose their last applicable permission.
CREATE TEMP TABLE previously_applicable ON COMMIT DROP AS
SELECT DISTINCT a.id FROM authorization_assignments a
JOIN authorization_role_permissions rp ON rp.role_id = a.role_id
JOIN authorization_permissions p ON p.id = rp.permission_id
WHERE a.enabled AND a.scope_kind = ANY(p.scopes);

-- Narrow only the catalog. Preserve role membership, principals and scope pins.
UPDATE authorization_permissions SET scopes = CASE
    WHEN id = 'teams.manage' THEN ARRAY['tenant']
    WHEN id IN ('projects.read','projects.manage') THEN ARRAY['tenant','team','project']
    WHEN id = 'upstreams.create' THEN ARRAY['tenant','team','unmanaged']
    WHEN id = 'virtual_servers.create' THEN ARRAY['tenant','team','project','unmanaged']
    WHEN id = 'tool_grants.request' THEN ARRAY['tenant','team','project','virtual_server','unmanaged']
    ELSE ARRAY['tenant','team','upstream','unmanaged']
END
WHERE id IN ('teams.manage','projects.read','projects.manage','upstreams.create',
    'virtual_servers.create','tool_grants.request','tool_grants.approve',
    'tool_grants.reject','tool_grants.revoke');

-- Leave unrelated assignments (including intentionally empty legacy roles) alone.
UPDATE authorization_assignments a SET enabled = false, version = version + 1
WHERE a.id IN (SELECT id FROM previously_applicable) AND NOT EXISTS (
    SELECT 1 FROM authorization_role_permissions rp
    JOIN authorization_permissions p ON p.id = rp.permission_id
    WHERE rp.role_id = a.role_id AND a.scope_kind = ANY(p.scopes)
);
