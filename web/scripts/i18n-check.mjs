// Fails when the app has text that src/lib/zh.ts does not translate, so a
// device set to Chinese never meets an English string. Runs before every
// build; `npm run check:i18n` runs it alone.
//
// Text is found where it is written: the first argument of t('…') and of
// msg('…'), which marks text handed to t() later through a variable. A t()
// whose argument is a variable is listed too, so that a new one gets a look.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url))
const src = join(root, 'src')
const extra = [join(root, 'public', 'sw.js')]

function files(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return files(path)
    return /\.(vue|ts)$/.test(name) && name !== 'zh.ts' ? [path] : []
  })
}

const literal = /\b(t|msg)\(\s*(['"])((?:\\.|(?!\2).)*)\2/g
const dynamic = /\bt\(\s*(?!['"])([^,)]+)/g
const unescape = (s) => s.replace(/\\(.)/g, '$1')

const used = new Map() // text -> first place it was found
const indirect = []
for (const file of [...files(src), ...extra]) {
  const text = readFileSync(file, 'utf8')
  const where = (i) => `${relative(root, file)}:${text.slice(0, i).split('\n').length}`
  for (const m of text.matchAll(literal)) {
    const key = unescape(m[3])
    if (!used.has(key)) used.set(key, where(m.index))
  }
  for (const m of text.matchAll(dynamic)) {
    if (!/^text\b/.test(m[1].trim())) indirect.push(`${where(m.index)}  t(${m[1].trim()}`)
  }
}

// zh.ts is one object literal of 'English': '中文' pairs.
const zhText = readFileSync(join(src, 'lib', 'zh.ts'), 'utf8')
const zh = new Map()
for (const m of zhText.matchAll(/^\s*(['"])((?:\\.|(?!\1).)*)\1\s*:\s*(['"])((?:\\.|(?!\3).)*)\3,?\s*$/gm)) {
  zh.set(unescape(m[2]), unescape(m[4]))
}

const missing = [...used].filter(([key]) => !zh.has(key))
const unused = [...zh.keys()].filter((key) => !used.has(key))
const plural = [...used.keys()].filter((key) => key.includes('|') && zh.get(key)?.includes('|'))

console.log(`i18n: ${used.size} strings in the app, ${zh.size} translated`)
if (indirect.length) console.log(`t() given a variable (its text must come through msg()):\n  ${indirect.join('\n  ')}`)
if (unused.length) console.log(`translated but no longer used:\n  ${unused.join('\n  ')}`)
if (plural.length) console.log(`Chinese has one form, so these should have no bar:\n  ${plural.join('\n  ')}`)
if (missing.length) {
  console.error(`no Chinese for:\n  ${missing.map(([key, at]) => `${JSON.stringify(key)}  (${at})`).join('\n  ')}`)
  process.exit(1)
}
