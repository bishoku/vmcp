# SSO and roles

[Enable SSO](#enable-it) · [Roles](#roles) · [Teams](#team-ownership) · [Claims](#verified-claim-mappings) · [Access management](#access-management-interface) · [Administrators](#platform-administrators-and-operator-roles)

The UI can sign users in through any OpenID Connect provider (authorization-code flow with PKCE and nonce).

## Enable it

Set on the **control plane**:

| Variable | Meaning |
|---|---|
| `VMCP_OIDC_ISSUER` | Issuer URL (must serve `/.well-known/openid-configuration`); enables SSO |
| `VMCP_OIDC_CLIENT_ID`, `VMCP_OIDC_CLIENT_SECRET` | Client registered at the provider |
| `VMCP_OIDC_REDIRECT_URL` | Public URL of `/auth/callback`, e.g. `https://vmcp.example.com/auth/callback` |
| `VMCP_OIDC_CLAIM_TTL_SECONDS` | Maximum verified claim age from sign-in in seconds (default 900). For one hour set this to 3600, or set Helm value `runtime.oidc.claimTTLSeconds=3600`. Takes effect at the next sign-in after deployment. |
| `VMCP_OIDC_PROVIDER_LOGOUT_ENABLED` | By default (`true`), redirect to the advertised provider logout endpoint after local sign-out. Set to `false` to sign out of vMCP only. |
| `VMCP_OIDC_GROUPS_CLAIM` | ID-token claim with groups (default `groups`) |
| `VMCP_OIDC_ADMIN_GROUPS`, `VMCP_OIDC_EDITOR_GROUPS`, `VMCP_OIDC_VIEWER_GROUPS` | Comma-separated group names per role |

Register `VMCP_OIDC_REDIRECT_URL` as an allowed redirect URI at the provider and make sure the UI's host proxies `/auth`
to the control plane (the bundled nginx config does).

## Try it with Keycloak

The repository ships a ready-to-run Keycloak realm (development only):

```sh
docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.sso.yml up -d --build
```

Open http://localhost:3000 and choose **Sign in with SSO**. Users (password = username): `alice` → admin, `bob` → editor,
`carol` → viewer, `dave` → no group (refused). Keycloak's own console is at http://localhost:8180 (`admin`/`admin`).

The realm (`deploy/keycloak/vmcp-realm.json`) defines the `vmcp` client (confidential, PKCE S256, redirect
`http://localhost:3000/auth/callback`), the groups `vmcp-admins|editors|viewers` and a *group membership* mapper that puts
`groups` (without the leading slash) into the ID token. Tokens carry issuer `http://localhost:8180/realms/vmcp` while the
control plane reaches Keycloak as `http://keycloak:8080` (`VMCP_OIDC_DISCOVERY_URL`).

Set `VMCP_OIDC_PROVIDER_LOGOUT_ENABLED=false` on the control plane if the provider requires
`id_token_hint` (which vMCP does not send), or if other applications should keep their SSO session.
vMCP still revokes the local session, clears its cookie and records the logout. On shared devices,
sign out of the provider separately. Otherwise the next user may be able to sign back in without a prompt.

For Helm, set `runtime.oidc.providerLogoutEnabled: false`.

For another provider, check that it puts the groups in the **ID token** and that the redirect URI and post-logout redirect
URI (the UI's origin) are registered.

## Signing out

Sign out clears the vMCP session and, when the provider advertises `end_session_endpoint`, sends the browser there so the
provider session ends too (otherwise the next click on SSO would sign you straight back in). Register the UI origin as an
allowed post-logout redirect URI.

## Roles

| Identity label | Authorization |
|---|---|
| **admin** | Explicit platform administrator authority, including bootstrap recovery |
| **viewer / editor / team / custom** | Only current role assignments and verified claim mappings grant permissions |

Authorization is always enforced. There are no legacy/shadow modes or activation settings.
Non-admin labels do not imply configuration reads, writes or audit access. Assign a default or custom role
to the issuer+subject, trusted OIDC mapping or named token ID through Access Management.

Admin API tokens retain the wire scope labels `read` and `admin`. A `read` token is an assignment-based
non-admin identity: it has no implicit GET permission and may receive explicitly scoped write permissions.
An `admin` token is a platform administrator. Token identity scope and granular permission assignments are distinct.

## Good to know

- Session cookies are valid for **8 hours** and contain only a signed reference (`vmcp_session_v2`). Identity and the
  required verified ID-token claim subset are encrypted in shared PostgreSQL session records. Sign in again when required claims change.
- Mapping-derived permissions use the configured claim lifetime (default **15 minutes**), capped by the verified ID token expiry. A newly required claim
  path needs a new sign-in. Direct subject assignments remain usable within the valid session lifetime. Platform role
  changes require sign-in; mapping/assignment edits affect the next protected request.
- Logout revokes access across replicas. Subject revocation is scoped to an exact issuer; the API defaults to the configured
  provider, and an explicit empty issuer selects legacy rows. DB or ciphertext integrity failures deny authentication.
  See [security operations](SECURITY_OPERATIONS.md).
- Cookie-authenticated writes must send the header `X-VMCP-CSRF: 1` (the UI does). Bearer-token calls do not need it.
- Tokens keep working with SSO enabled; use them for automation.

## Team ownership

OIDC groups can also map to [teams and projects](Teams-and-Projects.md). Team membership identifies ownership context without a local user directory. Scoped permissions still require explicit role assignments; neither team membership nor editor/viewer labels grant unmanaged-resource access.

## Verified claim mappings

Admins can manage typed claim/scope mappings through `/api/v1/identity-mappings` and role assignments through
`/api/v1/role-assignments`. Enabled OIDC mappings require the configured issuer exactly. Scope matching reads a string
claim in the verified ID token; it does not authenticate external OAuth access tokens as control-plane bearers.

`POST /api/v1/access/evaluate` remains a policy-only simulation. `GET /api/v1/access/status` reports session
capabilities, operational warnings and counts. Both audit and configuration authorization always apply;
neither endpoint can disable checks or create an authenticated session.

## Access management interface

Global administrators can open **Access → Access management** (`/access`) to manage roles, scoped assignments and typed
OIDC claim mappings. Starting with v3.4.0, all ten default roles are editable on fresh installs and upgrades.
The migration clears the builtin flag and increments each affected role version. IDs, permissions and
assignments stay intact. Existing custom roles are unchanged. Editing a role affects every assignment
using it. Copy it first for a separate permission set. **Unassigned roles** counts roles with no linked
assignments. Even a disabled assignment keeps a role in use. Remove the role from all assignments
before deleting it. Updates and deletes use the loaded version. Refresh after a conflict to review
changes saved by another administrator.

Use **Add role** to combine default and custom roles in a new or existing assignment.
Every selected role must have at least one permission applicable to the shared scope.
A single save updates the assignment version and records the change. Removing a
role leaves other grants intact. A custom role referenced by any assignment,
including a disabled assignment, cannot be deleted.

Send `roleIds` as a nonempty array of distinct UUIDs. Legacy `roleId` works for
single-role assignments only. The payload capture allowlist is shared. If any
role grants payload reads, select at least one capture scope. Use independent
assignments for different allowlists. Permission, resource and capture scope
must match within one assignment.

### Manager roles

| Role | Typical assignment | Responsibilities |
|---|---|---|
| Upstream Manager | Team | Create, configure, activate, test and delete upstreams, refresh discovery, manage invocation security and decide tool requests |
| Virtual Server Manager | Project or team | Create, configure and delete servers, request tool access, manage publication, policies and client features |

Individual resource assignments cover existing resources only. Both roles
include shared local audit settings and redaction permissions. A team assignment
therefore covers local settings on both resource types. Neither role grants
audit record reads. Add custom permissions separately for REST execution
(including preview) or mock operations. OpenAPI document parsing is available
to authenticated control plane users without `rest.import`.

Upstream Manager includes `connections.test_draft`. This permits testing a
user-supplied destination from the control plane, including before the first
upstream is saved. A resource scope limits who can use the feature, without
restricting destination URLs. Existing tenant-only `connections.test_unsaved`
also permits draft tests. Saved tests use `upstreams.test`.

Assignments to identities and claim mappings use the same scope rules. Review the applicable permissions
before saving. For example, an upstream assignment can grant read access even when
the same role also contains create, which only applies at a broader scope.

| Permission | Supported scopes |
|---|---|
| `teams.manage` | Tenant |
| `projects.read`, `projects.manage` | Tenant, team, project |
| `upstreams.create` | Tenant, team, unmanaged |
| `virtual_servers.create` | Tenant, team, project, unmanaged |
| `tool_grants.request` | Tenant, team, project, virtual server, unmanaged |
| `tool_grants.approve`, `tool_grants.reject`, `tool_grants.revoke` | Tenant, team, upstream, unmanaged |

Requests follow the consuming virtual server. Decisions follow the providing upstream.
Tenant `teams.manage` allows team creation, updates to the team name, issuer and group, and deletion of unused teams.
The `projects.manage` permission includes [deletion of unused projects](Teams-and-Projects.md#delete-a-team-or-project) within scope, except Default.
Issuer and group affect membership and can affect sign-in. Independent claim mappings and
role assignments remain under platform administrator control.

For a request-only audit reviewer, select `audit.events.read` and `audit.payloads.request.read` in a custom role, then
assign the principal/mapping, resource scope and required capture scopes explicitly. `audit.payloads.response.read` is a
separate permission. Resource ownership periods preserve historical access across transfers; selecting another period
is an intentional new grant. Legacy records still require their explicit tenant-wide legacy permissions.

The **Simulation** section accepts sample claim JSON and a permission/resource or persisted audit event ID. It shows a
policy-only result and never downloads audit messages, creates a session or applies a role assignment. Samples are not
stored in browser storage or URLs. The **Migration status** section reports operational warnings and counts at `/api/v1/access/status`; it cannot alter
permissions or backfill historical ownership.

Only the global admin role opens Access Management. Both configuration and audit permissions always apply.

The console discovers support through `permissionDiscovery` on `GET /api/v1/me`.
It shares one in-memory `GET /api/v1/me/permissions` summary across navigation and
collection views. The `readable` map describes collection access. A general grant
in `permissions` can apply to only some resources. It never authorizes an operation.

For visible rows the console calls `POST /api/v1/me/permissions/resolve` with
a resource family, target slugs and action names. For example,
`{"resource":"upstreams","targets":["crm"],"actions":["update","catalog.refresh"]}`
returns permitted actions by submitted slug. Each request covers at most 64
target/action pairs. Resource representations stay unchanged.

The console discards cached hints on identity changes, configuration writes and
authorization failures. A permission change in another session may require a
page reload to update controls. The server independently authorizes every data
request using current policy. Ordinary writes go directly to their endpoint.
Related inventories and draft-dependent checks can still use
`POST /api/v1/configuration-access`. Older gateways retain the original preflight flow.

All three self-inspection endpoints use `no-store`. Routine inspections, including
negative answers, create no durable audit event or payload. Authentication and
authorization denials at the request boundary remain auditable. This exception
does not apply to actual operations, role management or policy simulation.

Existing upstream/virtual-server and credential edits send only changed fields. Creating a resource omits optional
fields the user cannot set and relies on server defaults; virtual-server creation uses POST rather than replacement.
On POST, users without activation or publication permission at the destination can
create a disabled upstream or virtual server. Omitting enabled creates a disabled
resource for these users. Explicit true is denied. Authorized creators keep the
enabled default. Full replacements still require all protected field permissions.
Destination selection needs visibility of the relevant teams/projects/virtual servers as well as the applicable create
or access permission. Changing ownership or widening a credential still checks every original and proposed domain.
Export/apply, audit settings, token actions, tool-grant decisions and REST/mock actions retain their separate checks.
Audit metadata and request/response payload permissions remain independent.

A denied operation after a previously downloaded resource, sign-out, session expiry or claim expiry clears the mounted
configuration view and its drafts before rechecking access. Direct subject grants can continue after claim freshness
expires. An already sent operation is never replayed automatically. Review real IdP mappings, automation roles and
recovery access before publishing or updating the deployment.

For resource-local audit rule management, resource pages use their own audit-settings endpoint.
audit.settings.read allows reading local rules, tool names and capture preferences.
audit.redaction.local.update allows saving rules and selecting capture within global limits.
audit.redaction.preview plus settings.read controls synthetic preview. Global settings remain tenant scoped.

There is no activation switch for authorization. Historical audit provenance remains separately protected.

### Upstream connection permissions

Upstream Maintainer can edit basic information, test saved connections and
refresh or read the catalog. To change the destination, credentials, TLS,
forwarded identity, local tools or REST operation definitions, grant
`upstreams.connection.update` alongside the applicable create or update permission.
Treat this as privileged access. Changing a target can redirect traffic carrying
stored credentials. The same permission governs REST quotas and composite
configuration. Existing read and dependency scope checks still apply.

REST preview and live testing both use `upstreams.rest.execute`. Connection
management alone grants neither. Activation, invocation security, discovery
and mock synchronization retain independent checks.

### Default workflow dependencies

Virtual Server Editor includes scoped project reads for its project selector;
Credential Manager includes scoped virtual server reads for target selection.
These dependencies follow the assignment scope and do not grant cross-team reads
or permission to change publication, ownership or target configuration.
Automation Deployer supports tenant-wide export and resource-document deployment.
A full exported document may require additional governance, binding and audit
settings write roles to restore; prune and ownership transfer remain separate.
These descriptions refer to the initial permission sets. Review local changes before assigning a role.

A valid OIDC session labelled `team` can use independent subject assignments after
team membership changes. Expired group/claim data grants nothing; direct grants
remain valid until revoked or the identity session expires. Team ownership does
not implicitly grant or revoke explicit claim mappings.

Keycloak quickstart explicitly maps team groups to team-scoped console roles and
the auditor group to audit metadata only. Runtime identity bindings are separate.
Keep the installer ledger to preserve deliberate demo access removals on reruns.


## Platform administrators and operator roles

Platform administrator identity is established only by the deployment bootstrap
credential (`VMCP_ADMIN_TOKEN`), a named control-plane token with identity scope
`admin`, or an authenticated OIDC session admitted through the configured admin
groups. These administrators manage roles, assignments and mappings, and have
full configuration and audit request/response access. Admin group changes require
session revocation and a new sign-in to affect existing administrator sessions.

The default **Platform Operator** (`platform-operator`) is a broad permission
bundle, not an administrator identity. It includes sensitive configuration and
audit payload permissions subject to its assignment scope and explicit capture
allowlist. Assign it deliberately. It cannot manage Access Management or issue or
rotate administrator credentials. Its tenant team management permission includes issuer and group changes.

Check the current permissions of `platform-operator` before using it in automation. Custom names and copied permissions cannot establish administrator identity.

Operator assignments and mappings may all be disabled or removed. Their count
cannot prove that a working administrator login exists. Referenced roles/mappings,
ETags, trusted issuer checks and assignment scope checks remain enforced. The last
named administrator token may also be revoked: deployment bootstrap access is the
independent recovery root, not a database assignment counter. See the
[administrator recovery procedure](SECURITY_OPERATIONS.md#administrator-recovery).

## Change management

Existing resource and field permissions authorize submission. Users with `upstreams.read` or `virtual_servers.read` can inspect requests in that resource's Change Requests tab. Requesters can follow the submission link and cancel their own pending or scheduled requests.

Assign `change_requests.manage` to review, approve, reject and cancel requests from the central Change Requests page or the [REST API](REST-API.md#change-requests). The permission grants masked review access without granting general resource editing. A single approval is sufficient. Only platform administrators signed in through SSO and the bootstrap token may approve their own requests. All other tokens, including full-access and restricted tokens, need a separate approver.

Tenant assignments cover the installation. Team assignments cover owned upstreams and virtual servers in owned projects. A project assignment covers its virtual servers only. Individual upstream, virtual server and unmanaged scopes are supported. For creation the target scope determines access. A transfer requires access to both scopes.

For external review, give a restricted control-plane token a role containing only `change_requests.manage` in the required scope. The integration can perform its own approval steps and send the final decision. The event identifies the token. A supplied reference does not authenticate the external reviewer.

At application time the service reloads current assignments and checks named token validity. SSO administrator privileges and claim-based assignments require a verifiable session and, for mappings, fresh claims. If the service cannot establish the required permissions, the scheduled write fails. For longer schedules, consider a scoped automation identity with sufficient lifetime.
