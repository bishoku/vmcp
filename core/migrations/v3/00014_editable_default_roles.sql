-- Keep all assignments, grants and IDs. Invalidate pre-upgrade role editors.
UPDATE authorization_roles SET builtin = false, version = version + 1 WHERE builtin;
