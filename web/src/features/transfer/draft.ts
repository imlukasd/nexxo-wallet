// nexxo-fp: 0b6fdc04
import { fields, intentKey, maxLines, problem, type Line, type Problem } from '../../api/contract.ts'
import { parseJSON } from '../../api/http.ts'

type TabStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
// What the user typed so far, valid or not, and why the server refused a line.
export type DraftLine = Line & { problem: Problem | null }
// The key is chosen with the list, not when it is sent. A duplicated tab copies
// both, so confirming the same list twice asks for the same payment.
export type BatchDraft = Readonly<{ version: 1; actor: string; key: string; lines: readonly DraftLine[] }>

export const blankLine: DraftLine = { to: '', amount: '', problem: null }
export const filled = (line: Line) => line.to !== '' || line.amount !== ''

// Accessing sessionStorage itself can throw under browser privacy policies.
export const tabStorage: TabStorage = {
  getItem: name => sessionStorage.getItem(name),
  setItem: (name, value) => sessionStorage.setItem(name, value),
  removeItem: name => sessionStorage.removeItem(name),
}

const slot = (actor: string) => 'nexxo:draft:' + actor
const typed = (value: unknown) => typeof value === 'string' && value.length <= 64

export function newDraft(actor: string, lines: readonly DraftLine[] = [blankLine, blankLine]): BatchDraft {
  return { version: 1, actor, key: crypto.randomUUID(), lines }
}

// A damaged draft is only a lost draft: nothing in it was ever sent.
export function readDraft(storage: TabStorage, actor: string): BatchDraft | null {
  try {
    const value = parseJSON(storage.getItem(slot(actor)) ?? 'null')
    return fields(value, 'version actor key lines') && value.version === 1 && value.actor === actor && intentKey(value.key) &&
      Array.isArray(value.lines) && value.lines.length > 0 && value.lines.length <= maxLines &&
      value.lines.every(line => fields(line, 'to amount problem') && typed(line.to) && typed(line.amount) &&
        (line.problem === null || problem(line.problem))) ? value as BatchDraft : null
  } catch {
    return null
  }
}

export function saveDraft(storage: TabStorage, draft: BatchDraft) {
  try {
    const text = JSON.stringify(draft)
    storage.setItem(slot(draft.actor), text)
    return storage.getItem(slot(draft.actor)) === text
  } catch {
    return false
  }
}

export function dropDraft(storage: TabStorage, actor: string) {
  try {
    storage.removeItem(slot(actor))
    return storage.getItem(slot(actor)) === null
  } catch {
    return false
  }
}
