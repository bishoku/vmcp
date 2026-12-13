import type { RESTOperation } from '../api'
import { parameterBehavior } from './rest-parameters'
import RESTToolPreview from './RESTToolPreview'
import { restToolPreview, schemaObject } from './rest-tool-preview'

import { SchemaView } from './ToolViews'
import { formatLabel, inputCounts } from './rest-operation-summary'
export default function RESTOperationDetails({ operation: op }: { operation: RESTOperation }) {
  const tool = restToolPreview(op)
  const shape = schemaObject(tool.outputSchema.properties.result)
  const selected = op.responseFieldPaths?.map((path) => path.join(' → '))
  const fields = selected?.length ? selected : op.responseFields
  return (
    <div className="layout-stack min-w-0 text-sm [overflow-wrap:anywhere]">
      <section className="surface-card panel-body">
        <p className="text-xs text-ink-muted">
          {op.enabled ? 'Enabled' : 'Disabled'} ·{' '}
          {op.readOnly ? 'Read-only' : 'Not marked read-only'} · {formatLabel(op)}
        </p>
        {op.description && <p>{op.description}</p>}
      </section>
      <section className="surface-card panel-body layout-stack">
        <h3 className="font-semibold">HTTP request</h3>
        <code className="break-all">
          {op.method} {op.path}
        </code>
        <p>Success · {op.successStatuses?.join(', ') || 'All 2xx'}</p>
        <code className="block">
          Accept: {op.responseFormat === 'text' ? 'text/plain' : 'application/json'}
        </code>
      </section>
      <section className="surface-card panel-body layout-stack">
        <h3 className="font-semibold">Agent inputs</h3>
        <p>{inputCounts(op)}</p>
        <ul className="divide-y divide-line [&>li]:py-2">
          {op.parameters.map((p) => (
            <li key={p.in + p.name}>
              <code>{p.name}</code> · {p.in} · {String(p.schema.type)} · {parameterBehavior(p)}
            </li>
          ))}
          {Object.keys(tool.inputSchema.properties)
            .filter((name) => !op.parameters.some((p) => p.name === name))
            .map((name) => (
              <li key={name}>
                <code>{name}</code> · JSON request body ·{' '}
                {tool.inputSchema.required.includes(name) ? 'Required' : 'Optional'}
              </li>
            ))}
        </ul>
      </section>
      <section className="surface-card panel-body layout-stack">
        <h3 className="font-semibold">Agent result</h3>
        <p>
          <code>result</code> · {formatLabel(op)} ·{' '}
          {String(shape.type ?? 'schema-defined JSON value')}
        </p>
        {!!fields?.length && <p>Selected fields: {fields.join(', ')}</p>}
      </section>
      <details className="surface-card panel-body">
        <summary>Input schema</summary>
        <SchemaView label="Agent inputs" schema={tool.inputSchema} />
      </details>
      {op.responseSchema !== undefined && (
        <details className="surface-card panel-body">
          <summary>HTTP response schema</summary>
          <SchemaView label="HTTP response" schema={op.responseSchema} />
        </details>
      )}
      <details className="surface-card panel-body">
        <summary>Agent output schema</summary>
        <SchemaView label="Agent output" schema={tool.outputSchema} />
      </details>
      <details className="surface-card panel-body">
        <summary className="cursor-pointer font-medium text-accent-700">
          Full MCP tool definition
        </summary>
        <RESTToolPreview operation={op} />
      </details>
    </div>
  )
}
