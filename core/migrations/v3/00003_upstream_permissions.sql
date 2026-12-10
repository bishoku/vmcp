-- Keep role IDs and assignments, including roles that become empty.
-- Never infer connection or execution rights from a retired permission.
DO $$
DECLARE
    retired constant text[] := ARRAY[
        'upstreams.credentials.update', 'upstreams.tls.update',
        'upstreams.identity_forwarding.update', 'upstreams.rest.manage',
        'upstreams.rest.preview'
    ];
BEGIN
    -- Invalidate stale role editors even when only a permission's meaning changes.
    UPDATE authorization_roles SET version = version + 1
    WHERE id IN (
        SELECT role_id FROM authorization_role_permissions
        WHERE permission_id = ANY(retired)
           OR permission_id IN ('upstreams.connection.update', 'upstreams.rest.execute')
    );

    DELETE FROM authorization_role_permissions rp USING authorization_roles r
    WHERE rp.role_id = r.id AND r.builtin AND r.slug = 'upstream-maintainer'
      AND rp.permission_id = 'upstreams.connection.update';

    DELETE FROM authorization_role_permissions WHERE permission_id = ANY(retired);
    DELETE FROM authorization_permissions WHERE id = ANY(retired);
END $$;
