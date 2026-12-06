# Production readiness roadmap

This is a maintainer backlog, not a deployment procedure. Operators should use the
[production deployment guide](../docs/PRODUCTION_DEPLOYMENT.md).

Use the [release checklist](V3_PRE_RELEASE.md) for candidate acceptance.
Revisit the following items after the freeze.

- **Authorization**. Measure the extra revocation delay when JWT validation
  waits for a session. The current window is accepted for release preparation.
  Profile repeated Omni JWT checks in parallel REST steps without sharing
  authorization results between requests. Review subscription revocation,
  catalog denial evidence, approval binding and prompt trust.
- **Audit**. Exercise restricted logins on every maintenance path. Evaluate
  long-history query costs, oversized operations, dead-letter alerting and
  authenticated sinks using representative retention and recovery workloads.
- **Resilience**. Drill PostgreSQL promotion, LISTEN loss, Redis outages and
  rolling restarts. Extend deployed cross-tenant routing, credential, session
  and audit tests. Keep dedicated databases and processes per tenant.
- **Composite REST**. Consider signed packages, registry integration, staged
  rollouts, write operations and GitOps portability. Today provision plugins
  and composite dependencies before applying referencing virtual servers.
- **Delivery**. Expand GitOps and SSO browser coverage, description drift
  acknowledgment, image provenance, SBOMs and signing. Define support and
  incident response commitments.

Production acceptance also needs organization-owned secret custody, access reviews,
retention/privacy decisions and an independently administered immutable audit sink
where required. Code changes alone do not establish SOC 2, ISO 27001 or GDPR compliance.
See [production deployment](../docs/PRODUCTION_DEPLOYMENT.md),
[audit operations](../docs/AUDIT_OPERATIONS.md) and [security operations](../docs/SECURITY_OPERATIONS.md).
