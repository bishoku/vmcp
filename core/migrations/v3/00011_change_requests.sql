INSERT INTO authorization_permissions(id, scopes)
VALUES ('change_requests.manage', ARRAY['tenant','team','project','upstream','virtual_server','unmanaged'])
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS change_requests (
 id uuid PRIMARY KEY,
 kind text NOT NULL CHECK (kind IN ('upstream','virtual_server')),
 slug text NOT NULL,
 resource_id uuid,
 base_version bigint NOT NULL,
 scopes jsonb NOT NULL,
 requester jsonb NOT NULL,
 actor text NOT NULL,
 operation text NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason))>0),
 apply_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 applied_at timestamptz,
 status text NOT NULL CHECK(status IN ('pending_approval','scheduled','applied','rejected','cancelled','failed')),
 changes jsonb NOT NULL,
 payload bytea,
 attempts integer NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS change_open ON change_requests(kind,slug) WHERE status IN ('pending_approval','scheduled');
CREATE INDEX IF NOT EXISTS change_due ON change_requests(apply_at,id) WHERE status='scheduled';
CREATE INDEX IF NOT EXISTS change_target ON change_requests(kind,slug,created_at DESC);
CREATE INDEX IF NOT EXISTS change_recent ON change_requests(created_at DESC,id);
CREATE TABLE IF NOT EXISTS change_request_events (
 seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 request_id uuid NOT NULL REFERENCES change_requests(id),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 actor text NOT NULL,
 identity_key jsonb NOT NULL,
 action text NOT NULL,
 comment text NOT NULL DEFAULT '',
 external_reference text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS change_events ON change_request_events(request_id,seq);
