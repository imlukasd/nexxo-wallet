// nexxo-fp: 4a9b2954
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { seal, size } from '../src/seal.ts'

const picture = (id: string) => {
  const { cells, tone } = seal(id)
  return tone + ':' + cells.map(cell => [cell.column, cell.row, cell.level, cell.accent].join()).join(' ')
}

test('one transfer ID always gives the same seal', () => {
  const id = randomUUID()
  assert.equal(picture(id), picture(id))
})

test('a seal stays inside its coin and is never nearly empty', () => {
  for (let run = 0; run < 500; run++) {
    const { cells } = seal(randomUUID())
    assert.ok(cells.length > 80, 'only ' + cells.length)
    assert.ok(cells.every(cell => Math.hypot(cell.column, cell.row) < size / 2 && cell.level >= 1 && cell.level <= 5))
  }
})

// A shape with a mirror line has no bent arms that all turn one way.
test('every seal is the same on the left and on the right', () => {
  for (let run = 0; run < 1000; run++) {
    const { cells } = seal(randomUUID())
    const at = new Map(cells.map(cell => [cell.column + ' ' + cell.row, cell]))
    assert.ok(cells.every(cell => {
      const twin = at.get(-cell.column + ' ' + cell.row)
      return twin?.level === cell.level && twin.accent === cell.accent
    }))
  }
})

test('seals of different transfers rarely repeat, and one changed digit gives another seal', () => {
  const seen = new Set(Array.from({ length: 2000 }, () => picture(randomUUID())))
  assert.ok(seen.size > 1985, 'only ' + seen.size)
  const id = '4b1c7d52-0f3e-4a86-9c21-7e5d90ab3f14'
  const near = [...id].flatMap((char, at) => char === '-' ? [] : [id.slice(0, at) + (char === '0' ? '1' : '0') + id.slice(at + 1)])
  assert.ok(near.every(other => picture(other) !== picture(id)))
})
