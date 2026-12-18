-- Run as the database owner after migrations. Provision LOGIN roles and TLS
-- credentials separately; never grant application roles membership in owner.
CREATE ROLE vmcp_audit_query NOLOGIN;
CREATE ROLE vmcp_audit_export NOLOGIN;
CREATE ROLE vmcp_audit_retention NOLOGIN;
GRANT USAGE ON SCHEMA public TO vmcp_audit_query, vmcp_audit_export, vmcp_audit_retention;
-- Export startup verifies the dedicated database identity. INSERT defaults use
-- vmcp_tenant_id(), which runs with the caller's identity-table privileges.
GRANT SELECT ON vmcp_schema,tenant_runtime_identity TO vmcp_audit_export;
GRANT SELECT ON tenants TO vmcp_audit_export;
GRANT SELECT ON audit_events TO vmcp_audit_query, vmcp_audit_export, vmcp_audit_retention;
GRANT SELECT,INSERT,UPDATE ON audit_export_state,audit_deliveries TO vmcp_audit_export;
GRANT SELECT ON audit_export_state,audit_deliveries,audit_legal_holds TO vmcp_audit_retention;
-- PostgreSQL 17 MAINTAIN permits SHARE locking while preserving read-only hold data.
GRANT MAINTAIN ON audit_legal_holds TO vmcp_audit_retention;
GRANT DELETE ON audit_events TO vmcp_audit_retention;
-- The gateway's separately provisioned application LOGIN role needs INSERT on
-- audit_events plus USAGE on audit_events_id_seq, not UPDATE/DELETE on audit_events.
-- Retention SELECT FOR UPDATE also needs UPDATE on at least one audit_events
-- column in PostgreSQL; isolate this privilege to the retention role.
GRANT UPDATE(id) ON audit_events TO vmcp_audit_retention;
-- For placement via the control plane, grant its restricted login separately:
-- GRANT INSERT ON audit_legal_holds TO <control_plane_login>;
-- Reserve hold removal for the DBA and consumer administration for a privileged operator.

-- Payload tables remain separate from metadata query access.
GRANT SELECT ON audit_settings TO vmcp_audit_export;
GRANT SELECT ON audit_payloads TO vmcp_audit_export, vmcp_audit_retention;
GRANT DELETE ON audit_payloads TO vmcp_audit_retention;
GRANT UPDATE(event_id) ON audit_payloads TO vmcp_audit_retention;

-- Snapshot provenance is metadata; query identities still receive no payloads.
GRANT SELECT ON audit_access_contexts,audit_access_domains,audit_resource_epochs TO vmcp_audit_query;
-- The gateway inserts domains and optional encrypted payloads. It needs
-- SELECT(event_id,tenant_id,access_class,replay_digest) on audit_events for
-- RETURNING, epoch validation and conflict checks, plus access to the tenant,
-- revision and epoch tables. audit_access_contexts is a read projection.
-- Never grant the writer UPDATE or DELETE on journal evidence.
