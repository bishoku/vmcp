import { useEffect, useState, useRef } from 'react'
import { Badge } from '../Badge'
import { EmptyState, LoadingState } from '../Feedback'
import { useNotifications } from '../notifications'
import { CalendarClock, ShieldCheck, FileUp, Plus, Globe, Clipboard, ArrowLeft } from 'lucide-react'
import { api, ApiError, type ManagedCertificate, type CertificateInspection } from '../api'
import Button from '../Button'
import { DataTable } from '../DataTable'
import { ErrorBox, Modal } from '../ui'
import { input } from '../styles'
import { useConfirm } from '../confirmation'

function validity(c: ManagedCertificate, now: number) {
  const remaining = Date.parse(c.notAfter) - now
  const days = Math.ceil(remaining / 86400000)
  let label = `${days} days left`
  let tone: 'neutral' | 'danger' | 'warning' = 'neutral'
  if (c.kind === 'Invalid' || remaining < 0) {
    label = c.kind === 'Invalid' ? 'Invalid record' : 'Expired'
    tone = 'danger'
  } else if (Date.parse(c.notBefore) > now) {
    label = 'Not yet valid'
    tone = 'warning'
  } else if (days <= 30) {
    label = `Expiring · ${days} days left`
    tone = 'warning'
  }
  return (
    <Badge tone={tone} icon={CalendarClock}>
      {label}
    </Badge>
  )
}
function timestamp(value: string) {
  return new Date(value).toLocaleString(undefined, { timeZoneName: 'short' })
}
function Details({ cert, now }: { cert: ManagedCertificate; now: number }) {
  const fields = {
    Type: cert.kind,
    Subject: cert.subject,
    Issuer: cert.issuer,
    'Valid from': cert.kind === 'Invalid' ? undefined : timestamp(cert.notBefore),
    'Valid until': cert.kind === 'Invalid' ? undefined : timestamp(cert.notAfter),
    Status: validity(cert, now),
    'SHA-256': cert.fingerprint,
    Serial: cert.serial,
    'DNS / IP': [...(cert.dnsNames ?? []), ...(cert.ipAddresses ?? [])].join(', '),
  }
  return (
    <dl className="grid min-w-0 grid-cols-1 gap-x-5 gap-y-4 sm:grid-cols-2">
      {Object.entries(fields)
        .filter(([, v]) => v)
        .map(([k, v]) => (
          <div
            key={k}
            className={k === 'SHA-256' || k === 'DNS / IP' ? 'sm:col-span-2 min-w-0' : 'min-w-0'}
          >
            <dt className="text-xs text-ink-muted">{k}</dt>
            <dd
              className={
                'mt-1 break-words text-sm ' + (k === 'SHA-256' ? 'font-mono break-all' : '')
              }
            >
              {v}
            </dd>
          </div>
        ))}
    </dl>
  )
}
export default function Certificates() {
  const [now, setNow] = useState(Date.now)
  const [items, setItems] = useState<ManagedCertificate[]>([]),
    [enabled, setEnabled] = useState<boolean>(),
    [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  const [mode, setMode] = useState<'edit' | 'view' | null>(null),
    [selected, setSelected] = useState<ManagedCertificate>(),
    [candidate, setCandidate] = useState<ManagedCertificate>(),
    [inspection, setInspection] = useState<CertificateInspection>(),
    [name, setName] = useState(''),
    [pem, setPem] = useState(''),
    [url, setURL] = useState('')
  const confirm = useConfirm()
  const { notify } = useNotifications()
  const [source, setSource] = useState<'file' | 'paste' | 'url'>('file')
  const displayName = useRef<HTMLInputElement>(null)
  function resetSource(next: typeof source) {
    setSource(next)
    setCandidate(undefined)
    setInspection(undefined)
    setPem('')
    setURL('')
    setError('')
  }
  async function load() {
    const data = await api.certificates()
    setItems(data.items)
    setEnabled(data.enabled)
  }
  useEffect(() => {
    let active = true
    api
      .certificates()
      .then((data) => {
        if (active) {
          setItems(data.items)
          setEnabled(data.enabled)
        }
      })
      .catch((e) => {
        if (active) setError(String(e))
      })
    return () => {
      active = false
    }
  }, [])
  async function run(fn: () => Promise<void>) {
    setError('')
    setBusy(true)
    try {
      await fn()
    } catch (e) {
      setError(
        e instanceof ApiError && e.errors.length
          ? e.errors.map((issue) => issue.message).join(' · ')
          : e instanceof Error
            ? e.message
            : String(e),
      )
    } finally {
      setBusy(false)
    }
  }
  function choose(c: ManagedCertificate) {
    setNow(Date.now())
    setCandidate(c)
    setPem(c.pem)
    if (!selected) setName(c.name || c.subject)
    requestAnimationFrame(() => displayName.current?.focus())
  }
  function edit(c?: ManagedCertificate) {
    setNow(Date.now())
    setSource('file')
    setSelected(c)
    setCandidate(c?.kind === 'Invalid' ? undefined : c)
    setInspection(undefined)
    setPem(c?.pem || '')
    setName(c?.name || '')
    setURL('')
    setError('')
    setMode('edit')
  }
  function close() {
    setMode(null)
    setError('')
  }
  const restart = 'Recreate the affected pods to apply trust changes.'
  return (
    <>
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="page-title">Certificates</h1>
          <p className="page-description mt-1">
            Manage trust for outbound TLS connections from this installation.
          </p>
        </div>
        {enabled && (
          <Button variant="primary" onClick={() => edit()}>
            <Plus className="icon-control" />
            Add certificate
          </Button>
        )}
      </header>
      {!mode && error && <ErrorBox>{error}</ErrorBox>}
      {enabled === false ? (
        <div className="surface-card panel-body">
          Certificate management is disabled. Enable managedCertificates.enabled in Helm or
          configure the managed certificates init container and control-plane flag in your
          deployment.
        </div>
      ) : enabled === true ? (
        <>
          {items.length === 0 ? (
            <EmptyState
              icon={ShieldCheck}
              title="No managed certificates"
              description="Add a certificate when a service uses your organization’s private certificate authority."
            />
          ) : (
            <DataTable
              caption="Managed certificates"
              columns={['Certificate', 'Type', 'Expires', 'Validity', 'Actions']}
              actions={4}
            >
              {items.map((c) => (
                <tr key={c.id}>
                  <td className="break-all">
                    {c.name}
                    <div className="text-xs text-ink-muted font-mono" title={c.fingerprint}>
                      {c.fingerprint.slice(0, 16)}
                    </div>
                  </td>
                  <td>{c.kind}</td>
                  <td>{c.kind === 'Invalid' ? '—' : new Date(c.notAfter).toLocaleDateString()}</td>
                  <td>{validity(c, now)}</td>
                  <td>
                    <Button
                      onClick={() => {
                        setNow(Date.now())
                        setSelected(c)
                        setMode('view')
                      }}
                    >
                      Details
                    </Button>
                  </td>
                </tr>
              ))}
            </DataTable>
          )}
        </>
      ) : (
        !error && <LoadingState label="Loading certificates…" />
      )}
      {mode === 'view' && selected && (
        <Modal
          variant="drawer"
          title={selected.name || 'Certificate details'}
          onClose={close}
          busy={busy}
        >
          <section className="surface-card panel-body">
            <Details cert={selected} now={now} />
          </section>
          {error && <ErrorBox>{error}</ErrorBox>}
          <div className="flex gap-2 mt-4">
            <Button onClick={() => edit(selected)}>Edit</Button>
            <Button
              variant="danger-outline"
              onClick={() =>
                void run(async () => {
                  if (
                    await confirm({
                      title: 'Remove certificate?',
                      description: `${selected.name} · ${selected.fingerprint}. Connections relying on this certificate may fail after pods are recreated. Other trusted paths can still validate the same server.`,
                      confirmLabel: 'Remove',
                      tone: 'danger',
                    })
                  ) {
                    await api.removeCertificate(selected.id!)
                    close()
                    notify({
                      title: 'Certificate removed',
                      description: 'Recreate the affected pods to apply the change.',
                    })
                    await load()
                  }
                })
              }
            >
              Remove
            </Button>
          </div>
        </Modal>
      )}
      {mode === 'edit' && (
        <Modal
          title={selected ? 'Edit certificate' : 'Add certificate'}
          onClose={close}
          busy={busy}
          description={
            candidate
              ? 'Review the certificate and give it a name before saving.'
              : 'Choose where to read the public certificate from.'
          }
          footer={
            <div className="flex flex-wrap items-center justify-end gap-2">
              <Button disabled={busy} onClick={close}>
                Cancel
              </Button>
              {candidate ? (
                <Button
                  variant="primary"
                  loading={busy}
                  disabled={!name.trim() || Date.parse(candidate.notAfter) < now}
                  onClick={() =>
                    void run(async () => {
                      await api.saveCertificate(name, candidate.pem, selected?.id)
                      notify({
                        title: selected ? 'Certificate updated' : 'Certificate added',
                        description:
                          selected?.fingerprint === candidate.fingerprint ? undefined : restart,
                      })
                      close()
                      await load()
                    })
                  }
                >
                  Save certificate
                </Button>
              ) : source === 'paste' ? (
                <Button
                  variant="primary"
                  disabled={!pem.trim()}
                  loading={busy}
                  onClick={() => void run(async () => choose(await api.previewCertificate(pem)))}
                >
                  Review certificate
                </Button>
              ) : source === 'url' && !inspection ? (
                <Button
                  variant="primary"
                  disabled={!url.trim()}
                  loading={busy}
                  onClick={() =>
                    void run(async () => setInspection(await api.inspectCertificates(url.trim())))
                  }
                >
                  Inspect certificates
                </Button>
              ) : null}
            </div>
          }
        >
          <div className="grid min-w-0 gap-5">
            {!candidate ? (
              <>
                <fieldset className="grid min-w-0 grid-cols-3 gap-1 rounded-xl border border-line bg-surface p-1">
                  <legend className="sr-only">Certificate source</legend>
                  {(
                    [
                      { id: 'file', label: 'Upload file', icon: FileUp },
                      { id: 'paste', label: 'Paste PEM', icon: Clipboard },
                      { id: 'url', label: 'HTTPS URL', icon: Globe },
                    ] as const
                  ).map(({ id, label, icon: Icon }) => (
                    <label key={id} className="min-w-0">
                      <input
                        className="peer sr-only"
                        type="radio"
                        name="certificate-source"
                        checked={source === id}
                        onChange={() => resetSource(id)}
                      />
                      <span className="flex cursor-pointer flex-col items-center justify-center gap-1 rounded-lg px-1 py-2 text-xs font-medium text-ink-muted peer-checked:bg-accent-50 peer-checked:text-accent-700 peer-focus-visible:outline sm:flex-row sm:gap-2">
                        <Icon aria-hidden="true" className="icon-control" />
                        {label}
                      </span>
                    </label>
                  ))}
                </fieldset>
                {source === 'file' && (
                  <div className="surface-card panel-body text-center">
                    <FileUp aria-hidden="true" className="mx-auto mb-3 size-7 text-accent-700" />
                    <h3 className="panel-title">Upload a certificate file</h3>
                    <p className="panel-description mt-1">
                      One PEM-encoded public certificate, up to 64 KiB.
                    </p>
                    <label className="mt-4 inline-block cursor-pointer">
                      <input
                        type="file"
                        aria-label="Certificate file"
                        className="peer sr-only"
                        accept=".pem,.crt,.cer"
                        onChange={(e) => {
                          const file = e.currentTarget.files?.[0]
                          e.currentTarget.value = ''
                          if (file)
                            void run(async () => {
                              if (file.size > 65536)
                                throw Error(
                                  `File is ${file.size.toLocaleString()} bytes. The limit is 65,536 bytes per certificate.`,
                                )
                              choose(await api.previewCertificate(await file.text()))
                            })
                        }}
                      />
                      <span className="action-button action-primary peer-focus-visible:outline">
                        {busy ? 'Reading certificate…' : 'Choose file'}
                      </span>
                    </label>
                  </div>
                )}
                {source === 'paste' && (
                  <label className="grid gap-2 text-sm font-medium">
                    Certificate PEM
                    <textarea
                      className={input + ' font-mono'}
                      rows={7}
                      spellCheck={false}
                      placeholder="-----BEGIN CERTIFICATE-----"
                      value={pem}
                      onChange={(e) => setPem(e.target.value)}
                    />
                    <span className="supporting-copy text-ink-muted">
                      Include the BEGIN and END CERTIFICATE lines.
                    </span>
                  </label>
                )}
                {source === 'url' && (
                  <label className="grid gap-2 text-sm font-medium">
                    HTTPS URL
                    <input
                      className={input}
                      type="url"
                      placeholder="https://erp.example.com"
                      value={url}
                      onChange={(e) => {
                        setURL(e.target.value)
                        setInspection(undefined)
                      }}
                    />
                    <span className="supporting-copy text-ink-muted">
                      Inspect the certificates presented to the control plane, then select one to
                      add.
                    </span>
                  </label>
                )}
                {inspection && (
                  <div className="grid gap-3 surface-card panel-body">
                    {inspection.verifiedPath?.length ? (
                      <p>
                        Server identity verified through{' '}
                        {items.find(
                          (i) => i.fingerprint === inspection.verifiedPath?.at(-1)?.fingerprint,
                        )?.name || inspection.verifiedPath.at(-1)?.subject}
                        . No additional certificate is required for this connection.
                      </p>
                    ) : (
                      <p>
                        Unverified: {inspection.reason}. Confirm the fingerprint with your PKI
                        administrator.
                      </p>
                    )}
                    {inspection.verifiedPath && (
                      <p>
                        {inspection.verifiedPath
                          .map(
                            (c) =>
                              c.subject +
                              (inspection.presented.some(
                                (peer) => peer.fingerprint === c.fingerprint,
                              )
                                ? ' (server)'
                                : ' (local trust)'),
                          )
                          .join(' → ')}
                      </p>
                    )}
                    <p className="text-sm text-ink-muted">
                      Only certificates sent by the server are available to select. Servers often
                      omit their root CA. To trust an omitted root, upload its PEM from your PKI
                      administrator.
                    </p>
                    {inspection.presented.map((c) => (
                      <div
                        className="grid justify-items-start gap-2 border-t border-line pt-3 break-all"
                        key={c.fingerprint}
                      >
                        <p>
                          {c.kind} · {c.subject}
                        </p>
                        <p className="text-sm">
                          Issued by {c.issuer} · expires {new Date(c.notAfter).toLocaleDateString()}
                        </p>
                        <small>{c.fingerprint}</small>
                        <Button
                          disabled={
                            busy ||
                            items.some(
                              (i) => i.fingerprint === c.fingerprint && i.id !== selected?.id,
                            )
                          }
                          onClick={() => choose(c)}
                        >
                          {items.some((i) => i.fingerprint === c.fingerprint)
                            ? 'Already registered'
                            : 'Select certificate'}
                        </Button>
                      </div>
                    ))}
                  </div>
                )}
              </>
            ) : (
              <>
                <label className="grid gap-2 text-sm font-medium">
                  Display name
                  <input
                    ref={displayName}
                    className={input}
                    maxLength={160}
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                  />
                </label>
                {Date.parse(candidate.notAfter) < now && (
                  <ErrorBox>
                    This certificate has expired. Select a valid replacement to save.
                  </ErrorBox>
                )}
                <section className="surface-card panel-body">
                  <h3 className="panel-title mb-4">Certificate details</h3>
                  <Details cert={candidate} now={now} />
                </section>
                <p className="supporting-copy text-ink-muted">
                  {candidate.kind === 'Leaf'
                    ? 'Saving trusts this leaf across the installation. When it is renewed, add its replacement.'
                    : candidate.kind === 'Intermediate CA'
                      ? 'This intermediate CA becomes a trust anchor. Servers can remain trusted through it even if its parent root is removed.'
                      : 'Saving trusts server certificates that chain to this root CA across the installation.'}
                </p>
                {selected && selected.fingerprint !== candidate.fingerprint && (
                  <section className="surface-card panel-body">
                    <h3 className="panel-title mb-3">Certificate replacement</h3>
                    <div className="grid gap-4 sm:grid-cols-2">
                      {(
                        [
                          ['Current', selected],
                          ['Replacement', candidate],
                        ] as const
                      ).map(([label, cert]) => (
                        <div key={label} className="min-w-0">
                          <h4 className="text-sm font-semibold">{label}</h4>
                          <p className="supporting-copy mt-1">
                            {cert.kind === 'Invalid'
                              ? 'Invalid stored certificate'
                              : 'Expires ' + timestamp(cert.notAfter)}
                          </p>
                          {cert.fingerprint && (
                            <p className="mt-2 break-all font-mono text-xs">
                              SHA-256 {cert.fingerprint}
                            </p>
                          )}
                        </div>
                      ))}
                    </div>
                  </section>
                )}
                <div>
                  <Button variant="secondary" onClick={() => resetSource(source)}>
                    <ArrowLeft className="icon-control" />
                    {selected ? 'Replace certificate' : 'Choose another certificate'}
                  </Button>
                </div>
              </>
            )}
            {error && <ErrorBox>{error}</ErrorBox>}
          </div>
        </Modal>
      )}
    </>
  )
}
