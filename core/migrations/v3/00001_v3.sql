-- v3 installation only. Run through the transactional vMCP migrator.
-- Refuse an occupied database even when this file is applied directly.
-- One statement also prevents partial installation in clients that continue
-- after a statement error.
DO $install$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_catalog.pg_class c
        JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
        WHERE c.relkind IN ('r','p','f') AND n.nspname !~ '^pg_'
          AND n.nspname <> 'information_schema'
    ) THEN
        RAISE EXCEPTION 'vMCP v3 requires an empty database and cannot be installed over v2. Create a separate database.';
    END IF;

CREATE TABLE vmcp_schema (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    major integer NOT NULL CHECK (major = 3),
    baseline integer NOT NULL DEFAULT 9 CHECK (baseline = 9),
    version integer NOT NULL CHECK (version > 0)
);

-- Tenant identity supplies defaults for audit and authorization records.
CREATE TABLE tenant_runtime_identity (
    singleton boolean DEFAULT true NOT NULL,
    tenant_id text NOT NULL,
    CONSTRAINT tenant_runtime_identity_singleton_check CHECK (singleton)
);

CREATE FUNCTION vmcp_tenant_id() RETURNS text
    LANGUAGE sql STABLE
    AS $$ SELECT tenant_id FROM tenant_runtime_identity WHERE singleton $$;

CREATE TABLE admin_tokens (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    tenant_id uuid NOT NULL,
    slug text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    scope text NOT NULL,
    token_hash bytea NOT NULL,
    token_prefix text NOT NULL,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    last_used_at timestamp with time zone,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT admin_tokens_scope_check CHECK ((scope = ANY (ARRAY['admin'::text, 'read'::text])))
);

CREATE TABLE admission_settings (
    singleton boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    settings jsonb NOT NULL,
    CONSTRAINT admission_settings_singleton_check CHECK (singleton)
);

CREATE TABLE agent_key_servers (
    agent_key_id uuid NOT NULL,
    virtual_server_id uuid NOT NULL
);

CREATE TABLE agent_keys (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    tenant_id uuid NOT NULL,
    slug text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    key_hash bytea NOT NULL,
    key_prefix text NOT NULL,
    ip_allowlist text[] DEFAULT '{}'::text[] NOT NULL,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    rate_limit_per_minute integer,
    audit_correlation jsonb DEFAULT '{}'::jsonb NOT NULL,
    discovery_only boolean DEFAULT false NOT NULL,
    CONSTRAINT agent_keys_rate_limit_per_minute_check CHECK ((rate_limit_per_minute > 0)),
    CONSTRAINT discovery_key_digest CHECK (((NOT discovery_only) OR (octet_length(key_hash) = 33)))
);

CREATE TABLE audit_access_domains (
    event_id uuid NOT NULL,
    domain_kind text NOT NULL,
    resource_kind text NOT NULL,
    resource_id uuid NOT NULL,
    project_id uuid,
    owner_team_id uuid,
    epoch_id uuid NOT NULL,
    CONSTRAINT audit_access_domains_domain_kind_check CHECK ((domain_kind = ANY (ARRAY['consumer'::text, 'provider'::text, 'target'::text]))),
    CONSTRAINT audit_access_domains_resource_kind_check CHECK ((resource_kind = ANY (ARRAY['upstream'::text, 'virtual_server'::text])))
);

CREATE TABLE audit_deliveries (
    consumer text NOT NULL,
    event_id uuid NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    next_attempt timestamp with time zone DEFAULT now() NOT NULL,
    lease_until timestamp with time zone,
    lease_token uuid,
    delivered_at timestamp with time zone,
    envelope bytea,
    CONSTRAINT audit_deliveries_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'leased'::text, 'delivered'::text, 'dead'::text])))
);

CREATE TABLE audit_events (
    -- Keep fixed-width fields together to limit alignment padding.
    -- Readers and writers name columns explicitly. See benchmark/audit/COLUMNS.md.
    event_id uuid DEFAULT gen_random_uuid() NOT NULL,
    operation_id uuid,
    request_id uuid,
    parent_operation_id uuid,
    id bigint NOT NULL,
    config_revision bigint DEFAULT 0 NOT NULL,
    policy_revision bigint DEFAULT 0 NOT NULL,
    ts timestamp with time zone DEFAULT now() NOT NULL,
    step_detail jsonb,
    duration_ms integer DEFAULT 0 NOT NULL,
    redactions integer DEFAULT 0 NOT NULL,
    schema_version integer DEFAULT 1 NOT NULL,
    payload_original_bytes integer DEFAULT 0 NOT NULL,
    payload_stored_bytes integer DEFAULT 0 NOT NULL,
    payload_redactions integer DEFAULT 0 NOT NULL,
    virtual_server text NOT NULL,
    agent_key text,
    client_ip text,
    method text NOT NULL,
    tool text,
    upstream text,
    status text NOT NULL,
    reason text,
    subject text,
    trace_id text DEFAULT ''::text NOT NULL,
    actor_type text DEFAULT ''::text NOT NULL,
    actor_id text DEFAULT ''::text NOT NULL,
    issuer text DEFAULT ''::text NOT NULL,
    action text DEFAULT ''::text NOT NULL,
    target text DEFAULT ''::text NOT NULL,
    stage text DEFAULT 'event'::text NOT NULL,
    tenant_id text DEFAULT vmcp_tenant_id() NOT NULL,
    audit_mode text DEFAULT 'legacy'::text NOT NULL,
    scope text DEFAULT ''::text NOT NULL,
    boundary text DEFAULT ''::text NOT NULL,
    direction text DEFAULT ''::text NOT NULL,
    payload_state text DEFAULT 'disabled'::text NOT NULL,
    conversation_id text DEFAULT ''::text NOT NULL,
    root_conversation_id text DEFAULT ''::text NOT NULL,
    turn_id text DEFAULT ''::text NOT NULL,
    conversation_group_id text DEFAULT ''::text NOT NULL,
    correlation_status text DEFAULT ''::text NOT NULL,
    access_class text NOT NULL DEFAULT 'legacy',
    access_origin text NOT NULL DEFAULT '',
    -- Internal replay evidence survives payload expiry and key rotation.
    replay_digest bytea CHECK (octet_length(replay_digest)=32),
    CONSTRAINT audit_event_access CHECK (
        (access_class='legacy' AND access_origin='') OR
        (access_class IN ('resource','tenant') AND access_origin<>'' AND config_revision>0)
    ),
    CONSTRAINT audit_events_lifecycle_check CHECK ((((stage <> ALL (ARRAY['admission'::text, 'outcome'::text])) OR ((operation_id IS NOT NULL) AND (request_id IS NOT NULL))) AND ((stage <> 'admission'::text) OR (status = 'started'::text)) AND ((stage <> 'outcome'::text) OR (status <> 'started'::text)) AND (schema_version > 0))),
    CONSTRAINT audit_events_stage_check CHECK ((stage = ANY (ARRAY['event'::text, 'admission'::text, 'outcome'::text, 'mutation'::text]))),
    CONSTRAINT audit_events_status_check CHECK ((status = ANY (ARRAY['started'::text, 'ok'::text, 'tool_error'::text, 'error'::text, 'denied'::text])))
);

-- Read projection for evidence inspection. There is no second context row.
CREATE VIEW audit_access_contexts AS
SELECT event_id, tenant_id, 1 AS context_version, access_class AS classification,
       access_origin AS origin, config_revision AS operation_config_revision,
       'verified'::text AS provenance_state
FROM audit_events WHERE access_class <> 'legacy';

ALTER TABLE audit_events ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME audit_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE audit_export_state (
    consumer text NOT NULL,
    last_event_id bigint DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    active boolean DEFAULT true NOT NULL,
    include_payload boolean DEFAULT false NOT NULL
);

CREATE TABLE audit_legal_holds (
    event_id uuid NOT NULL,
    reason text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE audit_payloads (
    event_id uuid NOT NULL,
    tenant_id text DEFAULT vmcp_tenant_id() NOT NULL,
    ciphertext bytea NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE audit_resource_epochs (
    epoch_id uuid DEFAULT gen_random_uuid() NOT NULL,
    tenant_id text DEFAULT vmcp_tenant_id() NOT NULL,
    resource_kind text NOT NULL,
    resource_id uuid NOT NULL,
    project_id uuid,
    owner_team_id uuid,
    start_revision bigint NOT NULL,
    end_revision bigint,
    CONSTRAINT audit_resource_epochs_check CHECK (((end_revision IS NULL) OR (end_revision >= start_revision))),
    CONSTRAINT audit_resource_epochs_resource_kind_check CHECK ((resource_kind = ANY (ARRAY['upstream'::text, 'virtual_server'::text]))),
    CONSTRAINT audit_resource_epochs_start_revision_check CHECK ((start_revision > 0))
);

CREATE TABLE audit_settings (
    singleton boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    settings jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT audit_settings_singleton_check CHECK (singleton)
);

CREATE TABLE authorization_assignments (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    role_id uuid NOT NULL,
    principal_kind text,
    issuer text DEFAULT ''::text NOT NULL,
    principal_id text,
    mapping_id uuid,
    scope_kind text NOT NULL,
    scope_id uuid,
    epoch_id uuid,
    owner_team_id uuid,
    capture_scopes text[] DEFAULT '{}'::text[] NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT authorization_assignments_capture_scopes_check CHECK ((capture_scopes <@ ARRAY['virtual'::text, 'upstream'::text, 'control'::text, 'reads'::text, 'system'::text, 'omni'::text, 'omni_diagnostics'::text, 'omni_embedding'::text, 'omni_rerank'::text])),
    CONSTRAINT authorization_assignments_check CHECK ((((mapping_id IS NOT NULL) AND (principal_kind IS NULL) AND (principal_id IS NULL) AND (issuer = ''::text)) OR ((mapping_id IS NULL) AND (principal_kind IS NOT NULL) AND (principal_id IS NOT NULL) AND (principal_id <> ''::text) AND (((principal_kind = 'oidc'::text) AND (issuer <> ''::text)) OR ((principal_kind = 'control_token'::text) AND (issuer = ''::text)))))),
    CONSTRAINT authorization_assignments_check1 CHECK ((((scope_kind = ANY (ARRAY['tenant'::text, 'unmanaged'::text])) AND (scope_id IS NULL) AND (epoch_id IS NULL) AND (owner_team_id IS NULL)) OR ((scope_kind <> ALL (ARRAY['tenant'::text, 'unmanaged'::text])) AND (scope_id IS NOT NULL)))),
    CONSTRAINT authorization_assignments_principal_kind_check CHECK ((principal_kind = ANY (ARRAY['oidc'::text, 'control_token'::text]))),
    CONSTRAINT authorization_assignments_scope_kind_check CHECK ((scope_kind = ANY (ARRAY['tenant'::text, 'unmanaged'::text, 'team'::text, 'project'::text, 'upstream'::text, 'virtual_server'::text]))),
    CONSTRAINT authorization_assignments_version_check CHECK ((version > 0))
);

CREATE TABLE authorization_mappings (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    issuer text NOT NULL,
    principal_kind text NOT NULL,
    conditions jsonb NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    name text DEFAULT ''::text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    CONSTRAINT authorization_mappings_conditions_check CHECK (((jsonb_typeof(conditions) = 'array'::text) AND (jsonb_array_length(conditions) > 0))),
    CONSTRAINT authorization_mappings_description_check CHECK ((octet_length(description) <= 4000)),
    CONSTRAINT authorization_mappings_issuer_check CHECK ((issuer <> ''::text)),
    CONSTRAINT authorization_mappings_name_check CHECK ((octet_length(name) <= 200)),
    CONSTRAINT authorization_mappings_principal_kind_check CHECK ((principal_kind = 'oidc'::text)),
    CONSTRAINT authorization_mappings_version_check CHECK ((version > 0))
);

CREATE TABLE authorization_permissions (
    id text NOT NULL,
    scopes text[] NOT NULL,
    capture_restricted boolean DEFAULT false NOT NULL,
    CONSTRAINT authorization_permissions_scopes_check CHECK ((cardinality(scopes) > 0))
);

CREATE TABLE authorization_role_permissions (
    role_id uuid NOT NULL,
    permission_id text NOT NULL
);

CREATE TABLE authorization_roles (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    builtin boolean DEFAULT false NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT authorization_roles_name_check CHECK ((name <> ''::text)),
    CONSTRAINT authorization_roles_slug_check CHECK ((slug <> ''::text)),
    CONSTRAINT authorization_roles_version_check CHECK ((version > 0))
);

CREATE TABLE authorization_state (
    singleton boolean DEFAULT true NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    CONSTRAINT authorization_state_revision_check CHECK ((revision > 0)),
    CONSTRAINT authorization_state_singleton_check CHECK (singleton)
);

CREATE TABLE browser_sessions (
    id text NOT NULL,
    subject text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone,
    issuer text DEFAULT ''::text NOT NULL,
    model_version integer DEFAULT 0 NOT NULL,
    session_ciphertext bytea,
    CONSTRAINT browser_session_model CHECK ((((model_version = 0) AND (session_ciphertext IS NULL)) OR ((model_version = 1) AND (issuer <> ''::text) AND (session_ciphertext IS NOT NULL)))),
    CONSTRAINT browser_sessions_model_version_check CHECK ((model_version = ANY (ARRAY[0, 1])))
);

CREATE TABLE config_revision (
    id boolean DEFAULT true NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    CONSTRAINT config_revision_id_check CHECK (id)
);

CREATE TABLE identity_binding_servers (
    binding_id uuid NOT NULL,
    virtual_server_id uuid NOT NULL
);

CREATE TABLE identity_bindings (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    tenant_id uuid NOT NULL,
    slug text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    conditions jsonb NOT NULL,
    ip_allowlist text[] DEFAULT '{}'::text[] NOT NULL,
    rate_limit_per_minute integer,
    enabled boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT identity_bindings_rate_limit_per_minute_check CHECK ((rate_limit_per_minute > 0))
);

CREATE TABLE invocation_dispatches (
    operation_id text NOT NULL,
    binding_hash text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE invocation_security (
    singleton boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    ciphertext bytea,
    CONSTRAINT invocation_security_singleton_check CHECK (singleton)
);

CREATE TABLE mcp_client_notifications (
    session_id text NOT NULL,
    roots_revision bigint DEFAULT 0 NOT NULL
);

CREATE TABLE mcp_discovery_requests (
    upstream_id uuid NOT NULL,
    requested_at timestamp with time zone DEFAULT now() NOT NULL,
    lease_owner uuid,
    lease_until timestamp with time zone
);

CREATE TABLE mcp_events (
    seq bigint NOT NULL,
    id uuid NOT NULL,
    stream_id uuid NOT NULL,
    payload bytea NOT NULL,
    terminal boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT mcp_events_payload_check CHECK ((octet_length(payload) <= 10486000))
);

CREATE SEQUENCE mcp_events_seq_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE mcp_events_seq_seq OWNED BY mcp_events.seq;

CREATE TABLE mcp_operations (
    id uuid NOT NULL,
    session_id text NOT NULL,
    client_request_id text NOT NULL,
    principal_hash bytea NOT NULL,
    virtual_server text NOT NULL,
    fence uuid NOT NULL,
    lease_until timestamp with time zone NOT NULL,
    cancelled boolean DEFAULT false NOT NULL,
    state text DEFAULT 'running'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT mcp_operations_client_request_id_check CHECK ((octet_length(client_request_id) <= 1024)),
    CONSTRAINT mcp_operations_state_check CHECK ((state = ANY (ARRAY['running'::text, 'done'::text, 'abandoned'::text])))
);

CREATE TABLE mcp_pending_requests (
    id uuid NOT NULL,
    operation_id uuid NOT NULL,
    session_id text NOT NULL,
    response bytea,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE mcp_resource_subscriptions (
    session_id text NOT NULL,
    uri text NOT NULL,
    upstream_id uuid NOT NULL,
    original_uri text NOT NULL,
    revision bigint NOT NULL,
    owner uuid,
    lease_until timestamp with time zone,
    ready boolean DEFAULT false NOT NULL,
    failed boolean DEFAULT false NOT NULL,
    expires_at timestamp with time zone DEFAULT (now() + '00:15:00'::interval) NOT NULL
);

CREATE TABLE mcp_streams (
    id uuid NOT NULL,
    session_id text NOT NULL,
    operation_id uuid,
    owner uuid,
    lease_until timestamp with time zone,
    closed boolean DEFAULT false NOT NULL,
    last_revision bigint DEFAULT 0 NOT NULL,
    expires_at timestamp with time zone DEFAULT (now() + '00:15:00'::interval) NOT NULL
);

CREATE TABLE projects (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    owner_team_id uuid,
    version bigint DEFAULT 1 NOT NULL
);

CREATE TABLE revoked_jwts (
    token_hash bytea NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT revoked_jwts_token_hash_check CHECK ((octet_length(token_hash) = 32))
);

CREATE TABLE sessions (
    id text NOT NULL,
    virtual_server text NOT NULL,
    key_slug text DEFAULT ''::text NOT NULL,
    protocol_version text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    initialized boolean DEFAULT false NOT NULL,
    client_capabilities jsonb DEFAULT '{}'::jsonb NOT NULL,
    owner_mode text DEFAULT 'legacy'::text NOT NULL,
    credential_id text DEFAULT ''::text NOT NULL,
    owner_issuer text DEFAULT ''::text NOT NULL,
    owner_subject text DEFAULT ''::text NOT NULL,
    terminated_at timestamp with time zone,
    logging_level text DEFAULT 'warning'::text NOT NULL
);

CREATE TABLE teams (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    issuer text NOT NULL,
    group_value text NOT NULL,
    version bigint DEFAULT 1 NOT NULL
);

CREATE TABLE tenants (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE tool_grants (
    virtual_server_id uuid NOT NULL,
    upstream_id uuid NOT NULL,
    tool_name text NOT NULL,
    status text NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    actor text DEFAULT ''::text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT tool_grants_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'approved'::text, 'rejected'::text, 'revoked'::text])))
);

CREATE TABLE upstream_catalog (
    upstream_id uuid NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    definition jsonb NOT NULL,
    CONSTRAINT upstream_catalog_definition_check CHECK ((jsonb_typeof(definition) = 'object'::text)),
    CONSTRAINT upstream_catalog_kind_check CHECK ((kind = ANY (ARRAY['resource'::text, 'template'::text, 'prompt'::text]))),
    CONSTRAINT upstream_catalog_name_check CHECK ((octet_length(name) <= 4096))
);

CREATE TABLE upstream_health (
    upstream_id uuid NOT NULL,
    node text NOT NULL,
    state text NOT NULL,
    breaker text DEFAULT 'closed'::text NOT NULL,
    url text DEFAULT ''::text NOT NULL,
    latency_ms integer DEFAULT 0 NOT NULL,
    error text,
    checked_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT upstream_health_state_check CHECK ((state = ANY (ARRAY['healthy'::text, 'unhealthy'::text])))
);

CREATE TABLE upstream_status (
    upstream_id uuid NOT NULL,
    last_refresh_at timestamp with time zone,
    last_refresh_error text
);

CREATE TABLE upstream_tools (
    upstream_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    input_schema jsonb DEFAULT '{}'::jsonb NOT NULL,
    annotations jsonb DEFAULT '{}'::jsonb NOT NULL,
    fetched_at timestamp with time zone DEFAULT now() NOT NULL,
    definition jsonb DEFAULT '{}'::jsonb NOT NULL
);

CREATE TABLE upstreams (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    tenant_id uuid NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    url text NOT NULL,
    transport text NOT NULL,
    encrypted_headers bytea,
    enabled boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    fallback_urls text[] DEFAULT '{}'::text[] NOT NULL,
    ca_pem text DEFAULT ''::text NOT NULL,
    tls_server_name text DEFAULT ''::text NOT NULL,
    client_cert_pem text DEFAULT ''::text NOT NULL,
    encrypted_client_key bytea,
    oauth_token_url text DEFAULT ''::text NOT NULL,
    oauth_client_id text DEFAULT ''::text NOT NULL,
    oauth_scopes text[] DEFAULT '{}'::text[] NOT NULL,
    oauth_audience text DEFAULT ''::text NOT NULL,
    encrypted_oauth_secret bytea,
    mcp_capabilities jsonb DEFAULT '{}'::jsonb NOT NULL,
    discovered_instructions text DEFAULT ''::text NOT NULL,
    kind text DEFAULT 'mcp'::text NOT NULL,
    encrypted_rest_config bytea,
    caller_context jsonb DEFAULT '{}'::jsonb NOT NULL,
    request_header_mappings jsonb DEFAULT '[]'::jsonb NOT NULL,
    owner_team_id uuid,
    invocation_security_revision bigint DEFAULT 0 NOT NULL,
    local_config jsonb,
    -- Independent revision so tuning admission never changes a pinned REST contract.
    rest_quota_revision bigint NOT NULL DEFAULT 1 CHECK (rest_quota_revision>0),
    rest_concurrent integer NOT NULL DEFAULT 0 CHECK (rest_concurrent BETWEEN 0 AND 4096),
    rest_per_minute integer NOT NULL DEFAULT 0 CHECK (rest_per_minute BETWEEN 0 AND 1000000),
    CONSTRAINT upstreams_kind_check CHECK ((kind = ANY (ARRAY['mcp'::text, 'rest'::text, 'local'::text, 'composite_rest'::text]))),
    CONSTRAINT composite_no_transport CHECK (kind <> 'composite_rest' OR ( url='' AND transport='none')),
    CONSTRAINT upstreams_transport_check CHECK ((transport = ANY (ARRAY['streamable_http'::text, 'sse'::text])) OR (kind='composite_rest' AND transport='none'))
);

CREATE TABLE virtual_catalog (
    virtual_server_id uuid NOT NULL,
    upstream_id uuid NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    alias text DEFAULT ''::text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    description_basis text DEFAULT ''::text NOT NULL,
    "position" integer NOT NULL,
    CONSTRAINT virtual_catalog_kind_check CHECK ((kind = ANY (ARRAY['resource'::text, 'template'::text, 'prompt'::text]))),
    CONSTRAINT virtual_catalog_name_check CHECK ((octet_length(name) <= 4096))
);

CREATE TABLE virtual_server_tools (
    virtual_server_id uuid NOT NULL,
    upstream_id uuid NOT NULL,
    tool_name text NOT NULL,
    alias text,
    "position" integer DEFAULT 0 NOT NULL,
    description text,
    description_basis text
);

CREATE TABLE virtual_servers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    tenant_id uuid NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    auth_required boolean DEFAULT true NOT NULL,
    pii_config jsonb DEFAULT '{}'::jsonb NOT NULL,
    tool_policy jsonb DEFAULT '{}'::jsonb NOT NULL,
    rate_limit_per_minute integer,
    client_features jsonb DEFAULT '{}'::jsonb NOT NULL,
    guidance jsonb DEFAULT '{}'::jsonb NOT NULL,
    project_id uuid NOT NULL,
    omni_enabled boolean DEFAULT false NOT NULL,
    CONSTRAINT virtual_servers_rate_limit_per_minute_check CHECK ((rate_limit_per_minute > 0))
);

ALTER TABLE ONLY mcp_events ALTER COLUMN seq SET DEFAULT nextval('mcp_events_seq_seq'::regclass);

ALTER TABLE ONLY admin_tokens
    ADD CONSTRAINT admin_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY admin_tokens
    ADD CONSTRAINT admin_tokens_tenant_id_slug_key UNIQUE (tenant_id, slug);

ALTER TABLE ONLY admin_tokens
    ADD CONSTRAINT admin_tokens_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY admission_settings
    ADD CONSTRAINT admission_settings_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY agent_key_servers
    ADD CONSTRAINT agent_key_servers_pkey PRIMARY KEY (agent_key_id, virtual_server_id);

ALTER TABLE ONLY agent_keys
    ADD CONSTRAINT agent_keys_key_hash_key UNIQUE (key_hash);

ALTER TABLE ONLY agent_keys
    ADD CONSTRAINT agent_keys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agent_keys
    ADD CONSTRAINT agent_keys_tenant_id_slug_key UNIQUE (tenant_id, slug);

ALTER TABLE ONLY audit_access_domains
    ADD CONSTRAINT audit_access_domains_pkey PRIMARY KEY (event_id, domain_kind, resource_kind, resource_id);

ALTER TABLE ONLY audit_deliveries
    ADD CONSTRAINT audit_deliveries_pkey PRIMARY KEY (consumer, event_id);

ALTER TABLE ONLY audit_events
    ADD CONSTRAINT audit_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY audit_export_state
    ADD CONSTRAINT audit_export_state_pkey PRIMARY KEY (consumer);

ALTER TABLE ONLY audit_legal_holds
    ADD CONSTRAINT audit_legal_holds_pkey PRIMARY KEY (event_id);

ALTER TABLE ONLY audit_payloads
    ADD CONSTRAINT audit_payloads_pkey PRIMARY KEY (event_id);

ALTER TABLE ONLY audit_resource_epochs
    ADD CONSTRAINT audit_resource_epochs_pkey PRIMARY KEY (epoch_id);

ALTER TABLE ONLY audit_settings
    ADD CONSTRAINT audit_settings_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY authorization_assignments
    ADD CONSTRAINT authorization_assignments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorization_mappings
    ADD CONSTRAINT authorization_mappings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorization_permissions
    ADD CONSTRAINT authorization_permissions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorization_role_permissions
    ADD CONSTRAINT authorization_role_permissions_pkey PRIMARY KEY (role_id, permission_id);

ALTER TABLE ONLY authorization_roles
    ADD CONSTRAINT authorization_roles_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorization_roles
    ADD CONSTRAINT authorization_roles_slug_key UNIQUE (slug);

ALTER TABLE ONLY authorization_state
    ADD CONSTRAINT authorization_state_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY browser_sessions
    ADD CONSTRAINT browser_sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY config_revision
    ADD CONSTRAINT config_revision_pkey PRIMARY KEY (id);

ALTER TABLE ONLY identity_binding_servers
    ADD CONSTRAINT identity_binding_servers_pkey PRIMARY KEY (binding_id, virtual_server_id);

ALTER TABLE ONLY identity_bindings
    ADD CONSTRAINT identity_bindings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY identity_bindings
    ADD CONSTRAINT identity_bindings_tenant_id_slug_key UNIQUE (tenant_id, slug);

ALTER TABLE ONLY invocation_dispatches
    ADD CONSTRAINT invocation_dispatches_pkey PRIMARY KEY (operation_id);

ALTER TABLE ONLY invocation_security
    ADD CONSTRAINT invocation_security_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY mcp_client_notifications
    ADD CONSTRAINT mcp_client_notifications_pkey PRIMARY KEY (session_id);

ALTER TABLE ONLY mcp_discovery_requests
    ADD CONSTRAINT mcp_discovery_requests_pkey PRIMARY KEY (upstream_id);

ALTER TABLE ONLY mcp_events
    ADD CONSTRAINT mcp_events_id_key UNIQUE (id);

ALTER TABLE ONLY mcp_events
    ADD CONSTRAINT mcp_events_pkey PRIMARY KEY (seq);

ALTER TABLE ONLY mcp_operations
    ADD CONSTRAINT mcp_operations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mcp_pending_requests
    ADD CONSTRAINT mcp_pending_requests_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mcp_resource_subscriptions
    ADD CONSTRAINT mcp_resource_subscriptions_pkey PRIMARY KEY (session_id, uri);

ALTER TABLE ONLY mcp_streams
    ADD CONSTRAINT mcp_streams_pkey PRIMARY KEY (id);

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_pkey PRIMARY KEY (id);

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_slug_key UNIQUE (slug);

ALTER TABLE ONLY revoked_jwts
    ADD CONSTRAINT revoked_jwts_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY teams
    ADD CONSTRAINT teams_issuer_group_value_key UNIQUE (issuer, group_value);

ALTER TABLE ONLY teams
    ADD CONSTRAINT teams_pkey PRIMARY KEY (id);

ALTER TABLE ONLY teams
    ADD CONSTRAINT teams_slug_key UNIQUE (slug);

ALTER TABLE ONLY tenant_runtime_identity
    ADD CONSTRAINT tenant_runtime_identity_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY tenant_runtime_identity
    ADD CONSTRAINT tenant_runtime_identity_tenant_id_key UNIQUE (tenant_id);

ALTER TABLE ONLY tenants
    ADD CONSTRAINT tenants_pkey PRIMARY KEY (id);

ALTER TABLE ONLY tenants
    ADD CONSTRAINT tenants_slug_key UNIQUE (slug);

ALTER TABLE ONLY tool_grants
    ADD CONSTRAINT tool_grants_pkey PRIMARY KEY (virtual_server_id, upstream_id, tool_name);

ALTER TABLE ONLY upstream_catalog
    ADD CONSTRAINT upstream_catalog_pkey PRIMARY KEY (upstream_id, kind, name);

ALTER TABLE ONLY upstream_health
    ADD CONSTRAINT upstream_health_pkey PRIMARY KEY (upstream_id, node);

ALTER TABLE ONLY upstream_status
    ADD CONSTRAINT upstream_status_pkey PRIMARY KEY (upstream_id);

ALTER TABLE ONLY upstream_tools
    ADD CONSTRAINT upstream_tools_pkey PRIMARY KEY (upstream_id, name);

ALTER TABLE ONLY upstreams
    ADD CONSTRAINT upstreams_pkey PRIMARY KEY (id);

ALTER TABLE ONLY upstreams
    ADD CONSTRAINT upstreams_tenant_id_slug_key UNIQUE (tenant_id, slug);

ALTER TABLE ONLY virtual_catalog
    ADD CONSTRAINT virtual_catalog_pkey PRIMARY KEY (virtual_server_id, upstream_id, kind, name);

ALTER TABLE ONLY virtual_server_tools
    ADD CONSTRAINT virtual_server_tools_pkey PRIMARY KEY (virtual_server_id, upstream_id, tool_name);

ALTER TABLE ONLY virtual_servers
    ADD CONSTRAINT virtual_servers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY virtual_servers
    ADD CONSTRAINT virtual_servers_tenant_id_slug_key UNIQUE (tenant_id, slug);

-- Lookup and uniqueness indexes.
CREATE INDEX audit_conversation_group_idx ON audit_events USING btree (tenant_id, conversation_group_id, id DESC) WHERE (conversation_group_id <> ''::text);

CREATE INDEX audit_conversation_id_idx ON audit_events USING btree (tenant_id, conversation_id, id DESC) WHERE (conversation_id <> ''::text);

CREATE INDEX audit_deliveries_due ON audit_deliveries USING btree (consumer, next_attempt) WHERE (state = ANY (ARRAY['pending'::text, 'leased'::text]));

CREATE UNIQUE INDEX audit_events_event_id_idx ON audit_events USING btree (event_id);

CREATE INDEX audit_events_key_idx ON audit_events USING btree (agent_key, id DESC);

CREATE UNIQUE INDEX audit_events_operation_stage_idx ON audit_events USING btree (operation_id, stage) WHERE (stage = ANY (ARRAY['admission'::text, 'outcome'::text]));

-- Linked reads also need mutations and standalone facts. Leave the lifecycle
-- index and its uniqueness checks untouched. Ordinary admission/outcome
-- writes add no entries to this complementary index.
CREATE INDEX audit_events_fact_operation_idx ON audit_events (operation_id)
    WHERE operation_id IS NOT NULL AND stage NOT IN ('admission','outcome');

CREATE INDEX audit_events_parent_operation_idx ON audit_events USING btree (parent_operation_id) WHERE (parent_operation_id IS NOT NULL);

CREATE INDEX audit_events_pending_idx ON audit_events USING btree (ts, operation_id) WHERE (stage = 'admission'::text);

CREATE INDEX audit_events_request_id_idx ON audit_events USING btree (request_id);

-- Also serves newest-first time scans in reverse order.
CREATE INDEX audit_events_retention ON audit_events USING btree (ts, id);

CREATE INDEX audit_events_server_idx ON audit_events USING btree (virtual_server, id DESC);

CREATE INDEX audit_payloads_expiry_idx ON audit_payloads USING btree (expires_at);

CREATE UNIQUE INDEX audit_resource_epochs_open ON audit_resource_epochs USING btree (tenant_id, resource_kind, resource_id) WHERE (end_revision IS NULL);

CREATE INDEX audit_root_conversation_id_idx ON audit_events USING btree (tenant_id, root_conversation_id, id DESC) WHERE (root_conversation_id <> ''::text);

CREATE INDEX authorization_assignments_mapping ON authorization_assignments USING btree (mapping_id) WHERE enabled;

CREATE INDEX authorization_assignments_principal ON authorization_assignments USING btree (principal_kind, issuer, principal_id) WHERE enabled;

CREATE INDEX browser_sessions_expiry ON browser_sessions USING btree (expires_at);

CREATE INDEX browser_sessions_issuer_subject ON browser_sessions USING btree (issuer, subject);

CREATE INDEX browser_sessions_subject ON browser_sessions USING btree (subject);

CREATE INDEX mcp_event_replay ON mcp_events USING btree (stream_id, seq);

CREATE UNIQUE INDEX mcp_get_stream ON mcp_streams USING btree (session_id) WHERE ((operation_id IS NULL) AND (NOT closed));

CREATE INDEX mcp_operation_cleanup ON mcp_operations USING btree (created_at) WHERE (state <> 'running'::text);

CREATE INDEX mcp_operation_expiry ON mcp_operations USING btree (lease_until) WHERE (state = 'running'::text);

CREATE INDEX mcp_operation_principal ON mcp_operations USING btree (principal_hash) WHERE (state = 'running'::text);

CREATE UNIQUE INDEX mcp_operation_request ON mcp_operations USING btree (session_id, client_request_id) WHERE (state = 'running'::text);

CREATE INDEX mcp_pending_operation ON mcp_pending_requests USING btree (operation_id);

CREATE INDEX mcp_stream_expiry ON mcp_streams USING btree (expires_at);

CREATE INDEX mcp_stream_operation ON mcp_streams USING btree (operation_id) WHERE (operation_id IS NOT NULL);

CREATE INDEX revoked_jwts_expiry ON revoked_jwts USING btree (expires_at);

CREATE INDEX sessions_last_seen_idx ON sessions USING btree (last_seen_at);

CREATE INDEX sessions_terminated_at_idx ON sessions USING btree (terminated_at) WHERE (terminated_at IS NOT NULL);

CREATE INDEX upstream_owner_idx ON upstreams USING btree (owner_team_id);

CREATE INDEX virtual_project_idx ON virtual_servers USING btree (project_id);

-- Revision notifications and historical ownership enforcement.
CREATE FUNCTION bump_authorization_revision() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 UPDATE authorization_state SET revision=revision+1 WHERE singleton;
 RETURN NULL;
END $$;

CREATE FUNCTION bump_config_revision() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
    rev bigint;
BEGIN
    UPDATE config_revision SET revision = revision + 1 RETURNING revision INTO rev;
    PERFORM pg_notify('vmcp_config', rev::text);
    RETURN NULL;
END;
$$;

CREATE FUNCTION default_virtual_project() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF NEW.project_id IS NULL THEN SELECT id INTO NEW.project_id FROM projects WHERE slug='default'; END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION maintain_audit_resource_epoch() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE rid uuid; pid uuid; tid uuid;
BEGIN
 rid=CASE WHEN TG_OP='DELETE' THEN OLD.id ELSE NEW.id END;
 IF TG_TABLE_NAME='upstreams' THEN
  -- At deferred execution the resource might have been changed/deleted again.
  SELECT owner_team_id INTO tid FROM upstreams WHERE id=rid;
  PERFORM sync_audit_resource_epoch('upstream',rid,NULL,tid,NOT FOUND);
 ELSE
  SELECT v.project_id,p.owner_team_id INTO pid,tid FROM virtual_servers v JOIN projects p ON p.id=v.project_id WHERE v.id=rid;
  PERFORM sync_audit_resource_epoch('virtual_server',rid,pid,tid,NOT FOUND);
 END IF;
 RETURN NULL;
END $$;

CREATE FUNCTION maintain_project_audit_epochs() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE v record;
BEGIN
 IF NEW.owner_team_id IS NOT DISTINCT FROM OLD.owner_team_id THEN RETURN NULL; END IF;
 FOR v IN SELECT vs.id,vs.project_id,p.owner_team_id FROM virtual_servers vs JOIN projects p ON p.id=vs.project_id WHERE vs.project_id=NEW.id LOOP
  PERFORM sync_audit_resource_epoch('virtual_server',v.id,v.project_id,v.owner_team_id,false);
 END LOOP;
 RETURN NULL;
END $$;

CREATE FUNCTION protect_audit_epoch() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF ROW(NEW.epoch_id,NEW.tenant_id,NEW.resource_kind,NEW.resource_id,NEW.project_id,NEW.owner_team_id,NEW.start_revision)
    IS DISTINCT FROM ROW(OLD.epoch_id,OLD.tenant_id,OLD.resource_kind,OLD.resource_id,OLD.project_id,OLD.owner_team_id,OLD.start_revision)
    OR OLD.end_revision IS NOT NULL OR NEW.end_revision IS NULL THEN
  RAISE EXCEPTION 'audit epoch may only be closed once';
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION reject_audit_evidence_update() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN RAISE EXCEPTION 'audit evidence is immutable'; END $$;

CREATE FUNCTION sync_audit_resource_epoch(k text, rid uuid, pid uuid, tid uuid, removed boolean) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE current_epoch audit_resource_epochs; rev bigint; tenant text;
BEGIN
 SELECT revision INTO rev FROM config_revision FOR UPDATE;
 tenant=vmcp_tenant_id();
 SELECT * INTO current_epoch FROM audit_resource_epochs WHERE tenant_id=tenant AND resource_kind=k AND resource_id=rid AND end_revision IS NULL FOR UPDATE;
 IF current_epoch.epoch_id IS NOT NULL THEN
  IF NOT removed AND current_epoch.project_id IS NOT DISTINCT FROM pid AND current_epoch.owner_team_id IS NOT DISTINCT FROM tid THEN RETURN; END IF;
  UPDATE audit_resource_epochs SET end_revision=rev WHERE epoch_id=current_epoch.epoch_id;
  -- Historical epoch-pinned audit assignments survive; live resource grants do not.
  UPDATE authorization_assignments SET enabled=false,version=version+1
   WHERE scope_kind=k AND scope_id=rid AND epoch_id IS NULL AND enabled;
 END IF;
 IF NOT removed THEN
  INSERT INTO audit_resource_epochs(tenant_id,resource_kind,resource_id,project_id,owner_team_id,start_revision) VALUES(tenant,k,rid,pid,tid,rev);
 END IF;
END $$;

-- Only called for IDs skipped by ON CONFLICT. VOLATILE takes a fresh snapshot
-- after waiting for a concurrent inserter under READ COMMITTED. Missing evidence
-- (including a concurrent purge) fails closed. Never UPDATE a row on replay.
CREATE FUNCTION verify_audit_replay(candidate uuid, expected bytea)
RETURNS void LANGUAGE plpgsql VOLATILE AS $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM audit_events
                WHERE event_id=candidate AND replay_digest=expected) THEN
  RAISE EXCEPTION 'conflicting audit event replay' USING ERRCODE='23505';
 END IF;
END $$;

-- A journal append can run in an implicit transaction or inside a control
-- mutation. The local setting survives trigger return until transaction end.
CREATE FUNCTION require_audit_commit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM set_config('synchronous_commit','on',true);
 RETURN NULL;
END $$;

CREATE FUNCTION validate_audit_tenant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.tenant_id IS DISTINCT FROM vmcp_tenant_id() THEN
  RAISE EXCEPTION 'audit context tenant does not match deployment' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION validate_audit_domain() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE e audit_resource_epochs; recorded_tenant text;
BEGIN
 SELECT * INTO e FROM audit_resource_epochs WHERE epoch_id=NEW.epoch_id;
 SELECT tenant_id INTO recorded_tenant FROM audit_events
 WHERE event_id=NEW.event_id AND access_class='resource';
 IF e.epoch_id IS NULL OR recorded_tenant IS NULL OR
    e.tenant_id<>recorded_tenant OR e.resource_kind<>NEW.resource_kind OR e.resource_id<>NEW.resource_id OR
    e.project_id IS DISTINCT FROM NEW.project_id OR e.owner_team_id IS DISTINCT FROM NEW.owner_team_id THEN
  RAISE EXCEPTION 'audit domain does not match its recorded epoch and tenant' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;

-- Initial configuration. IDs and timestamps are local to this installation.
INSERT INTO tenant_runtime_identity (tenant_id) VALUES ('default');
INSERT INTO tenants (slug,name) VALUES ('default','Default');
INSERT INTO projects (slug,name) VALUES ('default','Default');
INSERT INTO config_revision DEFAULT VALUES;
INSERT INTO authorization_state DEFAULT VALUES;
INSERT INTO admission_settings (singleton, version, settings) VALUES (true, 1, '{"total": 1024, "perServer": 128, "perPrincipal": 16}');
INSERT INTO audit_settings (singleton, version, settings) VALUES (true, 1, '{}');
INSERT INTO invocation_security (singleton, version, ciphertext) VALUES (true, 1, NULL);

INSERT INTO authorization_permissions (id, scopes, capture_restricted) VALUES
    ('access.assignments.manage', '{tenant}', false),
    ('access.assignments.read', '{tenant}', false),
    ('access.evaluate', '{tenant}', false),
    ('access.mappings.manage', '{tenant}', false),
    ('access.mappings.read', '{tenant}', false),
    ('access.roles.manage', '{tenant}', false),
    ('access.roles.read', '{tenant}', false),
    ('admission.read', '{tenant}', false),
    ('admission.update', '{tenant}', false),
    ('agent_keys.access.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.audit_correlation.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.constraints.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.create', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.delete', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.read', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.revoke', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.rotate', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('agent_keys.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('audit.capture.update', '{tenant}', false),
    ('audit.details.read', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('audit.diagnostics.denied.read', '{tenant}', false),
    ('audit.diagnostics.update', '{tenant}', false),
    ('audit.durability.update', '{tenant}', false),
    ('audit.events.read', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('audit.export_policy.update', '{tenant}', false),
    ('audit.identities.read', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('audit.legacy.events.read', '{tenant}', false),
    ('audit.legacy.payloads.read', '{tenant}', false),
    ('audit.legacy.payloads.unclassified.read', '{tenant}', false),
    ('audit.payloads.request.read', '{tenant,team,project,upstream,virtual_server,unmanaged}', true),
    ('audit.payloads.response.read', '{tenant,team,project,upstream,virtual_server,unmanaged}', true),
    ('audit.redaction.global.update', '{tenant}', false),
    ('audit.redaction.local.update', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('audit.redaction.preview', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('audit.retention.update', '{tenant}', false),
    ('audit.settings.read', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('audit.status.read', '{tenant}', false),
    ('config.apply', '{tenant}', false),
    ('config.export', '{tenant}', false),
    ('config.prune', '{tenant}', false),
    ('config.validate', '{tenant}', false),
    ('connections.test_unsaved', '{tenant}', false),
    ('control_tokens.access.update', '{tenant}', false),
    ('control_tokens.constraints.update', '{tenant}', false),
    ('control_tokens.create', '{tenant}', false),
    ('control_tokens.delete', '{tenant}', false),
    ('control_tokens.read', '{tenant}', false),
    ('control_tokens.revoke', '{tenant}', false),
    ('control_tokens.rotate', '{tenant}', false),
    ('control_tokens.update', '{tenant}', false),
    ('identity_bindings.access.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('identity_bindings.constraints.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('identity_bindings.create', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('identity_bindings.delete', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('identity_bindings.evaluate', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('identity_bindings.read', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('identity_bindings.rules.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('identity_bindings.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('invocation_security.manage', '{tenant}', false),
    ('invocation_security.read', '{tenant}', false),
    ('mock.provider.read', '{tenant}', false),
    ('omni.preview', '{tenant}', false),
    ('omni.reindex', '{tenant}', false),
    ('omni.status.details.read', '{tenant}', false),
    ('omni.status.read', '{tenant}', false),
    ('ownership.transfer', '{tenant,team,upstream,unmanaged,project,virtual_server}', false),
    ('platform.info.read', '{tenant}', false),
    ('projects.manage', '{tenant,team,project,unmanaged}', false),
    ('projects.read', '{tenant,team,project,unmanaged}', false),
    ('rest.import', '{tenant}', false),
    ('runtime_jwts.revoke', '{tenant}', false),
    ('sessions.revoke', '{tenant}', false),
    ('teams.manage', '{tenant,team}', false),
    ('teams.read', '{tenant,team}', false),
    ('tool_catalog.read', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('tool_grants.approve', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('tool_grants.read', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('tool_grants.reject', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('tool_grants.request', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('tool_grants.revoke', '{tenant,team,project,upstream,virtual_server,unmanaged}', false),
    ('upstreams.activation.update', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.catalog.read', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.catalog.refresh', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.connection.update', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.create', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.credentials.update', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.delete', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.identity_forwarding.update', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.invocation_security.manage', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.invocation_security.read', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.mock.read', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.mock.sync', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.read', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.rest.execute', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.rest.manage', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.rest.preview', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.test', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.tls.update', '{tenant,team,upstream,unmanaged}', false),
    ('upstreams.update', '{tenant,team,upstream,unmanaged}', false),
    ('virtual_servers.client_features.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('virtual_servers.create', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('virtual_servers.delete', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('virtual_servers.policy.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('virtual_servers.publication.update', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('virtual_servers.read', '{tenant,team,project,virtual_server,unmanaged}', false),
    ('virtual_servers.update', '{tenant,team,project,virtual_server,unmanaged}', false);

INSERT INTO authorization_roles (slug, name, description, builtin) VALUES
    ('access-approver', 'Access Approver', '', true),
    ('auditor', 'Auditor', '', true),
    ('automation-deployer', 'Automation Deployer', '', true),
    ('credential-manager', 'Credential Manager', '', true),
    ('observer', 'Observer', '', true),
    ('platform-operator', 'Platform Operator', 'Broad operational permissions, including audit payloads within assigned capture scopes. Does not grant platform administrator identity or access management.', true),
    ('upstream-maintainer', 'Upstream Maintainer', '', true),
    ('virtual-server-editor', 'Virtual Server Editor', '', true);

INSERT INTO authorization_role_permissions (role_id, permission_id)
SELECT (SELECT id FROM authorization_roles WHERE slug=g.slug), g.permission
FROM (VALUES
    ('access-approver', 'tool_grants.approve'),
    ('access-approver', 'tool_grants.read'),
    ('access-approver', 'tool_grants.reject'),
    ('access-approver', 'tool_grants.revoke'),
    ('auditor', 'audit.events.read'),
    ('automation-deployer', 'audit.settings.read'),
    ('automation-deployer', 'config.apply'),
    ('automation-deployer', 'config.export'),
    ('automation-deployer', 'config.validate'),
    ('automation-deployer', 'identity_bindings.read'),
    ('automation-deployer', 'projects.read'),
    ('automation-deployer', 'teams.read'),
    ('automation-deployer', 'tool_grants.read'),
    ('automation-deployer', 'upstreams.activation.update'),
    ('automation-deployer', 'upstreams.catalog.read'),
    ('automation-deployer', 'upstreams.catalog.refresh'),
    ('automation-deployer', 'upstreams.connection.update'),
    ('automation-deployer', 'upstreams.create'),
    ('automation-deployer', 'upstreams.credentials.update'),
    ('automation-deployer', 'upstreams.identity_forwarding.update'),
    ('automation-deployer', 'upstreams.read'),
    ('automation-deployer', 'upstreams.rest.manage'),
    ('automation-deployer', 'upstreams.tls.update'),
    ('automation-deployer', 'upstreams.update'),
    ('automation-deployer', 'virtual_servers.client_features.update'),
    ('automation-deployer', 'virtual_servers.create'),
    ('automation-deployer', 'virtual_servers.policy.update'),
    ('automation-deployer', 'virtual_servers.publication.update'),
    ('automation-deployer', 'virtual_servers.read'),
    ('automation-deployer', 'virtual_servers.update'),
    ('credential-manager', 'agent_keys.access.update'),
    ('credential-manager', 'agent_keys.constraints.update'),
    ('credential-manager', 'agent_keys.create'),
    ('credential-manager', 'agent_keys.read'),
    ('credential-manager', 'agent_keys.revoke'),
    ('credential-manager', 'agent_keys.rotate'),
    ('credential-manager', 'agent_keys.update'),
    ('credential-manager', 'identity_bindings.access.update'),
    ('credential-manager', 'identity_bindings.constraints.update'),
    ('credential-manager', 'identity_bindings.create'),
    ('credential-manager', 'identity_bindings.read'),
    ('credential-manager', 'identity_bindings.rules.update'),
    ('credential-manager', 'identity_bindings.update'),
    ('credential-manager', 'virtual_servers.read'),
    ('observer', 'platform.info.read'),
    ('observer', 'projects.read'),
    ('observer', 'teams.read'),
    ('observer', 'upstreams.catalog.read'),
    ('observer', 'upstreams.read'),
    ('observer', 'virtual_servers.read'),
    ('platform-operator', 'admission.read'),
    ('platform-operator', 'admission.update'),
    ('platform-operator', 'agent_keys.access.update'),
    ('platform-operator', 'agent_keys.audit_correlation.update'),
    ('platform-operator', 'agent_keys.constraints.update'),
    ('platform-operator', 'agent_keys.create'),
    ('platform-operator', 'agent_keys.delete'),
    ('platform-operator', 'agent_keys.read'),
    ('platform-operator', 'agent_keys.revoke'),
    ('platform-operator', 'agent_keys.rotate'),
    ('platform-operator', 'agent_keys.update'),
    ('platform-operator', 'audit.capture.update'),
    ('platform-operator', 'audit.details.read'),
    ('platform-operator', 'audit.diagnostics.denied.read'),
    ('platform-operator', 'audit.diagnostics.update'),
    ('platform-operator', 'audit.durability.update'),
    ('platform-operator', 'audit.events.read'),
    ('platform-operator', 'audit.export_policy.update'),
    ('platform-operator', 'audit.identities.read'),
    ('platform-operator', 'audit.legacy.events.read'),
    ('platform-operator', 'audit.legacy.payloads.read'),
    ('platform-operator', 'audit.legacy.payloads.unclassified.read'),
    ('platform-operator', 'audit.payloads.request.read'),
    ('platform-operator', 'audit.payloads.response.read'),
    ('platform-operator', 'audit.redaction.global.update'),
    ('platform-operator', 'audit.redaction.local.update'),
    ('platform-operator', 'audit.redaction.preview'),
    ('platform-operator', 'audit.retention.update'),
    ('platform-operator', 'audit.settings.read'),
    ('platform-operator', 'audit.status.read'),
    ('platform-operator', 'config.apply'),
    ('platform-operator', 'config.export'),
    ('platform-operator', 'config.prune'),
    ('platform-operator', 'config.validate'),
    ('platform-operator', 'connections.test_unsaved'),
    ('platform-operator', 'control_tokens.access.update'),
    ('platform-operator', 'control_tokens.constraints.update'),
    ('platform-operator', 'control_tokens.create'),
    ('platform-operator', 'control_tokens.delete'),
    ('platform-operator', 'control_tokens.read'),
    ('platform-operator', 'control_tokens.revoke'),
    ('platform-operator', 'control_tokens.rotate'),
    ('platform-operator', 'control_tokens.update'),
    ('platform-operator', 'identity_bindings.access.update'),
    ('platform-operator', 'identity_bindings.constraints.update'),
    ('platform-operator', 'identity_bindings.create'),
    ('platform-operator', 'identity_bindings.delete'),
    ('platform-operator', 'identity_bindings.evaluate'),
    ('platform-operator', 'identity_bindings.read'),
    ('platform-operator', 'identity_bindings.rules.update'),
    ('platform-operator', 'identity_bindings.update'),
    ('platform-operator', 'invocation_security.manage'),
    ('platform-operator', 'invocation_security.read'),
    ('platform-operator', 'mock.provider.read'),
    ('platform-operator', 'omni.preview'),
    ('platform-operator', 'omni.reindex'),
    ('platform-operator', 'omni.status.details.read'),
    ('platform-operator', 'omni.status.read'),
    ('platform-operator', 'ownership.transfer'),
    ('platform-operator', 'platform.info.read'),
    ('platform-operator', 'projects.manage'),
    ('platform-operator', 'projects.read'),
    ('platform-operator', 'rest.import'),
    ('platform-operator', 'runtime_jwts.revoke'),
    ('platform-operator', 'sessions.revoke'),
    ('platform-operator', 'teams.manage'),
    ('platform-operator', 'teams.read'),
    ('platform-operator', 'tool_catalog.read'),
    ('platform-operator', 'tool_grants.approve'),
    ('platform-operator', 'tool_grants.read'),
    ('platform-operator', 'tool_grants.reject'),
    ('platform-operator', 'tool_grants.request'),
    ('platform-operator', 'tool_grants.revoke'),
    ('platform-operator', 'upstreams.activation.update'),
    ('platform-operator', 'upstreams.catalog.read'),
    ('platform-operator', 'upstreams.catalog.refresh'),
    ('platform-operator', 'upstreams.connection.update'),
    ('platform-operator', 'upstreams.create'),
    ('platform-operator', 'upstreams.credentials.update'),
    ('platform-operator', 'upstreams.delete'),
    ('platform-operator', 'upstreams.identity_forwarding.update'),
    ('platform-operator', 'upstreams.invocation_security.manage'),
    ('platform-operator', 'upstreams.invocation_security.read'),
    ('platform-operator', 'upstreams.mock.read'),
    ('platform-operator', 'upstreams.mock.sync'),
    ('platform-operator', 'upstreams.read'),
    ('platform-operator', 'upstreams.rest.execute'),
    ('platform-operator', 'upstreams.rest.manage'),
    ('platform-operator', 'upstreams.rest.preview'),
    ('platform-operator', 'upstreams.test'),
    ('platform-operator', 'upstreams.tls.update'),
    ('platform-operator', 'upstreams.update'),
    ('platform-operator', 'virtual_servers.client_features.update'),
    ('platform-operator', 'virtual_servers.create'),
    ('platform-operator', 'virtual_servers.delete'),
    ('platform-operator', 'virtual_servers.policy.update'),
    ('platform-operator', 'virtual_servers.publication.update'),
    ('platform-operator', 'virtual_servers.read'),
    ('platform-operator', 'virtual_servers.update'),
    ('upstream-maintainer', 'upstreams.catalog.read'),
    ('upstream-maintainer', 'upstreams.catalog.refresh'),
    ('upstream-maintainer', 'upstreams.connection.update'),
    ('upstream-maintainer', 'upstreams.read'),
    ('upstream-maintainer', 'upstreams.test'),
    ('upstream-maintainer', 'upstreams.update'),
    ('virtual-server-editor', 'projects.read'),
    ('virtual-server-editor', 'tool_catalog.read'),
    ('virtual-server-editor', 'tool_grants.read'),
    ('virtual-server-editor', 'tool_grants.request'),
    ('virtual-server-editor', 'virtual_servers.create'),
    ('virtual-server-editor', 'virtual_servers.read'),
    ('virtual-server-editor', 'virtual_servers.update')
) AS g(slug, permission);

-- Install revision triggers after seeding. Both revisions start at one.
CREATE TRIGGER admission_settings_revision AFTER UPDATE ON admission_settings FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER agent_key_servers_bump AFTER INSERT OR DELETE OR UPDATE ON agent_key_servers FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER agent_keys_bump AFTER INSERT OR DELETE OR UPDATE ON agent_keys FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER audit_commit BEFORE INSERT ON audit_events
FOR EACH STATEMENT EXECUTE FUNCTION require_audit_commit();

CREATE TRIGGER audit_tenant BEFORE INSERT ON audit_events
FOR EACH ROW WHEN (NEW.access_class <> 'legacy') EXECUTE FUNCTION validate_audit_tenant();

CREATE TRIGGER audit_event_immutable BEFORE UPDATE ON audit_events
FOR EACH ROW EXECUTE FUNCTION reject_audit_evidence_update();

CREATE TRIGGER audit_access_domains_immutable BEFORE UPDATE ON audit_access_domains FOR EACH ROW EXECUTE FUNCTION reject_audit_evidence_update();

CREATE TRIGGER audit_access_domains_validate BEFORE INSERT ON audit_access_domains FOR EACH ROW EXECUTE FUNCTION validate_audit_domain();

CREATE TRIGGER audit_resource_epochs_protect BEFORE UPDATE ON audit_resource_epochs FOR EACH ROW EXECUTE FUNCTION protect_audit_epoch();

CREATE TRIGGER audit_settings_bump AFTER INSERT OR DELETE OR UPDATE ON audit_settings FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER authorization_assignments_bump AFTER INSERT OR DELETE OR UPDATE ON authorization_assignments FOR EACH STATEMENT EXECUTE FUNCTION bump_authorization_revision();

CREATE TRIGGER authorization_mappings_bump AFTER INSERT OR DELETE OR UPDATE ON authorization_mappings FOR EACH STATEMENT EXECUTE FUNCTION bump_authorization_revision();

CREATE TRIGGER authorization_permissions_bump AFTER INSERT OR DELETE OR UPDATE ON authorization_permissions FOR EACH STATEMENT EXECUTE FUNCTION bump_authorization_revision();

CREATE TRIGGER authorization_role_permissions_bump AFTER INSERT OR DELETE OR UPDATE ON authorization_role_permissions FOR EACH STATEMENT EXECUTE FUNCTION bump_authorization_revision();

CREATE TRIGGER authorization_roles_bump AFTER INSERT OR DELETE OR UPDATE ON authorization_roles FOR EACH STATEMENT EXECUTE FUNCTION bump_authorization_revision();

CREATE TRIGGER identity_binding_servers_bump AFTER INSERT OR DELETE OR UPDATE ON identity_binding_servers FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER identity_bindings_bump AFTER INSERT OR DELETE OR UPDATE ON identity_bindings FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER invocation_security_revision AFTER UPDATE ON invocation_security FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE CONSTRAINT TRIGGER project_audit_epochs AFTER UPDATE ON projects DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION maintain_project_audit_epochs();

CREATE TRIGGER projects_bump AFTER INSERT OR DELETE OR UPDATE ON projects FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER teams_bump AFTER INSERT OR DELETE OR UPDATE ON teams FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER tenants_bump AFTER INSERT OR DELETE OR UPDATE ON tenants FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER tool_grants_bump AFTER INSERT OR DELETE OR UPDATE ON tool_grants FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE CONSTRAINT TRIGGER upstream_audit_epoch AFTER INSERT OR DELETE OR UPDATE ON upstreams DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION maintain_audit_resource_epoch();

CREATE TRIGGER upstream_catalog_revision AFTER INSERT OR DELETE OR UPDATE ON upstream_catalog FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER upstream_tools_bump AFTER INSERT OR DELETE OR UPDATE ON upstream_tools FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER upstreams_bump AFTER INSERT OR DELETE OR UPDATE ON upstreams FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE CONSTRAINT TRIGGER virtual_audit_epoch AFTER INSERT OR DELETE OR UPDATE ON virtual_servers DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION maintain_audit_resource_epoch();

CREATE TRIGGER virtual_catalog_revision AFTER INSERT OR DELETE OR UPDATE ON virtual_catalog FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER virtual_default_project BEFORE INSERT ON virtual_servers FOR EACH ROW EXECUTE FUNCTION default_virtual_project();

CREATE TRIGGER virtual_server_tools_bump AFTER INSERT OR DELETE OR UPDATE ON virtual_server_tools FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

CREATE TRIGGER virtual_servers_bump AFTER INSERT OR DELETE OR UPDATE ON virtual_servers FOR EACH STATEMENT EXECUTE FUNCTION bump_config_revision();

ALTER TABLE ONLY admin_tokens
    ADD CONSTRAINT admin_tokens_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_key_servers
    ADD CONSTRAINT agent_key_servers_agent_key_id_fkey FOREIGN KEY (agent_key_id) REFERENCES agent_keys(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_key_servers
    ADD CONSTRAINT agent_key_servers_virtual_server_id_fkey FOREIGN KEY (virtual_server_id) REFERENCES virtual_servers(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_keys
    ADD CONSTRAINT agent_keys_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;

ALTER TABLE ONLY audit_access_domains
    ADD CONSTRAINT audit_access_domains_epoch_id_fkey FOREIGN KEY (epoch_id) REFERENCES audit_resource_epochs(epoch_id) ON DELETE RESTRICT;

ALTER TABLE ONLY audit_access_domains
    ADD CONSTRAINT audit_access_domains_event_id_fkey FOREIGN KEY (event_id) REFERENCES audit_events(event_id) ON DELETE CASCADE;

ALTER TABLE ONLY audit_deliveries
    ADD CONSTRAINT audit_deliveries_consumer_fkey FOREIGN KEY (consumer) REFERENCES audit_export_state(consumer);

ALTER TABLE ONLY audit_deliveries
    ADD CONSTRAINT audit_deliveries_event_id_fkey FOREIGN KEY (event_id) REFERENCES audit_events(event_id) ON DELETE CASCADE;

ALTER TABLE ONLY audit_legal_holds
    ADD CONSTRAINT audit_legal_holds_event_id_fkey FOREIGN KEY (event_id) REFERENCES audit_events(event_id);

ALTER TABLE ONLY audit_payloads
    ADD CONSTRAINT audit_payloads_event_id_fkey FOREIGN KEY (event_id) REFERENCES audit_events(event_id) ON DELETE CASCADE;

ALTER TABLE ONLY authorization_assignments
    ADD CONSTRAINT authorization_assignments_mapping_id_fkey FOREIGN KEY (mapping_id) REFERENCES authorization_mappings(id) ON DELETE RESTRICT;

ALTER TABLE ONLY authorization_assignments
    ADD CONSTRAINT authorization_assignments_role_id_fkey FOREIGN KEY (role_id) REFERENCES authorization_roles(id) ON DELETE RESTRICT;

ALTER TABLE ONLY authorization_role_permissions
    ADD CONSTRAINT authorization_role_permissions_permission_id_fkey FOREIGN KEY (permission_id) REFERENCES authorization_permissions(id) ON DELETE RESTRICT;

ALTER TABLE ONLY authorization_role_permissions
    ADD CONSTRAINT authorization_role_permissions_role_id_fkey FOREIGN KEY (role_id) REFERENCES authorization_roles(id) ON DELETE CASCADE;

ALTER TABLE ONLY identity_binding_servers
    ADD CONSTRAINT identity_binding_servers_binding_id_fkey FOREIGN KEY (binding_id) REFERENCES identity_bindings(id) ON DELETE CASCADE;

ALTER TABLE ONLY identity_binding_servers
    ADD CONSTRAINT identity_binding_servers_virtual_server_id_fkey FOREIGN KEY (virtual_server_id) REFERENCES virtual_servers(id) ON DELETE CASCADE;

ALTER TABLE ONLY identity_bindings
    ADD CONSTRAINT identity_bindings_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_client_notifications
    ADD CONSTRAINT mcp_client_notifications_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_discovery_requests
    ADD CONSTRAINT mcp_discovery_requests_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_events
    ADD CONSTRAINT mcp_events_stream_id_fkey FOREIGN KEY (stream_id) REFERENCES mcp_streams(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_operations
    ADD CONSTRAINT mcp_operations_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_pending_requests
    ADD CONSTRAINT mcp_pending_requests_operation_id_fkey FOREIGN KEY (operation_id) REFERENCES mcp_operations(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_pending_requests
    ADD CONSTRAINT mcp_pending_requests_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_resource_subscriptions
    ADD CONSTRAINT mcp_resource_subscriptions_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_resource_subscriptions
    ADD CONSTRAINT mcp_resource_subscriptions_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_streams
    ADD CONSTRAINT mcp_streams_operation_id_fkey FOREIGN KEY (operation_id) REFERENCES mcp_operations(id) ON DELETE CASCADE;

ALTER TABLE ONLY mcp_streams
    ADD CONSTRAINT mcp_streams_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_owner_team_id_fkey FOREIGN KEY (owner_team_id) REFERENCES teams(id) ON DELETE RESTRICT;

ALTER TABLE ONLY tool_grants
    ADD CONSTRAINT tool_grants_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY tool_grants
    ADD CONSTRAINT tool_grants_virtual_server_id_fkey FOREIGN KEY (virtual_server_id) REFERENCES virtual_servers(id) ON DELETE CASCADE;

ALTER TABLE ONLY upstream_catalog
    ADD CONSTRAINT upstream_catalog_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY upstream_health
    ADD CONSTRAINT upstream_health_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY upstream_status
    ADD CONSTRAINT upstream_status_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY upstream_tools
    ADD CONSTRAINT upstream_tools_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY upstreams
    ADD CONSTRAINT upstreams_owner_team_id_fkey FOREIGN KEY (owner_team_id) REFERENCES teams(id) ON DELETE RESTRICT;

ALTER TABLE ONLY upstreams
    ADD CONSTRAINT upstreams_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;

ALTER TABLE ONLY virtual_catalog
    ADD CONSTRAINT virtual_catalog_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY virtual_catalog
    ADD CONSTRAINT virtual_catalog_virtual_server_id_fkey FOREIGN KEY (virtual_server_id) REFERENCES virtual_servers(id) ON DELETE CASCADE;

ALTER TABLE ONLY virtual_server_tools
    ADD CONSTRAINT virtual_server_tools_upstream_id_fkey FOREIGN KEY (upstream_id) REFERENCES upstreams(id) ON DELETE CASCADE;

ALTER TABLE ONLY virtual_server_tools
    ADD CONSTRAINT virtual_server_tools_virtual_server_id_fkey FOREIGN KEY (virtual_server_id) REFERENCES virtual_servers(id) ON DELETE CASCADE;

ALTER TABLE ONLY virtual_servers
    ADD CONSTRAINT virtual_servers_project_id_fkey FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE RESTRICT;

ALTER TABLE ONLY virtual_servers
    ADD CONSTRAINT virtual_servers_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;

-- Immutable upload bytes are kept out of catalog reads and configuration snapshots.
CREATE TABLE plugin_artifacts (
 tenant_id uuid NOT NULL REFERENCES tenants(id),
 digest bytea NOT NULL,
 package bytea NOT NULL CHECK (octet_length(package) BETWEEN 1 AND 16777216),
 PRIMARY KEY (tenant_id,digest),
 CHECK (sha256(package)=digest)
);

CREATE TABLE plugin_versions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 tenant_id uuid NOT NULL REFERENCES tenants(id),
 digest bytea NOT NULL,
 name text NOT NULL CHECK (length(name) BETWEEN 1 AND 128),
 version text NOT NULL CHECK (length(version) BETWEEN 1 AND 128),
 repository text NOT NULL CHECK (length(repository) BETWEEN 1 AND 2048),
 abi text NOT NULL CHECK (abi='c1'),
 tools json NOT NULL CHECK (json_typeof(tools)='array' AND json_array_length(tools)>0),
 dependencies jsonb NOT NULL CHECK (jsonb_typeof(dependencies)='array' AND jsonb_array_length(dependencies)>0),
 source_check text NOT NULL CHECK (source_check='go-stateless-c0'),
 min_pages integer NOT NULL CHECK (min_pages BETWEEN 0 AND 4096),
 scope text NOT NULL,
 team_id uuid REFERENCES teams(id) ON DELETE RESTRICT,
 enabled boolean NOT NULL,
 settings jsonb NOT NULL CHECK (
   jsonb_typeof(settings)='object' AND settings ?& ARRAY['memoryMiB','calls','parallel','timeoutMs','bytes','pool']
   AND NOT (settings ?| ARRAY['mode','acceptSharedState'])
   AND jsonb_typeof(settings->'pool')='object'
   AND (settings->'pool') ?& ARRAY['idleSeconds','lifetimeSeconds','uses','retainMiB']
   AND NOT ((settings->'pool') ?| ARRAY['instances','waiting'])
 ),
 revision bigint NOT NULL DEFAULT 1,
 settings_revision bigint NOT NULL DEFAULT 1,
 uploaded_by jsonb NOT NULL,
 uploaded_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((scope='tenant' AND team_id IS NULL) OR (scope='team' AND team_id IS NOT NULL)),
 UNIQUE(id,digest),
 FOREIGN KEY (tenant_id,digest) REFERENCES plugin_artifacts(tenant_id,digest)
);
CREATE UNIQUE INDEX plugin_tenant_version ON plugin_versions(tenant_id,name,version) WHERE scope='tenant';
CREATE UNIQUE INDEX plugin_team_version ON plugin_versions(tenant_id,team_id,name,version) WHERE scope='team';
CREATE INDEX plugin_team_refs ON plugin_versions(team_id) WHERE team_id IS NOT NULL;
CREATE TABLE plugin_changes (
 plugin_id uuid NOT NULL REFERENCES plugin_versions(id),
 revision bigint NOT NULL,
 actor jsonb NOT NULL,
 changed_at timestamptz NOT NULL DEFAULT now(),
 configuration jsonb NOT NULL,
 PRIMARY KEY(plugin_id,revision)
);
CREATE TRIGGER plugin_revision AFTER INSERT OR UPDATE OR DELETE ON plugin_versions
 FOR EACH ROW EXECUTE FUNCTION bump_config_revision();

-- Drafts share upstream identity, ownership, optimistic version and revision triggers.
-- Pin the exact package bytes even if a future catalog edit tries to change the digest.
CREATE TABLE composite_bindings (
 upstream_id uuid PRIMARY KEY REFERENCES upstreams(id) ON DELETE CASCADE,
 plugin_id uuid NOT NULL,
 digest bytea NOT NULL,
 FOREIGN KEY(plugin_id,digest) REFERENCES plugin_versions(id,digest) ON DELETE RESTRICT
);
CREATE INDEX composite_plugin_users ON composite_bindings(plugin_id);
CREATE TABLE composite_dependencies (
 upstream_id uuid NOT NULL REFERENCES composite_bindings(upstream_id) ON DELETE CASCADE,
 tool text NOT NULL,
 dependency text NOT NULL,
 target_id uuid NOT NULL,
 operation text NOT NULL,
 target_version bigint NOT NULL,
 target_security_revision bigint NOT NULL,
 target_epoch uuid NOT NULL,
 public_digest bytea NOT NULL CHECK (octet_length(public_digest)=32),
 internal_digest bytea NOT NULL CHECK (octet_length(internal_digest)=32),
 PRIMARY KEY(upstream_id,tool,dependency),
 CONSTRAINT composite_target_fk FOREIGN KEY(target_id) REFERENCES upstreams(id) ON DELETE RESTRICT,
 CHECK (target_id<>upstream_id)
);
CREATE INDEX composite_target_users ON composite_dependencies(target_id,operation);

INSERT INTO vmcp_schema (major,version) VALUES (3,1);
END
$install$;
