# Managed certificates for outbound TLS

Starting with v3.1.1, an administrator can use **Settings → Certificates** to manage public certificates for outbound TLS from the control plane, data plane and Omni. The feature defaults to off. Enable it when an upstream, OIDC issuer or Omni model provider uses a private certificate authority. Upstream-specific CA and mTLS settings are documented in [Upstream TLS](Upstream-TLS.md).

## Helm

Add this setting to the values file you already use for the release, then apply your usual Helm upgrade with the matching chart and images.

```yaml
managedCertificates:
  enabled: true
```

The chart adds a writable `emptyDir` and a `prepare-certs` init container to each enabled, supported workload. Each initializer uses its own service image and the control-plane database URL by default. To select a different connection, set `managedCertificates.database.existingSecret` and `managedCertificates.database.key`. Allow the pods, including Omni if enabled, to reach PostgreSQL. The initializer needs SELECT on `managed_certificates` and the control plane also needs INSERT, UPDATE and DELETE. Run the release migration before rolling out upgraded workloads.

The chart sets the control-plane feature flag and appends the managed directory to the service container’s `SSL_CERT_DIR`. If you already mount corporate CAs, keep those mounts and specify the existing search path in the component’s `env.SSL_CERT_DIR`, including `/etc/ssl/certs` for the system CA directory.

## Plain Kubernetes manifests and Kustomize

Merge the following fragment into `spec.template.spec` of the control-plane Deployment. For Kustomize, apply it as a Deployment patch in your application overlay. Replace `SERVICE_IMAGE` with the exact image and digest used by that Deployment’s main container. Keep existing environment variables, security settings, containers and mounts.

```yaml
securityContext:
  fsGroup: 65532
volumes:
  - name: managed-certificates
    emptyDir: {}
initContainers:
  - name: prepare-certs
    image: SERVICE_IMAGE
    command: ["/prepare-certs"]
    env:
      - name: VMCP_DATABASE_URL
        valueFrom:
          secretKeyRef: {name: vmcp-database, key: control-plane-url}
    volumeMounts:
      - name: managed-certificates
        mountPath: /etc/vmcp/managed-certs
containers:
  - name: control-plane
    env:
      - name: VMCP_MANAGED_CERTIFICATES_ENABLED
        value: "true"
      - name: SSL_CERT_DIR
        value: /etc/ssl/certs:/etc/vmcp/managed-certs
    volumeMounts:
      - name: managed-certificates
        mountPath: /etc/vmcp/managed-certs
        readOnly: true
```

Repeat for the data-plane and, if deployed, omni-mcp Deployments. Use each Deployment’s **own image and container name** and omit `VMCP_MANAGED_CERTIFICATES_ENABLED` from these two main containers. Only the initializer needs the database URL for this feature. Match the Secret name and key to your installation. If the pod already uses an appropriate group with write access to the volume, keep that group.

Preserve any extra CA directories in `SSL_CERT_DIR` as colon-separated paths. Mount the new volume only at `/etc/vmcp/managed-certs` so the image’s system certificates remain available.

## Verify and apply changes

1. Open **Settings → Certificates** as an admin. Upload a public PEM certificate or a Chrome-exported PEM chain or inspect an HTTPS endpoint and select a presented certificate. Inspection uses the control plane’s egress policy and shows whether the saved trust configuration already validates the server.
2. After adding, replacing or removing a certificate, recreate the affected pods through your normal rollout. Each new pod reads the saved certificates at startup.
3. Inspect preparation with `kubectl logs -n <namespace> <pod> -c prepare-certs`. A malformed, mismatched or expired record produces a warning and the remaining certificates load. A database read or volume write failure keeps the pod in init. Check migration completion, Secret references, network access and volume permissions according to the reported stage.

### Troubleshoot a PEM import

Upload or paste up to 16 public PEM certificate blocks (512 KiB total, 64 KiB per certificate). For a chain, review the fingerprints, select the certificates to trust and give each a display name. Import saves all selected certificates as separate records in one transaction. For replacement, choose a single certificate. After selecting a file, the validation message identifies a size, format, or validity problem.

To check a file locally without printing its contents:

```sh
wc -c < certificate.pem
grep -c '^-----BEGIN CERTIFICATE-----' certificate.pem
```

A count above one indicates a certificate chain or bundle. Select the intended root, intermediate or leaf in the preview. For an unrecognized format, check that the exported certificate includes both the BEGIN CERTIFICATE and END CERTIFICATE lines. Keep private keys out of the upload.
