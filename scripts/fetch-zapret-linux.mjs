#!/usr/bin/env node
/**
 * Downloads the pinned Linux engine assets and lays out resources/zapret2/linux:
 *
 *   nfqws                    bol-van/zapret v72.9 ELF for the chosen arch (0755)
 *   bin/*.bin                Flowseal 1.9.9a fake payloads only
 *   lists/*.txt              Flowseal lists, the real ipset-all.txt (from
 *                            .service/ipset-service.txt), and empty user
 *                            override lists
 *   bat/*.bat                Flowseal 1.9.9a strategy bats (reference; the
 *                            runtime uses the embedded Go catalog)
 *   META.json                source versions, archive/nfqws hashes, file counts
 *
 * The real ipset list is NOT lists/ipset-all.txt from the Flowseal archive:
 * that file is a 17-byte placeholder. The real list lives in
 * .service/ipset-service.txt on the pinned commit.
 *
 * Integrity:
 *   • both upstream archives are checked against pinned SHA-256 values;
 *   • the extracted nfqws must be an ELF binary for the requested arch;
 *   • .service/ipset-service.txt must be larger than 100 KB.
 *
 *   node scripts/fetch-zapret-linux.mjs [--dest DIR] [--force] [--arch ARCH]
 *
 * Arch: x64 (alias x86_64/amd64), arm64 (aarch64), arm, x86 (ia32);
 * default x86_64. The default destination is resources/zapret2/linux
 * (git-ignored). Without --force an existing nfqws is left alone.
 *
 * POSIX tar is required; on win32 the script uses Windows' tar.exe.
 */

import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { chmod, cp, mkdir, mkdtemp, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const ZAPRET_VERSION = 'v72.9'
const ZAPRET_ARCHIVE_NAME = `zapret-${ZAPRET_VERSION}.tar.gz`
const ZAPRET_URL = `https://github.com/bol-van/zapret/releases/download/${ZAPRET_VERSION}/${ZAPRET_ARCHIVE_NAME}`
const ZAPRET_ARCHIVE_SHA256 = '1e14dc6320dd7b5a1f28ab8145ac76d7a7010ca3cbe71824aa4aa407f7279ddf'

const FLOWSEAL_VERSION = '1.9.9a'
const FLOWSEAL_COMMIT = 'ef19845a801e4e743f7bdfdbd58f9745c6adbd60'
const FLOWSEAL_ARCHIVE_NAME = `zapret-discord-youtube-${FLOWSEAL_COMMIT}.tar.gz`
const FLOWSEAL_URL = `https://github.com/Flowseal/zapret-discord-youtube/archive/${FLOWSEAL_COMMIT}.tar.gz`
const FLOWSEAL_ARCHIVE_SHA256 = '9bd06fde016909131d3d07529f4019655ceb9f3e453bd38e229db21c275c323c'

const IPSET_MIN_BYTES = 100 * 1024
const EXPECTED_BAT_COUNT = 20

// --arch aliases → zapret tarball directory under binaries/.
const ARCHES = {
  x64: 'linux-x86_64',
  x86_64: 'linux-x86_64',
  amd64: 'linux-x86_64',
  arm64: 'linux-arm64',
  aarch64: 'linux-arm64',
  arm: 'linux-arm',
  x86: 'linux-x86',
  ia32: 'linux-x86',
}
const CANONICAL_ARCH = {
  'linux-x86_64': 'x86_64',
  'linux-arm64': 'arm64',
  'linux-arm': 'arm',
  'linux-x86': 'x86',
}
const DEFAULT_ARCH = 'x86_64'
// ELF e_machine values for the architectures zapret ships.
const ELF_MACHINE = {
  'linux-x86_64': 0x3e,
  'linux-arm64': 0xb7,
  'linux-arm': 0x28,
  'linux-x86': 0x03,
}

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const DEFAULT_DEST = join(ROOT, 'resources', 'zapret2', 'linux')

const LISTS = ['list-general.txt', 'list-google.txt', 'list-exclude.txt', 'ipset-exclude.txt']
const USER_LISTS = ['list-general-user.txt', 'list-exclude-user.txt', 'ipset-exclude-user.txt']

function sha256(buffer) {
  return createHash('sha256').update(buffer).digest('hex')
}

function normalizeArch(value) {
  const platform = ARCHES[value]
  if (!platform) {
    throw new Error(`unsupported arch: ${value} (expected x64, arm64, arm or x86)`)
  }
  return platform
}

function parseFlags(argv) {
  const flags = { force: false, dest: DEFAULT_DEST, platform: normalizeArch(DEFAULT_ARCH) }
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
    if (arg === '--arch') {
      const value = argv[++i]
      if (!value) throw new Error('--arch requires a value')
      flags.platform = normalizeArch(value)
      continue
    }
    if (arg === '-h' || arg === '--help') {
      console.log(
        'usage: node scripts/fetch-zapret-linux.mjs [--dest DIR] [--force] [--arch x64|arm64|arm|x86]\n' +
          '  aliases: x86_64/amd64 → x64, aarch64 → arm64, ia32 → x86; default x86_64'
      )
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

// Windows' Git Bash ships GNU tar, which treats `C:\...` as a remote host.
// Windows' own tar.exe (bsdtar) handles absolute paths and gzip archives.
function extractArchive(archivePath, destination) {
  if (process.platform === 'win32') {
    execFileSync('tar.exe', ['-xzf', archivePath, '-C', destination], { stdio: 'inherit' })
    return
  }
  execFileSync('tar', ['-xzf', archivePath, '-C', destination], { stdio: 'inherit' })
}

function checkNfqws(data, platform) {
  if (data.length < 20 || data[0] !== 0x7f || data[1] !== 0x45 || data[2] !== 0x4c || data[3] !== 0x46) {
    throw new Error('nfqws from the zapret archive is not an ELF binary')
  }
  const littleEndian = data[5] === 1
  const machine = littleEndian ? data.readUInt16LE(18) : data.readUInt16BE(18)
  if (machine !== ELF_MACHINE[platform]) {
    throw new Error(
      `nfqws ELF machine 0x${machine.toString(16)} does not match ${platform} ` +
        `(expected 0x${ELF_MACHINE[platform].toString(16)})`
    )
  }
}

async function main() {
  const flags = parseFlags(process.argv.slice(2))
  const dest = flags.dest
  const platform = flags.platform

  if (existsSync(join(dest, 'nfqws')) && !flags.force) {
    console.log(`zapret-linux уже установлен в ${dest} (--force для перезаписи)`)
    return
  }

  console.log(
    `zapret ${ZAPRET_VERSION} + Flowseal ${FLOWSEAL_VERSION} (${FLOWSEAL_COMMIT.slice(0, 12)}) [${platform}]:`
  )
  const [zapretArchive, flowsealArchive] = await Promise.all([
    download(ZAPRET_URL, ZAPRET_ARCHIVE_NAME),
    download(FLOWSEAL_URL, FLOWSEAL_ARCHIVE_NAME),
  ])

  if (sha256(zapretArchive) !== ZAPRET_ARCHIVE_SHA256) {
    throw new Error(
      `zapret archive SHA-256 mismatch: ${sha256(zapretArchive)} != ${ZAPRET_ARCHIVE_SHA256}`
    )
  }
  if (sha256(flowsealArchive) !== FLOWSEAL_ARCHIVE_SHA256) {
    throw new Error(
      `Flowseal archive SHA-256 mismatch: ${sha256(flowsealArchive)} != ${FLOWSEAL_ARCHIVE_SHA256}`
    )
  }

  const work = await mkdtemp(join(tmpdir(), 'senboost-zapret-linux-'))
  try {
    const zapretArchivePath = join(work, ZAPRET_ARCHIVE_NAME)
    const flowsealArchivePath = join(work, FLOWSEAL_ARCHIVE_NAME)
    await writeFile(zapretArchivePath, zapretArchive)
    await writeFile(flowsealArchivePath, flowsealArchive)
    extractArchive(zapretArchivePath, work)
    extractArchive(flowsealArchivePath, work)

    const zapretRoot = join(work, `zapret-${ZAPRET_VERSION}`)
    if (!existsSync(zapretRoot)) throw new Error(`unexpected zapret archive layout: ${zapretRoot} missing`)
    const flowsealRoot = join(work, `zapret-discord-youtube-${FLOWSEAL_COMMIT}`)
    if (!existsSync(flowsealRoot)) {
      throw new Error(`unexpected Flowseal archive layout: ${flowsealRoot} missing`)
    }

    const nfqwsSrc = join(zapretRoot, 'binaries', platform, 'nfqws')
    if (!existsSync(nfqwsSrc)) throw new Error(`zapret archive does not contain binaries/${platform}/nfqws`)
    const nfqws = await readFile(nfqwsSrc)
    checkNfqws(nfqws, platform)

    const staging = join(work, 'staging')
    await mkdir(join(staging, 'bin'), { recursive: true })
    await mkdir(join(staging, 'bat'), { recursive: true })
    await mkdir(join(staging, 'lists'), { recursive: true })

    const flowsealEntries = await readdir(flowsealRoot)
    const bats = flowsealEntries.filter((name) => /^general.*\.bat$/.test(name)).sort()
    if (bats.length !== EXPECTED_BAT_COUNT) {
      throw new Error(`expected ${EXPECTED_BAT_COUNT} general*.bat, found ${bats.length}`)
    }
    for (const name of bats) {
      await writeFile(join(staging, 'bat', name), await readFile(join(flowsealRoot, name)))
    }

    const flowsealBin = await readdir(join(flowsealRoot, 'bin'))
    const bins = flowsealBin.filter((name) => name.endsWith('.bin')).sort()
    if (bins.length === 0) throw new Error('Flowseal archive contains no bin/*.bin payloads')
    for (const name of bins) {
      await writeFile(
        join(staging, 'bin', name),
        await readFile(join(flowsealRoot, 'bin', name))
      )
    }

    for (const name of LISTS) {
      const src = join(flowsealRoot, 'lists', name)
      if (!existsSync(src)) throw new Error(`Flowseal archive does not contain lists/${name}`)
      await writeFile(join(staging, 'lists', name), await readFile(src))
    }

    const ipset = await readFile(join(flowsealRoot, '.service', 'ipset-service.txt'))
    if (ipset.length <= IPSET_MIN_BYTES) {
      throw new Error(`.service/ipset-service.txt is only ${ipset.length} bytes, expected > ${IPSET_MIN_BYTES}`)
    }
    await writeFile(join(staging, 'lists', 'ipset-all.txt'), ipset)

    for (const name of USER_LISTS) {
      await writeFile(join(staging, 'lists', name), '')
    }

    await writeFile(join(staging, 'nfqws'), nfqws)
    await chmod(join(staging, 'nfqws'), 0o755)

    const meta = {
      repo: 'Flowseal/zapret-discord-youtube',
      version: FLOWSEAL_VERSION,
      tag_commit: FLOWSEAL_COMMIT,
      zapret: { repo: 'bol-van/zapret', version: ZAPRET_VERSION },
      engine: 'nfqws (bol-van/zapret v72.9) + nftables rules (inet zapretunix, chains post/pre, queue 220, mark 0x40000000)',
      archives: {
        zapret: {
          url: ZAPRET_URL,
          sha256: ZAPRET_ARCHIVE_SHA256,
          bytes: zapretArchive.length,
        },
        flowseal: {
          url: FLOWSEAL_URL,
          sha256: FLOWSEAL_ARCHIVE_SHA256,
          bytes: flowsealArchive.length,
        },
      },
      nfqws: {
        arch: CANONICAL_ARCH[platform],
        platform,
        path: `binaries/${platform}/nfqws`,
        sha256: sha256(nfqws),
        bytes: nfqws.length,
      },
      ipset: {
        source: '.service/ipset-service.txt',
        dest: 'lists/ipset-all.txt',
        sha256: sha256(ipset),
        bytes: ipset.length,
      },
      files: {
        bat: bats,
        bin: bins,
        lists: [...LISTS, 'ipset-all.txt'],
        user_lists: USER_LISTS,
      },
      counts: {
        bat: bats.length,
        bin: bins.length,
        lists: LISTS.length + 1,
        user_lists: USER_LISTS.length,
        total: 1 + bats.length + bins.length + LISTS.length + 1 + USER_LISTS.length,
      },
      fetched: new Date().toISOString(),
    }
    await writeFile(join(staging, 'META.json'), JSON.stringify(meta, null, 2) + '\n')

    // A destination without nfqws is a stale or partial tree; replace it so
    // old engine files do not linger next to the new layout.
    await rm(dest, { recursive: true, force: true })
    await mkdir(dirname(dest), { recursive: true })
    // Rename is atomic only on the same filesystem; staging is in tmp, so copy
    // the finished tree instead when rename fails.
    try {
      await rename(staging, dest)
    } catch {
      await mkdir(dest, { recursive: true })
      await cp(staging, dest, { recursive: true })
      await chmod(join(dest, 'nfqws'), 0o755)
    }

    console.log(`  nfqws ${platform}: ${nfqws.length} байт, sha256 ${meta.nfqws.sha256}`)
    console.log(
      `  стратегий .bat: ${bats.length}; payload .bin: ${bins.length}; ` +
        `ipset-all.txt: ${ipset.length} байт; всего файлов: ${meta.counts.total}`
    )
    console.log(`zapret-linux установлен: ${dest}`)
  } finally {
    await rm(work, { recursive: true, force: true })
  }
}

main().catch((err) => {
  console.error('fetch-zapret-linux:', err.message)
  process.exit(1)
})
