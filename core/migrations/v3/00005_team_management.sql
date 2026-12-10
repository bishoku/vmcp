-- Access administration requires platform administrator identity. Only
-- teams.manage expands. Never promote an old mapping grant to team management.
CREATE TEMP TABLE retired_access ON COMMIT DROP AS
SELECT id FROM authorization_permissions WHERE id IN (
    'access.roles.read', 'access.roles.manage',
    'access.assignments.read', 'access.assignments.manage',
    'access.mappings.read', 'access.mappings.manage', 'access.evaluate'
);

UPDATE authorization_roles SET version = version + 1
WHERE id IN (
    SELECT role_id FROM authorization_role_permissions
    WHERE permission_id = 'teams.manage' OR permission_id IN (SELECT id FROM retired_access)
);

-- All retired permissions were tenant-only. Preserve mixed roles, mapping
-- links, disabled assignments and historical records.
UPDATE authorization_assignments a SET enabled = false, version = version + 1
WHERE a.enabled AND a.scope_kind = 'tenant'
  AND EXISTS (
      SELECT 1 FROM authorization_role_permissions rp
      WHERE rp.role_id = a.role_id AND rp.permission_id IN (SELECT id FROM retired_access)
  )
  AND NOT EXISTS (
      SELECT 1 FROM authorization_role_permissions rp
      JOIN authorization_permissions p ON p.id = rp.permission_id
      WHERE rp.role_id = a.role_id AND a.scope_kind = ANY(p.scopes)
        AND p.id NOT IN (SELECT id FROM retired_access)
  );

DELETE FROM authorization_role_permissions WHERE permission_id IN (SELECT id FROM retired_access);
DELETE FROM authorization_permissions WHERE id IN (SELECT id FROM retired_access);
