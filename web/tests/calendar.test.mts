// nexxo-fp: 51ba3b0d
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { test } from 'node:test'
import { anyTime, dateValue, edgesOf, pageOf, periodAt, readDate, spanOf, turn, type Unit } from '../src/features/wallet/calendar.ts'

const now = new Date(2026, 11, 29, 18, 30)
const seconds = (...parts: [number, number, number, number?]) => new Date(...parts).getTime() / 1000

test('HIST-01: a page of every unit is covered by its periods without a gap', () => {
  for (const [unit, count] of [['hours', 24], ['days', 31], ['months', 12]] as [Unit, number][]) {
    const edges = edgesOf(unit, pageOf(unit, now))
    if (unit !== 'hours') assert.equal(edges.length - 1, count)
    assert.equal(edges[0], pageOf(unit, now).getTime() / 1000)
    assert.equal(edges.at(-1), turn(unit, pageOf(unit, now), 1).getTime() / 1000)
    assert.ok(edges.every((edge, index) => !index || edge > (edges[index - 1] ?? 0)))
    assert.ok(edges.length <= 33, 'More than one question may ask for')
  }
  assert.equal(edgesOf('days', new Date(2028, 1, 1)).length - 1, 29)
})

test('HIST-01: a moment belongs to the period that begins with it', () => {
  const edges = [10, 20, 30]
  assert.deepEqual([5, 10, 19, 20, 29, 30, 99].map(moment => periodAt(edges, moment)), [0, 0, 0, 1, 1, 1, 1])
})

// Node reads the time zone at its start, so each zone gets a process of its own.
test('HIST-01: days keep their real length when the clocks change', () => {
  const file = JSON.stringify(new URL('../src/features/wallet/calendar.ts', import.meta.url).href)
  const script = `const { edgesOf } = await import(${file})
    const hours = (...day) => edgesOf('hours', new Date(...day)).length - 1
    const month = edgesOf('days', new Date(2026, 2, 1))
    console.log(JSON.stringify([hours(2026, 2, 29), hours(2026, 9, 25), hours(2026, 5, 1), month.length - 1, (month[29] - month[28]) / 3600]))`
  const run = (zone: string) => {
    const { stdout, stderr } = spawnSync(process.execPath, ['--input-type=module', '-e', script], { env: { ...process.env, TZ: zone }, encoding: 'utf8' })
    assert.ok(stdout, stderr)
    return JSON.parse(stdout) as unknown
  }
  assert.deepEqual(run('Europe/Berlin'), [23, 25, 24, 31, 23])
  assert.deepEqual(run('Asia/Ho_Chi_Minh'), [24, 24, 24, 31, 24])
})

test('HIST-01: a range holds its first and its last day completely', () => {
  assert.equal(spanOf(anyTime, now), null)
  assert.deepEqual(spanOf({ ...anyTime, name: 'today' }, now), [seconds(2026, 11, 29), seconds(2026, 11, 30)])
  assert.deepEqual(spanOf({ ...anyTime, name: 'week' }, now), [seconds(2026, 11, 23), seconds(2026, 11, 30)])
  assert.deepEqual(spanOf({ ...anyTime, name: 'thisMonth' }, now), [seconds(2026, 11, 1), seconds(2027, 0, 1)])
  assert.deepEqual(spanOf({ name: 'custom', from: '2026-01-02', to: '2026-01-02' }, now), [seconds(2026, 0, 2), seconds(2026, 0, 3)])
  for (const [from, to] of [['2026-01-03', '2026-01-02'], ['', '2026-01-02'], ['2026-02-30', '2026-03-01']] as const) {
    assert.equal(spanOf({ name: 'custom', from, to }, now), null)
  }
  assert.equal(dateValue(readDate('2026-03-05') ?? now), '2026-03-05')
  for (const bad of ['', '2026-2-3', '2026-13-01', '1969-01-01']) assert.equal(readDate(bad), null)
})
