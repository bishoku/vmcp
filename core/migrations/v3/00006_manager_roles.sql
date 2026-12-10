-- Preserve assignment identity, scope pins, capture restrictions and version.
ALTER TABLE authorization_assignments DROP CONSTRAINT authorization_assignments_role_id_fkey;
ALTER TABLE authorization_assignments RENAME COLUMN role_id TO role_ids;
ALTER TABLE authorization_assignments ALTER COLUMN role_ids TYPE uuid[] USING ARRAY[role_ids];

UPDATE authorization_roles SET version = version + 1 WHERE id IN
 (SELECT role_id FROM authorization_role_permissions WHERE permission_id = 'rest.import');
DELETE FROM authorization_role_permissions WHERE permission_id = 'rest.import';
DELETE FROM authorization_permissions WHERE id = 'rest.import';

-- Keep existing tenant-only grants unchanged, including dormant scoped grants.
INSERT INTO authorization_permissions(id, scopes, capture_restricted)
VALUES ('connections.test_draft', ARRAY['tenant','team','upstream','unmanaged'], false);

-- A conflicting custom slug must never receive builtin permissions.
DO $$
BEGIN
 IF EXISTS (SELECT 1 FROM authorization_roles WHERE slug IN ('upstream-manager','virtual-server-manager')) THEN
   RAISE EXCEPTION 'Reserved manager role slug already in use. Rename the conflicting custom role before upgrading.';
 END IF;
END $$;
INSERT INTO authorization_roles(slug,name,description,builtin) VALUES
 ('upstream-manager','Upstream Manager','Manage and delete upstreams, test connections, configure local audit settings and decide tool access requests.',true),
 ('virtual-server-manager','Virtual Server Manager','Manage and delete virtual servers, request tool access, publish tools and configure local audit settings.',true);

INSERT INTO authorization_role_permissions(role_id,permission_id)
SELECT r.id, unnest(ARRAY['audit.settings.read','audit.redaction.local.update','audit.redaction.preview','tool_grants.read'] ||
 CASE r.slug WHEN 'upstream-manager' THEN ARRAY[
 'teams.read','upstreams.create','upstreams.read','upstreams.update','upstreams.delete',
 'upstreams.activation.update','upstreams.connection.update','upstreams.test','connections.test_draft',
 'upstreams.catalog.read','upstreams.catalog.refresh','upstreams.invocation_security.read',
 'upstreams.invocation_security.manage','tool_grants.approve','tool_grants.reject','tool_grants.revoke']
 ELSE ARRAY['projects.read','virtual_servers.create','virtual_servers.read','virtual_servers.update',
 'virtual_servers.delete','virtual_servers.publication.update','virtual_servers.policy.update',
 'virtual_servers.client_features.update','tool_catalog.read','tool_grants.request'] END)
FROM authorization_roles r WHERE r.slug IN ('upstream-manager','virtual-server-manager');
