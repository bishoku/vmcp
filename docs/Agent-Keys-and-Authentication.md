# Agent keys and authentication

Choose credentials for the correct hop. A console administrator token cannot
substitute for a virtual-server grant. Keep provider credentials on the upstream.

```mermaid
flowchart TD
    Operator["Operator"] -->|Admin token or browser SSO| CP["Control plane"]
    Agent["Agent"] -->|Agent key or verified JWT binding| DP["Protected virtual server"]
    DP -->|Configured provider credentials| API["Upstream"]
```

See [console roles](SSO-and-RBAC.md), [agent OAuth](OAuth-for-Agents.md)
and [upstream service OAuth](Upstream-OAuth.md).

## Agent keys (data plane)

Agents authenticate to virtual servers with an **agent key**, sent as `Authorization: Bearer vmcp_...`.

```sh
curl -X POST -H "$A" -H 'Content-Type: application/json' $B/agent-keys -d '{
  "slug": "billing-bot",
  "description": "Nightly billing agent",
  "virtualServers": ["billing"],
  "ipAllowlist": ["10.20.0.0/16"],
  "rateLimitPerMinute": 60,
  "expiresAt": "2027-01-01T00:00:00Z"
}'
```

- The secret (`key`) is returned **once**, only a hash is stored. Lose it and you rotate.
- `virtualServers` lists where the key is valid. `ipAllowlist` (CIDRs) restricts source addresses; behind a reverse proxy
  configure `VMCP_TRUSTED_PROXIES` so the real client IP is used.
- `POST /agent-keys/{slug}/rotate` issues a new secret; `/revoke` disables the key in PostgreSQL. Data-plane enforcement follows notification/polling convergence, bounded by `VMCP_AUTH_MAX_STALE` (default 30s); expired confirmation fails closed. See [Authorization consistency](AUTHORIZATION_CONSISTENCY.md).
- A virtual server with `authRequired: false` accepts anonymous callers. Keep that for local use.
- Stored [audit records](Audit-Log.md) can identify the key, subject to visibility permissions and the configured durability mode.

## OAuth 2.0 JWTs (Identity Provider tokens)

When `VMCP_AGENT_OIDC_ISSUER` is configured on the data plane, agents can also present JWT access tokens issued by your corporate IdP (Keycloak, Okta, Auth0, etc.). Claims are mapped to virtual servers through **identity bindings**, supporting claim conditions, IP allowlists, and per-binding rate limits.

See [OAuth for agents](OAuth-for-Agents.md) for full details.

## Admin access (control plane)

| Credential | Role | Notes |
|---|---|---|
| `VMCP_ADMIN_TOKEN` | admin | Bootstrap token from the environment |
| Admin tokens (`/admin-tokens`) | Restricted access (`read`) or Full access (`admin`) | Created in Settings or the API; shown once; rotate/revoke/expire like agent keys |
| SSO session | viewer / editor / admin | See [SSO and roles](SSO-and-RBAC.md) |

Send admin tokens as `Authorization: Bearer ...` to `/api/v1`. `GET /api/v1/me` tells you who the server thinks you are.

### Assign roles to an integration

In **Settings → Admin API tokens → New token**, choose **Restricted access**
and **Add assignment**. Select one or more existing roles, then choose the
scope they share. For example, assign a role with `upstreams.read` and
`upstreams.update` to the CRM upstream, then add a separate read role for
Billing. Use **Duplicate** to reuse the same roles on a different target.
Connection changes also require `upstreams.connection.update`. Review
the applicable permissions before saving. A tenant assignment includes
future resources and a narrower assignment cannot cancel it.

Only platform administrators manage assignments. A restricted token created
without roles has no assignment-based access. The API value `read` permits
writes when roles grant them. **Full access** grants platform administration
regardless of assignments. The editor keeps the access level fixed.

Open an active restricted token and choose **Edit access** to change roles,
targets or activation without rotating its secret. Access management shows
the same assignments. Changes to a shared role affect every assignee.
Rotation retains assignments and can reactivate a revoked token. A new
token with a reused name does not inherit the deleted token's assignments.


## Conversation audit mapping

An agent key or identity binding can optionally map client-specific `params._meta` fields to
conversation, root conversation and turn IDs. Use **Audit correlation** in either
editor. An Antigravity preset is available. See [Conversation audit correlation](Audit-Conversation-Correlation.md)
for pointer syntax, metadata visibility and limits.
