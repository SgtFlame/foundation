import type { GroupChoice } from '../../../services/Groups.ts'

type Level = 'manages' | 'uses' | 'reads'

function levelOf(words: string): Level {
  if (/\b(manager|admin|administrator|owner|lead|head|publisher)\b/i.test(words)) return 'manages'
  if (/\b(viewer|reader|read|guest|observer|auditor)\b/i.test(words)) return 'reads'
  return 'uses'
}

// The role of an app to start a group role with: a Manager gets the one
// that manages it, or uses it when none does, a Member the one that uses
// it, a Reader only one that reads it. Undefined when nothing fits, which
// leaves the cell empty rather than giving more than its name says.
export function suggest(groupRole: string, choices: GroupChoice[]): GroupChoice | undefined {
  const at = (level: Level) => choices.find((c) => levelOf(`${c.appRole} ${c.name}`) === level)
  const level = levelOf(groupRole)
  return at(level) ?? (level === 'manages' ? at('uses') : undefined)
}
