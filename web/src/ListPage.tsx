import { Pagination } from './DataTable'
import { pageSize } from './list-page'
export default function ListPage({
  label,
  start,
  total,
  matched,
  onPage,
}: {
  label: string
  start: number
  total: number
  matched: number
  onPage: (page: number) => void
}) {
  return (
    <div className="space-y-2">
      <p role="status" className="text-xs text-ink-muted">
        {matched} of {total} {label}
      </p>
      {matched > pageSize && (
        <Pagination
          label={label + ' pages'}
          page={start / pageSize}
          pageSize={pageSize}
          total={matched}
          onPage={onPage}
        />
      )}
    </div>
  )
}
