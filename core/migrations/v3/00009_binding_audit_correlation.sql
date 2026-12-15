ALTER TABLE identity_bindings ADD COLUMN audit_correlation jsonb NOT NULL DEFAULT '{}'
    CHECK (jsonb_typeof(audit_correlation) = 'object');

INSERT INTO authorization_permissions(id, scopes, capture_restricted)
VALUES ('identity_bindings.audit_correlation.update', ARRAY['tenant','team','project','virtual_server','unmanaged'], false);

INSERT INTO authorization_role_permissions(role_id, permission_id)
SELECT id, 'identity_bindings.audit_correlation.update' FROM authorization_roles
WHERE builtin AND slug = 'platform-operator';

UPDATE authorization_roles SET version = version + 1 WHERE builtin AND slug = 'platform-operator';
