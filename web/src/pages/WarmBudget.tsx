import { useState } from 'react'
import type { PluginInventory } from '../api'
import { input } from '../styles'

// The control plane has no live pod configuration. Model one gateway using
// saved selections and operator overrides without querying the data plane.
export function WarmBudget({ inventory }: { inventory: PluginInventory }) {
  const [fallback, setFallback] = useState('0')
  const [budget, setBudget] = useState('')
  const [counts, setCounts] = useState<Record<string, string>>({})
  const selections = new Map<string, number>()
  for (const u of inventory.uses)
    if (u.enabled && u.server) selections.set(u.pluginId, (selections.get(u.pluginId) ?? 0) + 1)
  const rows = inventory.items
    .filter((v) => v.enabled)
    .map((v) => {
      const count = counts[v.id] ?? String(selections.get(v.id) ?? 0)
      const idle = v.settings.pool.minIdle ?? whole(fallback)
      const mib = whole(count) * idle * v.settings.memoryMiB
      return { v, count, idle, mib }
    })
  const total = rows.reduce((sum, row) => sum + row.mib, 0)
  const remaining = whole(budget) - total
  return (
    <details className="surface-card space-y-4 p-5">
      <summary className="cursor-pointer font-semibold">
        Estimate warm memory per gateway pod
      </summary>
      <p className="text-sm">
        Planning values stay in this page. Enter the pod settings. The estimate starts with one pool
        per saved virtual server selection on enabled upstreams. Adjust counts for shared pools,
        pending publications or planned changes. Live reservations are available in gateway
        telemetry.
      </p>
      <div className="grid gap-4 sm:grid-cols-2">
        <label>
          Gateway minimum idle (default 0)
          <input
            className={input}
            type="number"
            min={0}
            value={fallback}
            onChange={(e) => setFallback(e.target.value)}
          />
        </label>
        <label>
          Pod WASM budget (MiB)
          <input
            className={input}
            type="number"
            min={0}
            placeholder="Optional"
            value={budget}
            onChange={(e) => setBudget(e.target.value)}
          />
        </label>
      </div>
      {rows.map(({ v, count, idle, mib }) => (
        <div key={v.id} className="grid items-end gap-3 sm:grid-cols-2">
          <label className="break-all">
            Pools for {v.name} {v.version} ({v.team || 'tenant'})
            <input
              type="number"
              min={0}
              className={input}
              value={count}
              onChange={(e) => setCounts({ ...counts, [v.id]: e.target.value })}
            />
          </label>
          <p>
            {Number.isSafeInteger(mib)
              ? `${count} pools × ${idle} idle × ${v.settings.memoryMiB} MiB = ${mib} MiB`
              : 'Enter whole non-negative values.'}
          </p>
        </div>
      ))}
      <p aria-live="polite" className="font-semibold">
        {Number.isSafeInteger(total)
          ? `Estimated warm target: ${total} MiB per pod.`
          : 'Check the planning values.'}
        {budget !== '' &&
          Number.isSafeInteger(remaining) &&
          (Number(budget) === 0
            ? ' Composite execution is disabled.'
            : remaining < 0
              ? ` Exceeds budget by ${-remaining} MiB.`
              : ` ${remaining} MiB left in the WASM budget.`)}
      </p>
      <p className="text-sm">
        Leave room for active calls, startup probes and overlapping versions. Compiled code, Go heap
        and HTTP buffers also need pod memory outside this budget.
      </p>
    </details>
  )
}
function whole(value: string) {
  const n = Number(value)
  return value !== '' && Number.isSafeInteger(n) && n >= 0 ? n : NaN
}
