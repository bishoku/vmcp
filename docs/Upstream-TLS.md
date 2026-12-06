# Upstream TLS (self-signed certificates, private CAs, mTLS)

Choose where to establish trust before configuring an MCP or REST connection.

| Need | Configure |
|---|---|
| Trust an organization CA across providers | [Install the CA on the planes](#corporate-roots-and-composite-rest) |
| Restrict trust to a provider-specific bundle | Set `tls.caPem` on that upstream |
| Verify a DNS name while connecting to an IP | Set `tls.serverName` to a name covered by the certificate |
| Authenticate vMCP with a client certificate | Provide the matching certificate and key together |

The example shows all fields. Omit those you do not use.

```json
{
  "tls": {
    "caPem": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n",
    "serverName": "mcp.internal.example",
    "clientCertPem": "-----BEGIN CERTIFICATE-----...",
    "clientKeyPem": "-----BEGIN EC PRIVATE KEY-----..."
  }
}
```

| Field | Behaviour |
|---|---|
| `caPem` | PEM bundle (up to 10 certificates, 64 KiB). It becomes the **only** trusted root **for this upstream**, not a global trust store. A self-signed server certificate can be used directly as the CA |
| `serverName` | Host name used for SNI and certificate verification. Needed when you connect by IP or an alias that is not in the certificate |
| `clientCertPem` + `clientKeyPem` | Client certificate for mutual TLS. Must be a valid pair |

Applies everywhere vMCP connects: tool discovery, connection tests, health checks and agent sessions.

## Corporate roots and composite REST

A WASM tool requests a named operation. The data-plane opens the HTTPS
connection using the target REST upstream's TLS settings. The same trust
rules apply to direct REST calls and composite steps.

- Leave `tls.caPem` empty to use the process system roots. On Linux, mount
  a PEM bundle and set `SSL_CERT_FILE` before starting the data-plane. Include
  the normal public roots in the bundle if public services are also used.
  Roll the pods after rotation because Go caches system roots and HTTP clients.
  Install the same trust in other processes that independently probe the
  provider, including the control-plane for connection tests.
- Prefer trusting the corporate root and serving the leaf plus intermediate
  chain from the REST service. Installing an intermediate in the root pool
  makes it a trust anchor. A genuinely self-signed leaf needs explicit trust.
  For one service, scope that trust to its own `tls.caPem`. Hostname and
  validity checks still apply.
- A nonempty upstream `tls.caPem` replaces system trust for that provider.
  Include every required trust anchor there. Composite steps use the same gateway REST
  transport and trust settings. Plugins never receive the provider's TLS keys.

## Rules

- **There is no "skip verification" option**, by design.
- `clientKeyPem` is encrypted at rest, **write-only**, and never returned or exported. If you omit it while keeping the
  same certificate, the stored key is kept; clearing `clientCertPem` also clears the key.
- `PUT`/`POST` replace the whole block (omit it to keep the stored one); `PATCH` merges per field and `""` clears a field.
- Export/apply carry `caPem`, `serverName` and `clientCertPem`, never the key.
- The UI shows each CA certificate's subject and expiry (and flags expired ones). Renew certificates before they expire:
  connections fail once they do.

## Troubleshooting

| Symptom | Likely cause |
|---|---|
| `x509: certificate signed by unknown authority` | Missing or wrong `caPem` |
| `x509: certificate is valid for X, not Y` | Connecting by IP/alias: set `serverName` to a name in the certificate |
| `remote error: tls: certificate required` | Server needs mTLS: add the client certificate and key |
| Connection test fails for an mTLS upstream in the UI but the stored upstream works | The test can only use a key you pasted in this session; stored keys cannot be read back |
