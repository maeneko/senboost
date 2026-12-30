#!/usr/bin/env node
/**
 * Regenerates internal/strategies/linux_strategies.json from the Flowseal
 * zapret-discord-youtube 1.9.9a batch launchers (the last release that ships
 * winws.exe / bol-van zapret v72 nfqws-compatible arguments).
 *
 * Pinned upstream release:
 *   Flowseal/zapret-discord-youtube 1.9.9a
 *   commit ef19845a801e4e743f7bdfdbd58f9745c6adbd60 (2026-12-30)
 *
 * The Linux engine (internal/helper/engine/nfqws.go) expands these arguments
 * for bol-van/zapret v72.9 nfqws and nftables queue rules, following
 * Sergeydigl3/zapret-discord-youtube-linux. The catalog is committed so
 * neither the build nor the runtime needs the .bat files. Run this script
 * after bumping the pinned release and review the git diff: placeholders
 * (%BIN%, %LISTS%, %GameFilterTCP%, %GameFilterUDP%) must stay verbatim.
 *
 *   node scripts/gen-strategies-linux.mjs [--dir DIR] [--out FILE]
 *
 * DIR defaults to $FLOWSEAL_DIR, then /tmp/flowseal. It must be the extracted
 * 1.9.9a release tree (the directory that contains general*.bat, service.bat,
 * bin/, lists/).
 */

import { readdir, readFile, writeFile, mkdir } from 'node:fs/promises'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const FLOWSEAL_VERSION = '1.9.9a'
const FLOWSEAL_COMMIT = 'ef19845a801e4e743f7bdfdbd58f9745c6adbd60'
const FETCHED = '2026-12-30'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const DEFAULT_OUT = join(ROOT, 'internal', 'strategies', 'linux_strategies.json')

/** Batch args live after the winws.exe launcher; `^` at EOL continues the command. */
const START_MARKER = 'winws.exe"'

/**
 * Unescapes cmd.exe `^` escapes used inside arguments. In the 1.9.9a bats the
 * only escaped character is `!` (--dpi-desync-fake-tls=^! → !); line-ending
 * `^` continuations are already joined to spaces before tokenizing.
 */
function unescapeCmd(token) {
  return token.replace(/\^!/g, '!')
}

/** Arguments of one strategy, preserving raw quotes and placeholders. */
function parseArgs(filename, content) {
  const at = content.indexOf(START_MARKER)
  if (at === -1) throw new Error(`${filename}: winws.exe launcher not found`)

  const joined = content.slice(at + START_MARKER.length).replace(/\^\r?\n/g, ' ')
  const tokens = joined.match(/(?:[^\s"]|"[^"]*")+/g) ?? []

  const args = []
  for (const raw of tokens) {
    const token = raw.trim()
    if (!token) continue
    if (token.startsWith('--')) {
      args.push(unescapeCmd(token))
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
      console.log('usage: node scripts/gen-strategies-linux.mjs [--dir DIR] [--out FILE]')
      process.exit(0)
    }
    throw new Error(`unknown argument: ${arg}`)
  }
  return flags
}

async function main() {
  const flags = parseArgsFlags(process.argv.slice(2))
  const dir = resolve(flags.dir ?? process.env.FLOWSEAL_DIR ?? '/tmp/flowseal')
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
      engine: 'nfqws (bol-van/zapret v72.9, nftables)',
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
      `${strategies.length} linux strategies from ${dir} → ${out}`
  )
}

main().catch((err) => {
  console.error('gen-strategies-linux:', err.message)
  process.exit(1)
})
