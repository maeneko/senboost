#!/usr/bin/env node
/**
 * Regenerates internal/strategies/strategies.json from the Flowseal
 * zapret-discord-youtube 2.0.0 batch launchers.
 *
 * Pinned upstream release:
 *   Flowseal/zapret-discord-youtube 2.0.0
 *   commit 7c8937de28e0cf6534e565f2ee3820450018e7f0 (2026-12-03)
 *
 * The catalog is committed so neither the build nor the runtime needs the
 * .bat files. Run this script after bumping the pinned release and review the
 * git diff: placeholders (%LISTS%, %LUA%, %BIN%, %GameFilterTCP%,
 * %GameFilterUDP%, %YoutubeWSOptions%, %YoutubeWSProfile%) must stay verbatim,
 * they are expanded by internal/strategies/expand.go on the target machine.
 *
 *   node scripts/gen-strategies.mjs [--dir DIR] [--out FILE]
 *
 * DIR defaults to $FLOWSEAL_DIR, then /tmp/flowseal-strategies. It must be the
 * extracted release tree (the directory that contains general*.bat, service.bat,
 * bin/, lua/, lists/).
 */

import { readdir, readFile, writeFile, mkdir } from 'node:fs/promises'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const FLOWSEAL_VERSION = '2.0.0'
const FLOWSEAL_COMMIT = '7c8937de28e0cf6534e565f2ee3820450018e7f0'
const FLOWSEAL_PUBLISHED = '2026-12-03T11:34:31Z'
const FETCHED = '2026-12-09'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const DEFAULT_OUT = join(ROOT, 'internal', 'strategies', 'strategies.json')

/** Batch args live after the winws2 launcher; `^` continues the command. */
const START_MARKER = 'winws2.exe"'

/** Arguments of one strategy, preserving quotes and placeholders. */
function parseArgs(filename, content) {
  const at = content.indexOf(START_MARKER)
  if (at === -1) throw new Error(`${filename}: winws2.exe launcher not found`)

  const joined = content.slice(at + START_MARKER.length).replace(/\^\r?\n/g, ' ')
  const tokens = joined.match(/(?:[^\s"]|"[^"]*")+/g) ?? []

  const args = []
  for (const raw of tokens) {
    const token = raw.trim()
    if (!token) continue
    if (token.startsWith('--') || token === '%YoutubeWSOptions%' || token === '%YoutubeWSProfile%') {
      args.push(token)
      continue
    }
    // Anything after the launch command (pause, exit /b, ...) is not an arg.
    break
  }
  if (args.length < 5) {
    throw new Error(`${filename}: suspiciously few arguments (${args.length})`)
  }
  return args
}

/** "general.bat" → general/Стандартная, "general (ALT2).bat" → alt2/ALT2. */
function idFromFilename(filename) {
  const match = /^general(?: \((.+)\))?\.bat$/.exec(filename)
  if (!match) throw new Error(`unexpected strategy filename: ${filename}`)
  const variant = match[1]
  if (!variant) return { id: 'general', name: 'Стандартная' }
  return { id: variant.toLowerCase().replace(/\s+/g, '-'), name: variant }
}

function parseArgsFlags(argv) {
  const flags = {}
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--dir' || arg === '--out') {
      const value = argv[++i]
      if (!value) throw new Error(`${arg} requires a value`)
      flags[arg.slice(2)] = value
      continue
    }
    if (arg === '-h' || arg === '--help') {
      console.log('usage: node scripts/gen-strategies.mjs [--dir DIR] [--out FILE]')
      process.exit(0)
    }
    throw new Error(`unknown argument: ${arg}`)
  }
  return flags
}

async function main() {
  const flags = parseArgsFlags(process.argv.slice(2))
  const dir = resolve(flags.dir ?? process.env.FLOWSEAL_DIR ?? '/tmp/flowseal-strategies')
  const out = resolve(flags.out ?? DEFAULT_OUT)

  const files = (await readdir(dir))
    .filter((name) => /^general(?: \(.+\))?\.bat$/.test(name))
    .sort()

  const strategies = []
  const seen = new Set()
  for (const file of files) {
    const content = await readFile(join(dir, file), 'utf8')
    const args = parseArgs(file, content)
    const { id, name } = idFromFilename(file)
    if (seen.has(id)) throw new Error(`duplicate strategy id ${id}`)
    seen.add(id)
    strategies.push({ id, name, file, args })
  }

  if (strategies.length === 0) throw new Error(`no general*.bat files in ${dir}`)

  const catalog = {
    source: {
      repo: 'Flowseal/zapret-discord-youtube',
      version: FLOWSEAL_VERSION,
      tag_commit: FLOWSEAL_COMMIT,
      published: FLOWSEAL_PUBLISHED,
      engine: 'winws2 (zapret2)',
      fetched: FETCHED,
    },
    strategies,
  }

  await mkdir(dirname(out), { recursive: true })
  // JSON.stringify(..., 1) is the exact layout of the committed catalog,
  // including the absence of a trailing newline, so regeneration is diff-clean.
  await writeFile(out, JSON.stringify(catalog, null, 1))

  console.log(
    `Flowseal ${FLOWSEAL_VERSION} (${FLOWSEAL_COMMIT.slice(0, 12)}): ` +
      `${strategies.length} strategies from ${dir} → ${out}`
  )
}

main().catch((err) => {
  console.error('gen-strategies:', err.message)
  process.exit(1)
})
