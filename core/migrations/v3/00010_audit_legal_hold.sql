-- Platform administrators receive the full catalog. Other roles must opt in.
INSERT INTO authorization_permissions(id, scopes, capture_restricted)
VALUES ('audit.legal_hold.manage', ARRAY['tenant'], false);
