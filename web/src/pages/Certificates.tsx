import { useEffect, useState, useRef } from 'react'
import { Badge } from '../Badge'
import { EmptyState, LoadingState } from '../Feedback'
import { useNotifications } from '../notifications'
import { CalendarClock, ShieldCheck, FileUp, Plus, Globe, Clipboard, ArrowLeft } from 'lucide-react'
import { api, ApiError, type ManagedCertificate, type CertificateInspection } from '../api'
import Button from '../Button'
import { DataTable, RowActions } from '../DataTable'
import { ServerPanel } from '../connections/ServerPanels'
import { useTableSort } from '../table-sorting'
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
  const [chain, setChain] = useState<ManagedCertificate[]>([])
  const [choices, setChoices] = useState<Record<string, string>>({})
  const confirm = useConfirm()
  const { notify } = useNotifications()
  const [source, setSource] = useState<'file' | 'paste' | 'url'>('file')
  const displayName = useRef<HTMLInputElement>(null)
  function resetSource(next: typeof source) {
    setChain([])
    setChoices({})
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
  async function preview(raw: string) {
    const { items: entries } = await api.previewCertificateChain(raw)
    if (entries.length === 1) {
      choose(entries[0])
      return
    }
    setNow(Date.now())
    setChain(entries)
    setChoices({})
  }
  const chosen = chain.filter((c) => Object.hasOwn(choices, c.fingerprint))
  async function importSelection() {
    try {
      await api.importCertificates(
        chosen.map((c) => ({ name: choices[c.fingerprint], pem: c.pem })),
      )
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        const latest = await api.certificates()
        setItems(latest.items)
        setChoices((previous) =>
          Object.fromEntries(
            Object.entries(previous).filter(
              ([fp]) => !latest.items.some((c) => c.fingerprint === fp),
            ),
          ),
        )
      }
      throw e
    }
    notify({
      title: `${chosen.length} ${chosen.length === 1 ? 'certificate' : 'certificates'} added`,
      description: restart,
    })
    close()
    await load()
  }
  function edit(c?: ManagedCertificate) {
    setNow(Date.now())
    setChain([])
    setChoices({})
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
  const sorting = useTableSort(items, {
    Certificate: (c) => c.name,
    Type: (c) => c.kind,
    Expires: (c) => (c.kind === 'Invalid' ? null : Date.parse(c.notAfter)),
  })
  function showDetails(c: ManagedCertificate) {
    setNow(Date.now())
    setSelected(c)
    setMode('view')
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
        <ServerPanel
          title="Managed certificates"
          icon={ShieldCheck}
          description={
            items.length === 1 ? '1 saved certificate' : `${items.length} saved certificates`
          }
        >
          {items.length === 0 ? (
            <EmptyState
              compact
              icon={ShieldCheck}
              title="No managed certificates"
              description="Add a certificate when a service uses your organization’s private certificate authority."
            />
          ) : (
            <DataTable
              caption="Managed certificates"
              columns={['Certificate', 'Type', 'Expires', 'Validity', 'Actions']}
              actions={4}
              sorting={sorting}
            >
              {sorting.rows.map((c) => (
                <tr key={c.id}>
                  <td className="max-w-80">
                    <button
                      className="break-all text-left text-sm font-medium text-accent-700 hover:underline"
                      onClick={() => showDetails(c)}
                    >
                      {c.name}
                    </button>
                    {c.fingerprint && (
                      <p
                        className="mt-1 font-mono text-[11px] text-ink-muted"
                        title={c.fingerprint}
                      >
                        SHA-256 · {c.fingerprint.slice(0, 16)}…
                      </p>
                    )}
                  </td>
                  <td className="text-sm">{c.kind}</td>
                  <td className="whitespace-nowrap text-xs text-ink-muted">
                    {c.kind === 'Invalid' ? '—' : new Date(c.notAfter).toLocaleDateString()}
                  </td>
                  <td>{validity(c, now)}</td>
                  <td>
                    <RowActions label={`Actions for ${c.name}`}>
                      <Button onClick={() => showDetails(c)}>Details</Button>
                    </RowActions>
                  </td>
                </tr>
              ))}
            </DataTable>
          )}
        </ServerPanel>
      ) : (
        !error && <LoadingState label="Loading certificates…" />
      )}
      {mode === 'view' && selected && (
        <Modal
          size="wide"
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
            chain.length && !candidate
              ? selected
                ? 'Select one certificate to replace this record.'
                : 'Select the certificates to trust across this installation.'
              : candidate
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
              ) : chain.length ? (
                selected ? null : (
                  <Button
                    variant="primary"
                    loading={busy}
                    disabled={!chosen.length || chosen.some((c) => !choices[c.fingerprint].trim())}
                    onClick={() => void run(importSelection)}
                  >
                    Import selected ({chosen.length})
                  </Button>
                )
              ) : source === 'paste' ? (
                <Button
                  variant="primary"
                  disabled={!pem.trim()}
                  loading={busy}
                  onClick={() => void run(async () => preview(pem))}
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
            {!candidate && chain.length > 0 ? (
              <>
                <fieldset className="grid min-w-0 gap-3">
                  <legend className="panel-title mb-3">
                    Certificates in file ({chain.length})
                  </legend>
                  {chain.map((c) => {
                    const saved = items.find((item) => item.fingerprint === c.fingerprint)
                    const blocked =
                      Boolean(saved && saved.id !== selected?.id) || Date.parse(c.notAfter) < now
                    const checked = Object.hasOwn(choices, c.fingerprint)
                    return (
                      <div
                        className="surface-card panel-body min-w-0 grid gap-2"
                        key={c.fingerprint}
                      >
                        <label className="flex items-start gap-3">
                          {selected ? (
                            <input
                              aria-label={c.subject || c.fingerprint}
                              type="radio"
                              name="replacement"
                              disabled={blocked}
                              onChange={() => choose(c)}
                            />
                          ) : (
                            <input
                              type="checkbox"
                              checked={checked}
                              disabled={blocked}
                              onChange={(e) => {
                                const next = { ...choices }
                                if (e.target.checked)
                                  next[c.fingerprint] = (c.subject || c.fingerprint).slice(0, 160)
                                else delete next[c.fingerprint]
                                setChoices(next)
                              }}
                            />
                          )}
                          <span className="min-w-0">
                            <strong className="block break-all">
                              {c.subject || c.fingerprint}
                            </strong>
                            <span className="text-xs text-ink-muted">
                              {c.kind} ·{' '}
                              {saved ? 'Already registered' : 'Expires ' + timestamp(c.notAfter)}
                            </span>
                          </span>
                        </label>
                        <p className="supporting-copy break-all">Issued by {c.issuer}</p>
                        <p className="text-xs font-mono break-all">SHA-256 {c.fingerprint}</p>
                        <div>{validity(c, now)}</div>
                        {checked && (
                          <label className="grid gap-1 text-sm font-medium">
                            Display name
                            <input
                              className={input}
                              maxLength={160}
                              value={choices[c.fingerprint]}
                              onChange={(e) =>
                                setChoices({ ...choices, [c.fingerprint]: e.target.value })
                              }
                            />
                          </label>
                        )}
                      </div>
                    )
                  })}
                </fieldset>
                <div>
                  <Button onClick={() => resetSource(source)}>Choose another source</Button>
                </div>
              </>
            ) : !candidate ? (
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
                      Choose a public PEM certificate or chain. Up to 16 certificates, 64 KiB each
                      and 512 KiB per file.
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
                              if (file.size > 512 * 1024)
                                throw Error(
                                  `File is ${file.size.toLocaleString()} bytes. The file limit is 512 KiB.`,
                                )
                              await preview(await file.text())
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
                      Paste one certificate or a chain, including the BEGIN and END CERTIFICATE
                      lines.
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
