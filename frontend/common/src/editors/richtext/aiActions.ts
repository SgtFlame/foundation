// The rich-text editor's AI actions (forge 35b-5): each sends the chat a
// message about the selection, in the ✍️ Writer mode, which answers with
// suggestions (docs.suggest) the person accepts or rejects in place. The
// writing actions (forge 35f-1) continue, rewrite in the project's voice,
// critique (as comments), tighten and expand.

export type AiAction = 'ask' | 'summarize' | 'rewrite' | 'table' | 'continue' | 'voice' | 'critique' | 'tighten' | 'expand'
  | 'steps' | 'reference' | 'glossary' | 'releaseNotes'
  | 'continuity' | 'knows' | 'name' | 'bible'
  | 'plausible' | 'timeline' | 'explainTech'
  | 'scan' | 'checkForm' | 'alternatives' | 'rhymes'

export interface AiRequest {
  action: AiAction
  text: string // the selected text, empty for the whole document
  instruction?: string // Ask AI…'s
}

export const writerMode = 'docsWriter'

// The 📘 Technical writer (forge 35f-2), which its actions ask
export const technicalMode = 'docsTechWriter'

// The 🐉 Fantasy writer (forge 35f-3), which its actions ask
export const fantasyMode = 'docsFantasyWriter'

// The 🚀 Sci-fi writer (forge 35f-4), which its actions ask
export const sciFiMode = 'docsSciFiWriter'

// The 🪶 Poetry writer (forge 35f-5), which its actions ask
export const poetryMode = 'docsPoetryWriter'

export const aiActions: { action: AiAction; title: string; needsText: boolean; mode?: string }[] = [
  { action: 'ask', title: 'Ask AI…', needsText: false },
  { action: 'summarize', title: 'Summarize', needsText: true },
  { action: 'rewrite', title: 'Rewrite', needsText: true },
  { action: 'table', title: 'Make a table', needsText: true },
  { action: 'continue', title: 'Continue', needsText: true },
  { action: 'voice', title: 'Rewrite in my voice', needsText: true },
  { action: 'critique', title: 'Critique', needsText: true },
  { action: 'tighten', title: 'Tighten', needsText: true },
  { action: 'expand', title: 'Expand', needsText: true },
  { action: 'steps', title: 'Turn into steps', needsText: true, mode: technicalMode },
  { action: 'reference', title: 'Write the reference from this code', needsText: true, mode: technicalMode },
  { action: 'glossary', title: 'Check against the glossary', needsText: false, mode: technicalMode },
  { action: 'releaseNotes', title: 'Summarize for release notes', needsText: true, mode: technicalMode },
  { action: 'continuity', title: 'Check continuity', needsText: false, mode: fantasyMode },
  { action: 'knows', title: 'What does this character know here?', needsText: true, mode: fantasyMode },
  { action: 'name', title: 'Name a place or person', needsText: true, mode: fantasyMode },
  { action: 'bible', title: 'Summarize the chapter for the bible', needsText: false, mode: fantasyMode },
  { action: 'plausible', title: 'Is this plausible?', needsText: true, mode: sciFiMode },
  { action: 'timeline', title: 'Check the timeline', needsText: false, mode: sciFiMode },
  { action: 'explainTech', title: 'Explain this technology as a character would', needsText: true, mode: sciFiMode },
  { action: 'scan', title: 'Scan the meter', needsText: false, mode: poetryMode },
  { action: 'checkForm', title: 'Check against the form', needsText: false, mode: poetryMode },
  { action: 'alternatives', title: 'Offer alternative lines', needsText: true, mode: poetryMode },
  { action: 'rhymes', title: 'Find rhymes', needsText: true, mode: poetryMode },
]

// The chat mode an action asks: the Technical writer for its own, else
// the Writer
export function modeOf(action: AiAction): string {
  return aiActions.find((a) => a.action === action)?.mode ?? writerMode
}

const maxQuote = 4000

function quote(text: string): string {
  const t = text.length > maxQuote ? `${text.slice(0, maxQuote)}…` : text
  return t
    .split('\n')
    .map((l) => `> ${l}`)
    .join('\n')
}

// The chat message for a request about page (a docs page's id), or the
// open document when there is none
export function aiMessage(r: AiRequest, page?: string): string {
  const doc = page ? `page ${page}` : 'the open document'
  const passage = r.text.trim() ? `\n\n${quote(r.text.trim())}` : ''
  switch (r.action) {
    case 'summarize':
      return `Summarize this passage of ${doc}, adding the summary after it:${passage}`
    case 'rewrite':
      return `Rewrite this passage of ${doc} so it reads better, keeping its meaning:${passage}`
    case 'table':
      return `Turn this passage of ${doc} into a table, added after it:${passage}`
    case 'continue':
      return `Continue ${doc} after this passage, in the same voice, as a suggestion added after it:${passage}`
    case 'voice':
      return `Rewrite this passage of ${doc} in my voice, as the writing project's style profile and examples describe it:${passage}`
    case 'critique':
      return `Critique this passage of ${doc} as comments on the lines they are about (run docs.check first), without changing the text:${passage}`
    case 'tighten':
      return `Tighten this passage of ${doc}: the same meaning in fewer words, cutting repetition and filler:${passage}`
    case 'expand':
      return `Expand this passage of ${doc} with more detail and examples, keeping its voice:${passage}`
    case 'steps':
      return `Turn this passage of ${doc} into numbered steps, one action a step, as a suggestion:${passage}`
    case 'reference':
      return `Write the reference for this code from ${doc}, as a table of what the code shows and nothing more, added after it:${passage}`
    case 'glossary':
      return passage
        ? `Check this passage of ${doc} against the project's glossary (docs.check), and suggest the preferred terms:${passage}`
        : `Check ${doc} against the project's glossary (docs.check), and suggest the preferred terms.`
    case 'releaseNotes':
      return `Summarize this passage of ${doc} for release notes, one line per change under New, Changed and Fixed, added after it:${passage}`
    case 'continuity':
      return `Check the continuity of ${doc} against its story bible (run docs.checkContinuity), and sum up what it found.`
    case 'knows':
      return `What does the character in this passage of ${doc} know at this point, from the chapters and story events before it? Say what they do not know yet.${passage}`
    case 'name':
      return `Offer names that fit the story bible's cultures for what this passage of ${doc} needs named, none too like a name already in the bible:${passage}`
    case 'bible':
      return passage
        ? `Summarize this passage of ${doc} for the story bible: what it adds or changes for each entry it touches, proposing new entries with chronicle.proposeEntry:${passage}`
        : `Summarize ${doc} for the story bible: what it adds or changes for each entry it touches, proposing new entries with chronicle.proposeEntry.`
    case 'plausible':
      return `Is this passage of ${doc} plausible, at the project's hardness? Work any travel times and light delays out with science.travelTime and science.lightDelay, and say what the book would need to make it work:${passage}`
    case 'timeline':
      return `Check the timeline of ${doc} against the story bible's events, working journeys out with science.travelTime, and comment on what does not fit.`
    case 'explainTech':
      return `Explain the technology in this passage of ${doc} the way the viewpoint character would, from its bible entry and never beyond its limits:${passage}`
    case 'scan':
      return passage
        ? `Scan this passage of ${doc} with prosody.scan: each line's syllables, stresses and meter, and the rhyme scheme, then say where the meter breaks:${passage}`
        : `Scan ${doc} with prosody.scan: each line's syllables, stresses and meter, and the rhyme scheme, then say where the meter breaks.`
    case 'checkForm':
      return `Check ${doc} against its poem form with prosody.checkForm, and comment on each departure without changing the poem; a departure may be deliberate.${passage}`
    case 'alternatives':
      return `Offer alternative lines for this passage of ${doc} that keep its meter and rhyme (check each with prosody.scan before offering it), as suggestions:${passage}`
    case 'rhymes':
      return `Find rhymes with prosody.rhymes for the last word of each line in this passage of ${doc}, keeping the line's stress where it matters:${passage}`
    default:
      return passage ? `${r.instruction ?? ''}\n\nThis is about this passage of ${doc}:${passage}` : `${r.instruction ?? ''}\n\n(About ${doc}.)`
  }
}

// The docs page a Volume document file is, from its path (folders from
// the root, then the file's name): pages/<id>
export function pageOfPath(path: readonly string[]): string | undefined {
  if (path.length < 2 || path.at(-2) !== 'pages') return undefined
  const name = path.at(-1)!.replace(/\.doc$/, '')
  return /^[A-Za-z0-9_-]+$/.test(name) ? name : undefined
}
