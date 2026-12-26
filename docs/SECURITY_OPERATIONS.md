# Security operations

[Key rotation](#encryption-upgrades-and-recovery) · [Identity incidents](#identity-containment) · [Privacy](#privacy-and-approvals) · [Administrator recovery](#administrator-recovery)

## Encryption upgrades and recovery

`VMCP_MASTER_KEY` remains a base64 encoded 32-byte primary key.
`VMCP_KEY_ID` defaults to `primary`. `VMCP_DECRYPT_KEYS` is a JSON object
of old key IDs to base64 encoded keys (maximum 16 keys total). Inject it as
secret material; do not put it in Git, command arguments or logs.
New AES-256-GCM envelopes authenticate their version, key ID, immutable row ID
and field purpose. Renaming an upstream preserves decryption. Legacy ciphertext
has no context authentication; it remains readable only to support migration.

1. Back up PostgreSQL and recovery keys in separately controlled storage.
2. Keep bound `v1` writes enabled and legacy reads disabled on a fresh v3 install.
   Encryption compatibility settings cannot import a v2 database.
3. Distribute both keys to every reader before switching the primary ID and key
   on writers. Include exporters and recovery jobs.
4. Run `go run ./cmd/rotate-secrets` from `core/` with the database URL and keyring
   injected through the environment. Legacy input requires explicit
   `VMCP_ALLOW_LEGACY_CIPHERTEXT=true` during rotation. Batches scan 100 rows; individual updates
   compare the old ciphertext to preserve concurrent changes. Committed rows are
   checkpoints: rerunning skips records already using the primary key.
5. Repeat after writers converge, verify no legacy/old-key records remain, and
   restore a backup with retained recovery keys before retiring any key. Set
   `VMCP_ALLOW_LEGACY_CIPHERTEXT=false` everywhere after rotation and verify all
   readers. Unset now also means false; old installations must explicitly opt in
   before upgrading if legacy ciphertext remains. Do not retire recovery keys
   just because the runtime no longer accepts legacy records.

Rotation covers upstream headers, client private keys, OAuth client secrets,
MCP events and pending client replies. Rolling back to an old binary after v1
writes requires restoring compatible readers or a separately verified data
rollback; old binaries cannot decrypt new envelopes. Rotating the master key
also invalidates browser cookie signatures because the signing key is derived
from it. Rotation does not make a compromised live gateway safe.

## Identity containment

Production browser cookies reference shared `browser_sessions`; every request
checks PostgreSQL without an authorization cache. Logout revokes that session
before clearing its cookie and returns an error if revocation cannot commit.
Operators may revoke an account with a parameterized update of `revoked_at`
where `subject` equals the verified account ID. Existing cookies without a
session ID require sign-in after upgrade. Group/role changes require session
revocation and fresh sign-in. Identity-provider logout alone is insufficient.

### Agent JWT revocation

Operators with tenant permission `runtime_jwts.revoke` can submit the exact token
or its SHA-256 digest to `POST /api/v1/revocations/jwts`. Set `expiresAt` to the
verified token expiry. Omitting it selects 24 hours. Keep the record until the
token expires.

Each OAuth-enabled data plane starts with an empty denylist and reads active
digests and expirations from `revoked_jwts` in the background immediately and
every `VMCP_JWT_REVOCATION_REFRESH_INTERVAL` (default `1m`). A successful read
replaces the entire in-memory list. Verification compares the exact digest and
checks the entry expiry locally. Signature, issuer, audience, expiration,
not-before, identity binding and session checks still apply.

**A revoked JWT can be accepted before the first successful read or while
refreshes fail.** Each pod retains its last successful list indefinitely on
failure. This includes an empty list after a restart. A denylist error alone
does not block startup or change readiness. The authorization snapshot has
its own freshness limit. Monitor refreshes on every replica and verify successful
reads after an incident. Active physical resource subscriptions also need
termination through their gateway session or binding.

## Privacy and approvals

With PII masking enabled for the respective direction, string values are masked;
sensitive object keys and numeric values are denied rather than renamed or
changing JSON types. Numeric exponent expansion is bounded. Image/audio blocks
and blob resources are denied as uninspectable. Limits: 10 MiB document,
100,000 nodes, depth 64, 1 MiB per string/key and bounded numeric encodings.
Tool JSON-RPC error messages and data follow the same policy. Inspection failures
never echo rejected data. Regex detectors can miss personal information and do
not establish data classification or semantic prompt-injection protection.

Configure upstream/tool policies through [Invocation security](Invocation-Security.md).
The removed `VMCP_APPROVAL_URL` setting is rejected at startup.

The current SQL containment workflow requires restricted incident-operator
access and an externally recorded change ticket; it is not a self-service
revocation API. Retention of expired identity records is an operator task until
the retention phase integrates their cleanup.


## Administrator recovery

Recovery authority belongs to the team controlling the deployment and its secret
store. `VMCP_ADMIN_TOKEN` is required at control-plane startup. Keep its value in
an access-controlled secret manager and verify that the on-call deployment
operators can replace it. It is a full administrator credential, including audit
request/response payload access. Granular roles and claim mappings cannot replace
or revoke it. It is not a runtime MCP credential.

A recovery drill must establish a working management login; a positive access
simulation or a nonzero assignment count is insufficient.

1. Obtain deployment and secret-store access. Preserve the database,
   `VMCP_MASTER_KEY` and decryption keyring; recovery does not require deleting
   assignments, editing authorization tables or resetting encrypted data.
2. Generate a new high-entropy bootstrap credential in the secret-management
   workflow and update the control-plane source of `VMCP_ADMIN_TOKEN`. For Helm,
   this is `credentials.adminToken` and its configured secret reference. Keep
   credential values out of shell arguments, tickets, repository files and logs.
3. Restart/redeploy **every control-plane replica** with the new secret. Environment
   changes do not hot-reload. Until replacement is complete, old replicas may
   still accept the previous bootstrap credential. Do not rotate the master key
   merely to replace this credential.
4. If invalid OIDC discovery/configuration prevents control-plane startup,
   temporarily remove `VMCP_OIDC_ISSUER` from the deployment and restart in token-only
   mode. Bootstrap is independent of IdP login, but cannot rescue a process that
   never starts. Fix deployment OIDC settings through the deployment workflow;
   Access Management edits claim mappings, not the configured issuer/admin groups.
5. Connect to the protected control-plane management API with the replacement
   bearer credential. Verify `/api/v1/me` reports `role: admin` and
   `via: bootstrap-token`, then verify `/api/v1/roles` can be read. Use tooling that
   injects the credential without exposing it in command history or output.
6. Repair explicit permissions/mappings as needed, or issue a named `admin` token
   for normal management. Restore OIDC deployment settings and prove normal admin
   access from a fresh session. Revoke obsolete sessions and compromised named
   tokens; replacing bootstrap does not revoke either automatically.
7. Review the recovery operations in audit records. Replace the temporary recovery
   credential again with the retained recovery secret and redeploy all replicas;
   verify the temporary credential is rejected. The startup contract requires a
   bootstrap credential, so do not leave it blank after recovery.

Bootstrap requests still require a healthy policy database and the normal audit
admission/durability rules. Recovery does not bypass authorization loading,
resource validation, tenant boundaries or strict audit failures. Repair a database
or audit dependency through its operational procedure first. Cookie-authenticated
administrators still require CSRF protection. Admin credentials themselves are
not recorded as audit payloads; actions retain normal actor/operation metadata.

Acceptance includes token-only recovery with no assignments or usable named admin,
old bootstrap rejection after replacement, immediate named-token revocation,
OIDC administrator access with no assignments, and operator/custom-role rejection
from management APIs. A real multi-replica/IdP deployment drill remains an operator
acceptance step; repository tests do not certify secret-store availability.
