# OpenTelemetry changes

When OTLP tracing is configured, the default local sampling ratio increases from
10% to 100%. The standard sampler environment variables take precedence over
`VMCP_OTEL_SAMPLE_RATIO`. Size the collector for the increased input volume.

Guarded upstreams now receive the active W3C `traceparent` by default.
`VMCP_TRACE_PROPAGATION=disabled` turns forwarding off for all guarded
destinations. This replaces the exact-origin `VMCP_TRACE_TRUSTED_ORIGINS`
setting. Existing origin lists no longer restrict propagation.

PostgreSQL spans include parameterized SQL templates. Audit writes preserve
trace context across asynchronous persistence. Database operation durations
and bounded MCP method counts are available through the existing metric readers.
