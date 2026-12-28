import { Link } from 'react-router-dom'
import type { ReactNode } from 'react'
import { ChevronRight, Layers3, Pencil } from 'lucide-react'
import { TagBadge } from '../Badge'
import { CopyButton, Pill } from '../ui'
import { primary } from '../styles'
export default function ServerHeader({
  back,
  slug,
  title,
  description,
  version,
  enabled,
  editing,
  canEdit,
  onEdit,
  close,
  actions,
  busy,
}: {
  back?: { to: string; label: string }
  slug?: string
  title: string
  description: string
  version?: number
  enabled: boolean
  editing: boolean
  canEdit: boolean
  onEdit?: () => void
  close?: () => void
  actions?: ReactNode
  busy?: boolean
}) {
  return (
    <header className={editing ? 'space-y-2' : 'layout-stack'}>
      <div className="flex items-center gap-2 text-xs text-ink-muted">
        {back ? (
          <Link className="hover:text-accent-700" to={back.to}>
            {back.label}
          </Link>
        ) : (
          <button className="hover:text-accent-700" type="button" disabled={busy} onClick={close}>
            Back to upstreams
          </button>
        )}
        <ChevronRight aria-hidden="true" className="icon-inline" />
        <span className="break-all font-mono">{slug || 'new'}</span>
        {slug && (
          <CopyButton
            value={slug}
            label={back ? 'Copy virtual server slug' : 'Copy upstream slug'}
          />
        )}
      </div>
      <div className="flex flex-wrap items-start justify-between gap-5">
        <div className="flex min-w-0 flex-[1_1_280px] items-start gap-4">
          <div className="flex size-12 shrink-0 items-center justify-center rounded-xl border border-accent-500/15 bg-accent-50 text-accent-700">
            <Layers3 aria-hidden="true" className="icon-hero" />
          </div>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-3">
              <h1 className="page-title break-words">{title}</h1>
              <Pill status={enabled ? 'enabled' : 'disabled'} />
              {version != null && <TagBadge label={`v${version}`} />}
            </div>
            <p className="page-description mt-1.5 max-w-2xl text-sm text-ink-muted">
              {description}
            </p>
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          {actions}
          {!editing && canEdit && onEdit && (
            <button className={primary} type="button" disabled={busy} onClick={onEdit}>
              <Pencil aria-hidden="true" className="icon-inline" />
              Edit upstream
            </button>
          )}
        </div>
      </div>
      {!editing && (
        <p role="status" className="text-xs text-ink-muted">
          {canEdit
            ? 'Read-only configuration. Choose Edit to make changes.'
            : 'Read-only configuration. Editor access is required to make changes.'}
        </p>
      )}
    </header>
  )
}
