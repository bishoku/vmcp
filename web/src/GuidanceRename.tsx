import { useState } from 'react'
import { btn, input } from './styles'
import { useConfirm } from './confirmation'
export default function GuidanceRename({
  name,
  taken,
  usage,
  onRename,
}: {
  name: string
  taken: string[]
  usage: string
  onRename: (next: string) => void
}) {
  const [next, setNext] = useState<string | null>(null)
  const confirm = useConfirm()
  if (next === null)
    return (
      <button
        type="button"
        className={btn}
        aria-label={'Rename ' + name}
        onClick={() => setNext(name)}
      >
        Rename
      </button>
    )
  const valid = /^[A-Za-z][A-Za-z0-9_.-]{0,63}$/.test(next) && !taken.includes(next)
  return (
    <div className="flex flex-wrap gap-2">
      <input
        aria-label="New name"
        value={next}
        onChange={(e) => setNext(e.target.value)}
        className={input}
      />
      {!valid && next !== name && (
        <p className="text-xs text-red-700">
          Choose a unique name starting with a letter, up to 64 letters, digits, dots, underscores
          or hyphens.
        </p>
      )}
      <button type="button" className={btn} onClick={() => setNext(null)}>
        Cancel rename
      </button>
      <button
        type="button"
        className={btn}
        disabled={!valid}
        onClick={async () => {
          if (
            !usage ||
            (await confirm({
              title: 'Rename ' + name + ' to ' + next + '?',
              description: 'Update matching references in ' + usage + '.',
              confirmLabel: 'Rename',
            }))
          ) {
            onRename(next)
            setNext(null)
          }
        }}
      >
        {usage ? 'Update references' : 'Apply name'}
      </button>
    </div>
  )
}
