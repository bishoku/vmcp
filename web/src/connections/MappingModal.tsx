import { useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import Button from '../Button'
import { useConfirm } from '../confirmation'
import { Switch } from '../SelectionControls'
import { input } from '../styles'
import { Modal, ErrorBox } from '../ui'

type Row = { source: string; target: string; required?: boolean; bearer?: boolean }
type Props = {
  rows: Row[]
  limit: number
  onApply: (rows: Row[]) => void
  onClose: () => void
} & ({ kind: 'headers' } | { kind: 'rest' | 'mcp'; namespace: string })

const headerName = /^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,128}$/

export default function MappingModal(props: Props) {
  const { kind, limit, onClose, onApply } = props
  const [draft, setDraft] = useState(props.rows)
  const [error, setError] = useState('')
  const confirm = useConfirm()
  const headers = kind === 'headers'
  const target = kind !== 'mcp'
  const apply = () => {
    if (headers && draft.some((r) => !headerName.test(r.source) || !headerName.test(r.target)))
      return setError('Enter a valid source and target header for every mapping.')
    if (!headers && draft.some((r) => !/^[A-Za-z0-9_-]{1,128}$/.test(r.source)))
      return setError(
        'Use letters, digits, underscores or hyphens for each source field (1–128 characters).',
      )
    if (!headers && new Set(draft.map((r) => r.source)).size !== draft.length)
      return setError('Each source field in the namespace must be unique.')
    if (target && draft.some((r) => !headerName.test(r.target)))
      return setError('Enter a valid target header for every field.')
    if (target && new Set(draft.map((r) => r.target.toLowerCase())).size !== draft.length)
      return setError('Each target header must be unique.')
    onApply(draft)
  }
  const noun = headers ? 'mapping' : 'field'
  return (
    <Modal
      title={headers ? 'Configure request header mappings' : 'Configure context fields'}
      size="wide"
      description="Changes are added to your upstream draft. Save the upstream to apply them."
      onClose={onClose}
      footer={
        <div className="flex justify-end gap-3">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={apply}>
            {headers ? 'Use mappings' : 'Use fields'}
          </Button>
        </div>
      }
    >
      <div className="space-y-4">
        <div className="surface-card @container space-y-3 bg-surface p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="min-w-0">
              <h3 className="panel-title break-all">
                {props.kind === 'headers' ? 'Header mappings' : props.namespace}
              </h3>
              <p className="text-xs text-ink-muted">
                {draft.length} of {limit} {headers ? 'mappings' : 'fields'}
              </p>
            </div>
            <Button
              disabled={draft.length >= limit}
              onClick={() => setDraft([...draft, { source: '', target: '' }])}
            >
              <Plus className="icon-control" aria-hidden="true" />
              {headers ? 'Add header mapping' : 'Add context field'}
            </Button>
          </div>
          {error && <ErrorBox>{error}</ErrorBox>}
          {draft.length > 0 && (
            <div className="space-y-2 border-t border-line pt-3">
              {draft.map((r, i) => {
                const change = (patch: Partial<Row>) => {
                  setError('')
                  setDraft(draft.map((v, j) => (i === j ? { ...v, ...patch } : v)))
                }
                const heading = i === 0 ? 'mb-1 block' : 'mb-1 block @min-[37rem]:sr-only'
                return (
                  <div
                    key={i}
                    className={`grid items-end gap-x-3 gap-y-1 ${target ? 'grid-cols-2 @min-[37rem]:grid-cols-[1fr_1fr_auto]' : 'grid-cols-[minmax(0,1fr)_auto]'}`}
                  >
                    <label className="min-w-0 text-xs">
                      <span className={heading}>
                        {headers ? 'Incoming header' : 'Source field'}
                      </span>
                      <input
                        aria-label={`${headers ? 'Source header' : 'Context field'} ${i + 1}`}
                        className={input}
                        value={r.source}
                        onChange={(e) =>
                          change({
                            source: e.target.value,
                            target: headers && r.target === r.source ? e.target.value : r.target,
                          })
                        }
                      />
                    </label>
                    {target && (
                      <label className="min-w-0 text-xs">
                        <span className={heading}>
                          {headers ? 'Upstream header' : 'Target HTTP header'}
                        </span>
                        <input
                          aria-label={`${headers ? 'Target header' : 'Context header'} ${i + 1}`}
                          className={input}
                          value={r.target}
                          onChange={(e) => change({ target: e.target.value })}
                        />
                      </label>
                    )}
                    <div
                      className={`flex flex-wrap items-center gap-x-3 @min-[37rem]:gap-x-4 ${target ? 'col-span-2 @min-[37rem]:col-span-1' : ''}`}
                    >
                      <Switch
                        variant="plain"
                        label="Required"
                        aria-label={`Require ${headers ? 'header' : 'context field'} ${i + 1}`}
                        checked={!!r.required}
                        onChange={(e) => change({ required: e.target.checked })}
                      />
                      {kind === 'rest' && (
                        <Switch
                          variant="plain"
                          label="Bearer"
                          aria-label={`Bearer prefix for field ${i + 1}`}
                          checked={!!r.bearer}
                          onChange={(e) => change({ bearer: e.target.checked })}
                        />
                      )}
                      <Button
                        variant="ghost"
                        iconOnly
                        className="ml-auto"
                        title={headers ? 'Remove mapping' : 'Remove context field'}
                        aria-label={`Remove ${headers ? 'mapping' : 'context field'} ${i + 1}`}
                        onClick={async () => {
                          if (
                            await confirm({
                              title: headers ? 'Remove mapping?' : 'Remove context field?',
                              description: `Remove ${r.source ? '“' + r.source + '”' : noun + ' ' + (i + 1)}${r.target ? ' → ' + r.target : ''} from this draft?`,
                              confirmLabel: `Remove ${noun}`,
                            })
                          ) {
                            setError('')
                            setDraft(draft.filter((_, j) => i !== j))
                          }
                        }}
                      >
                        <Trash2 aria-hidden="true" className="icon-control" />
                      </Button>
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </div>
        <p className="text-xs text-ink-muted">
          {headers
            ? 'Missing optional headers are omitted. Missing required headers stop the tool call before it reaches the upstream. Targets must not conflict with static headers or caller context mappings.'
            : kind === 'rest'
              ? 'Use Bearer only for Authorization. A missing required field stops the tool call.'
              : 'Selected fields retain their namespace. A missing required field stops the tool call.'}
        </p>
      </div>
    </Modal>
  )
}
