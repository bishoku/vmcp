import { expect, test } from 'vitest'
import type { AuditEvent } from '../api'
import { timeline } from './audit-timeline'

test('siblings share a microsecond axis, descendants stay grouped and incomplete spans remain points', () => {
  const span = (
    id: string,
    parent: string,
    start: number,
    end?: number,
  ): [string, AuditEvent[]] => [
    id,
    [start, ...(end === undefined ? [] : [end])].map(
      (us, i) =>
        ({
          operationId: id,
          parentOperationId: parent,
          stage: i ? 'outcome' : 'admission',
          time: '2026-12-05T10:00:00.' + String(us).padStart(6, '0') + 'Z',
        }) as AuditEvent,
    ),
  ]
  const t = timeline([
    span('b', 'root', 40, 90),
    span('a', 'root', 30, 100),
    span('http', 'a', 50, 80),
    span('root', '', 10, 110),
    span('partial', 'missing', 85),
  ])
  expect(t.range).toBe(100)
  expect(t.ordered.map((s) => [s.id, s.depth, s.start - t.origin, s.duration])).toEqual([
    ['root', 0, 0, 100],
    ['a', 1, 20, 70],
    ['http', 2, 40, 30],
    ['b', 1, 30, 50],
    ['partial', 0, 75, undefined],
  ])
})
