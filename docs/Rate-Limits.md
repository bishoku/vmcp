# Rate limits and concurrency

## Client limits

`rateLimitPerMinute` on an [agent key](Agent-Keys-and-Authentication.md) and on a [virtual server](Virtual-Servers.md)
caps protected tool/resource/prompt calls per minute. Both are checked; either can reject.

- Algorithm: token bucket (bursts up to the limit, refilling evenly).
- Over the limit: HTTP `429` with a `Retry-After` header, JSON-RPC error code `-32029`, and an audit event with status
  `denied` and reason `rate limit`.
- `null`/unset means unlimited. `PATCH` with `null` clears a limit.

## Per node vs global

Without Redis each data-plane node counts on its own, so with *N* nodes the effective limit is up to *N* times the
configured value. To share counters, set `VMCP_REDIS_URL` on the data plane (for example `redis://redis:6379/0`).

- Redis is **optional**. PostgreSQL stores shared sessions and configuration.
- `VMCP_REDIS_FAILURE_POLICY=local` (default) falls back to per-node counting on Redis failure and reports degradation.
- `VMCP_REDIS_FAILURE_POLICY=strict` denies quota checks during Redis failure and makes readiness fail. Use this when a global quota is a security boundary. The benchmark demo enables strict handling.
- A call rejected by the virtual-server limit may already have consumed one token of the key's limit.

## Protect a REST provider

Configure **REST target quota** on the saved provider. Direct calls and
composite steps share its limits across virtual servers. For example, two
parallel steps against one provider need two available slots. A conditional
step consumes capacity only if attempted. Reserving a slot can fail even if
the virtual server still has capacity.

| Limit | Scope | Effect of adding a gateway replica |
|---|---|---|
| Runtime protection | Per pod, virtual server and principal concurrency on that pod | Adds independent slots |
| REST target concurrency | Per provider per pod | Adds independent slots |
| Provider, key or server rate | Per pod unless shared through Redis | Shared rates stay fixed when Redis is healthy |
| WASM memory budget | All pools in a pod | Adds budget and duplicates any warm targets |

Provider limits default to zero (disabled). A concurrency rejection consumes
no provider rate token. A later execution failure can still consume one.
Check [target quota API semantics](REST-API.md#rest-target-quotas) for Redis
failure behavior. A failed shared target check can return 503. Configure gateway admission
under **Settings → Runtime protection**. See [resource limits](Configuration.md#resource-and-drain-limits).
