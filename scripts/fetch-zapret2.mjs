#!/usr/bin/env node
/**
 * Downloads the pinned Flowseal zapret2 release and lays out the Windows engine
 * under resources/zapret2/win:
 *
 *   bin/winws2.exe           engine (zapret2, Lua desync)
 *   bin/*.bin                fake payloads referenced by the strategies
 *   bin/cygwin1.dll + DLLs   runtime next to the executable (Windows DLL search)
 *   cygwin1.dll, WinDivert.dll, WinDivert64.sys   also at the asset root
 *   lua/*.lua                blobs/zapret-lib/antidpi/wssize helpers
 *   lists/*.txt              Flowseal lists, the real ipset-all.txt, and empty
 *                            user override lists (winws2 requires them)
 *   META.json                source version, archive/ipset hashes, file count
 *
 * The real ipset list is NOT lists/ipset-all.txt from the release: that file is
 * a 17-byte placeholder. It lives in .service/ipset-service.txt on the pinned
 * commit, which is where service.bat takes it from.
 *
 * Integrity:
 *   • the release archive is checked against a pinned SHA-256;
 *   • .service/ipset-service.txt is checked against a pinned SHA-256;
 *   • every copied file listed in scripts/flowseal-2.0.0.sha256 is verified.
 *     Upstream ships no SHA256SUMS, so that manifest is vendored in this repo.
 *
 *   node scripts/fetch-zapret2.mjs [--dest DIR] [--force]
 *
 * The default destination is resources/zapret2/win (git-ignored). Without
 * --force an existing winws2.exe is left alone.
 */

import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { cp, mkdir, mkdtemp, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

function psQuote(value) {
  return `'${value.replace(/'/g, "''")}'`
}

// Windows' Git Bash ships GNU tar, which treats `C:\...` as a remote host.
// Expand the zip with Windows PowerShell there; Unix tar handles zip on macOS
// and the Linux runners.
function extractArchive(archivePath, destination) {
  if (process.platform === 'win32') {
    const command =
      `Expand-Archive -LiteralPath ${psQuote(archivePath)} ` +
      `-DestinationPath ${psQuote(destination)} -Force`
    execFileSync(
      'powershell.exe',
      ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-Command', command],
      { stdio: 'inherit' },
    )
    return
  }
  execFileSync('tar', ['-xf', archivePath, '-C', destination], { stdio: 'inherit' })
}

const FLOWSEAL_VERSION = '2.0.0'
const FLOWSEAL_COMMIT = '7c8937de28e0cf6534e565f2ee3820450018e7f0'
const FLOWSEAL_PUBLISHED = '2026-12-03T11:34:31Z'
const ARCHIVE_NAME = `zapret-discord-youtube-${FLOWSEAL_VERSION}.zip`
/** Checked once with `shasum -a 256`; the release has no checksum asset. */
const ARCHIVE_SHA256 = 'd684dd566ff286a4c4fc5615e06455058859f01e98142e2853468a9509ac3d70'

const RELEASE_URL = `https://github.com/Flowseal/zapret-discord-youtube/releases/download/${FLOWSEAL_VERSION}/${ARCHIVE_NAME}`
const IPSET_URL = `https://raw.githubusercontent.com/Flowseal/zapret-discord-youtube/${FLOWSEAL_COMMIT}/.service/ipset-service.txt`
const IPSET_SHA256 = '3cc04a2921ab490134c68b6609612f49ca7f69524ad3ddd4c144afc6c3e6ca59'
const IPSET_MIN_BYTES = 100 * 1024

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const DEFAULT_DEST = join(ROOT, 'resources', 'zapret2', 'win')
const SUMS_FILE = join(ROOT, 'scripts', 'flowseal-2.0.0.sha256')
const ENGINE_DLLS = ['cygwin1.dll', 'WinDivert.dll', 'WinDivert64.sys']

const LISTS = ['list-general.txt', 'list-google.txt', 'list-exclude.txt', 'ipset-exclude.txt']
const USER_LISTS = ['list-general-user.txt', 'list-exclude-user.txt', 'ipset-exclude-user.txt']

function sha256(buffer) {
  return createHash('sha256').update(buffer).digest('hex')
}

function parseFlags(argv) {
  const flags = { force: false, dest: DEFAULT_DEST }
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--force') {
      flags.force = true
      continue
    }
    if (arg === '--dest') {
      const value = argv[++i]
      if (!value) throw new Error('--dest requires a value')
      flags.dest = resolve(value)
      continue
    }
    if (arg === '-h' || arg === '--help') {
      console.log('usage: node scripts/fetch-zapret2.mjs [--dest DIR] [--force]')
      process.exit(0)
    }
    throw new Error(`unknown argument: ${arg}`)
  }
  return flags
}

async function download(url, label) {
  process.stdout.write(`  download ${label} … `)
  const response = await fetch(url, { redirect: 'follow' })
  if (!response.ok) throw new Error(`${response.status} ${response.statusText} — ${url}`)
  const buffer = Buffer.from(await response.arrayBuffer())
  console.log(`${buffer.length} байт`)
  return buffer
}

async function loadManifest() {
  const text = await readFile(SUMS_FILE, 'utf8')
  const sums = new Map()
  for (const line of text.split('\n')) {
    const match = /^([0-9a-f]{64})\s+\.\/(.+?)\s*$/.exec(line)
    if (match) sums.set(match[2], match[1])
  }
  if (sums.size === 0) throw new Error(`empty checksum manifest: ${SUMS_FILE}`)
  return sums
}

async function copyVerified(src, dst, rel, sums, stats) {
  const data = await readFile(src)
  const want = sums.get(rel)
  if (want) {
    const got = sha256(data)
    if (got !== want) throw new Error(`checksum mismatch for ${rel}: ${got} != ${want}`)
    stats.verified += 1
  } else {
    if (!stats.unverified.includes(rel)) stats.unverified.push(rel)
  }
  await mkdir(dirname(dst), { recursive: true })
  await writeFile(dst, data)
}

async function main() {
  const flags = parseFlags(process.argv.slice(2))
  const dest = flags.dest

  if (existsSync(join(dest, 'bin', 'winws2.exe')) && !flags.force) {
    console.log(`zapret2 уже установлен в ${dest} (--force для перезаписи)`)
    return
  }

  console.log(`Flowseal ${FLOWSEAL_VERSION} (${FLOWSEAL_COMMIT.slice(0, 12)}):`)
  const [archive, ipset] = await Promise.all([
    download(RELEASE_URL, ARCHIVE_NAME),
    download(IPSET_URL, '.service/ipset-service.txt'),
  ])

  if (sha256(archive) !== ARCHIVE_SHA256) {
    throw new Error(`archive SHA-256 mismatch: ${sha256(archive)}`)
  }
  if (sha256(ipset) !== IPSET_SHA256) {
    throw new Error(`ipset SHA-256 mismatch: ${sha256(ipset)}`)
  }
  if (ipset.length < IPSET_MIN_BYTES) {
    throw new Error(`ipset-service.txt is only ${ipset.length} bytes, expected > ${IPSET_MIN_BYTES}`)
  }

  const sums = await loadManifest()
  const work = await mkdtemp(join(tmpdir(), 'flowseal-zapret2-'))
  try {
    const archivePath = join(work, ARCHIVE_NAME)
    await writeFile(archivePath, archive)
    extractArchive(archivePath, work)

    const releaseRoot = join(work, `zapret-discord-youtube-${FLOWSEAL_VERSION}`)
    if (!existsSync(releaseRoot)) throw new Error(`unexpected archive layout: ${releaseRoot} missing`)

    const staging = join(work, 'staging')
    await mkdir(join(staging, 'bin'), { recursive: true })
    await mkdir(join(staging, 'lua'), { recursive: true })
    await mkdir(join(staging, 'lists'), { recursive: true })

    const stats = { verified: 0, unverified: [] }

    const binEntries = await readdir(join(releaseRoot, 'bin'))
    const binFiles = binEntries.filter(
      (name) => name.endsWith('.bin') || name === 'winws2.exe' || ENGINE_DLLS.includes(name)
    )
    if (!binFiles.includes('winws2.exe')) throw new Error('archive does not contain bin/winws2.exe')
    for (const name of binFiles.sort()) {
      await copyVerified(
        join(releaseRoot, 'bin', name),
        join(staging, 'bin', name),
        `bin/${name}`,
        sums,
        stats
      )
    }

    // Windows resolves DLLs from the executable directory, so keep a second
    // copy next to winws2.exe while also matching the documented asset layout.
    for (const name of ENGINE_DLLS) {
      await copyVerified(
        join(releaseRoot, 'bin', name),
        join(staging, name),
        `bin/${name}`,
        sums,
        stats
      )
    }

    const luaEntries = (await readdir(join(releaseRoot, 'lua'))).filter((name) => name.endsWith('.lua'))
    for (const name of luaEntries.sort()) {
      await copyVerified(
        join(releaseRoot, 'lua', name),
        join(staging, 'lua', name),
        `lua/${name}`,
        sums,
        stats
      )
    }

    for (const name of LISTS) {
      await copyVerified(
        join(releaseRoot, 'lists', name),
        join(staging, 'lists', name),
        `lists/${name}`,
        sums,
        stats
      )
    }

    // Upstream's service.bat creates the optional user override files on its
    // first run; winws2 refuses to start without them, so ship them empty.
    for (const name of USER_LISTS) {
      await writeFile(join(staging, 'lists', name), '')
    }

    // The release stub must not win: service.bat builds the real list from
    // .service/ipset-service.txt.
    await writeFile(join(staging, 'lists', 'ipset-all.txt'), ipset)

    const meta = {
      repo: 'Flowseal/zapret-discord-youtube',
      version: FLOWSEAL_VERSION,
      tag_commit: FLOWSEAL_COMMIT,
      published: FLOWSEAL_PUBLISHED,
      engine: 'winws2.exe (zapret2 core, Lua-based desync)',
      archive: { name: ARCHIVE_NAME, sha256: ARCHIVE_SHA256 },
      ipset: {
        source: '.service/ipset-service.txt',
        sha256: IPSET_SHA256,
        bytes: ipset.length,
      },
      files_verified: stats.verified,
      files_unverified: stats.unverified.sort(),
      fetched: new Date().toISOString(),
    }
    await writeFile(join(staging, 'META.json'), JSON.stringify(meta, null, 2) + '\n')

    if (flags.force) await rm(dest, { recursive: true, force: true })
    await mkdir(dirname(dest), { recursive: true })
    // Rename is atomic only on the same filesystem; staging is in tmp, so copy
    // the finished tree instead when rename fails.
    try {
      await rename(staging, dest)
    } catch {
      await mkdir(dest, { recursive: true })
      await cp(staging, dest, { recursive: true })
    }

    console.log(`  проверено файлов: ${stats.verified}; без суммы: ${stats.unverified.length}`)
    if (stats.unverified.length > 0) {
      console.log(`  без опубликованной суммы (архив/ipset проверены): ${stats.unverified.join(', ')}`)
    }
    console.log(`zapret2 установлен: ${dest}`)
  } finally {
    await rm(work, { recursive: true, force: true })
  }
}

main().catch((err) => {
  console.error('fetch-zapret2:', err.message)
  process.exit(1)
})
