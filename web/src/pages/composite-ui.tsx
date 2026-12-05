import { type Team } from '../api'
import { input } from '../styles'

export function TeamField({
  teams,
  value,
  onChange,
  disabled = false,
}: {
  teams: Team[]
  value: string
  onChange: (team: string) => void
  disabled?: boolean
}) {
  return (
    <label>
      Owner scope
      <select
        className={input}
        disabled={disabled}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">Tenant-wide</option>
        {value && !teams.some((t) => t.slug === value) && <option value={value}>{value}</option>}
        {teams.map((t) => (
          <option key={t.slug} value={t.slug}>
            Team · {t.name} ({t.slug})
          </option>
        ))}
      </select>
    </label>
  )
}
