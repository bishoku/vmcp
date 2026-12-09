-- Independent of resource deletion, token rotation and audit expiry.
CREATE TABLE management_changes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_key text NOT NULL,
    actor jsonb NOT NULL,
    resource_type text NOT NULL,
    resource_id text NOT NULL,
    resource_name text NOT NULL,
    action text NOT NULL,
    operation_id uuid NOT NULL,
    audit_operation_id uuid,
    changes jsonb NOT NULL CHECK (jsonb_typeof(changes) = 'object')
);

CREATE INDEX management_changes_recent ON management_changes (changed_at DESC, id DESC);
CREATE INDEX management_changes_actor ON management_changes (actor_key, changed_at DESC, id DESC);
CREATE INDEX management_changes_resource ON management_changes (resource_type, resource_id, changed_at DESC, id DESC);
CREATE INDEX management_changes_kind ON management_changes (resource_type, changed_at DESC, id DESC);
CREATE INDEX management_changes_operation ON management_changes (operation_id);
CREATE INDEX management_changes_subject ON management_changes ((actor->>'subject'), changed_at DESC, id DESC) WHERE actor->>'subject' IS NOT NULL;
CREATE INDEX management_changes_prefix ON management_changes ((actor->>'prefix'), changed_at DESC, id DESC) WHERE actor->>'prefix' IS NOT NULL;
