#!/usr/bin/env node
// Assembles the Linux SFX payload in stage/linux.
//
// Layout consumed by scripts/build-linux-run.sh and scripts/linux-setup-header.sh:
//
//   stage/linux/senboost
//   stage/linux/senboost-helper
//   stage/linux/assets/zapret2/linux/{nfqws,bin,lists,bat,META.json}
//   stage/linux/assets/icons/{256x256,128x128,64x64,48x48,32x32}.png
//
// Like the Windows stage, the GUI's setup service looks for `assets` next to
// its own executable (internal/app/services/setup.go, assetsDir), then passes
// that directory to `senboost-helper setup --assets`. The helper installs the
// engine from assets/zapret2/linux into <target>/zapret2. Without these files
// a clean install silently skips the engine — hence the hard failure below
// instead of a warning.
//
// The Linux binaries are produced on Linux (CI or a Linux host); this script
// only stages them.

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const bin = path.join(root, 'bin')
const stage = path.join(root, 'stage', 'linux')
const zapret2 = path.join(root, 'resources', 'zapret2', 'linux')
const icons = path.join(root, 'build', 'linux', 'icons')

const required = [
  [path.join(bin, 'senboost'), 'build the Linux app on Linux first (`wails3 task linux:build`)'],
  [
    path.join(bin, 'senboost-helper'),
    'build the Linux helper first (`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o bin/senboost-helper ./cmd/senboost-helper`)',
  ],
  [path.join(zapret2, 'nfqws'), 'run `node scripts/fetch-zapret-linux.mjs` first'],
  [path.join(icons, '256x256.png'), 'the Linux icon set from build/appicon.png lives in build/linux/icons/'],
]

const missing = required.filter(([file]) => !fs.existsSync(file))
if (missing.length > 0) {
  for (const [file, hint] of missing) {
    console.error(`stage-linux: missing ${path.relative(root, file)} — ${hint}`)
  }
  process.exit(1)
}

fs.rmSync(stage, { recursive: true, force: true })
fs.mkdirSync(stage, { recursive: true })

for (const name of ['senboost', 'senboost-helper']) {
  fs.copyFileSync(path.join(bin, name), path.join(stage, name))
  fs.chmodSync(path.join(stage, name), 0o755)
}

// assets/ (not resources/) is the path assetsDir() probes next to the GUI.
fs.cpSync(zapret2, path.join(stage, 'assets', 'zapret2', 'linux'), {
  recursive: true,
  dereference: true,
})
fs.chmodSync(path.join(stage, 'assets', 'zapret2', 'linux', 'nfqws'), 0o755)

// Icons for the .desktop entry written by the Linux setup (GTK4 reads the
// application icon from the desktop file, not from the window).
fs.mkdirSync(path.join(stage, 'assets', 'icons'), { recursive: true })
for (const entry of fs.readdirSync(icons).filter((name) => name.endsWith('.png')).sort()) {
  fs.copyFileSync(path.join(icons, entry), path.join(stage, 'assets', 'icons', entry))
}

function walk(dir, depth = 0, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      if (depth < 2) {
        out.push(`${'  '.repeat(depth)}${entry.name}/`)
        walk(full, depth + 1, out)
      }
      continue
    }
    out.push(`${'  '.repeat(depth)}${entry.name} (${fs.statSync(full).size} B)`)
  }
  return out
}

const lines = walk(stage)
let total = 0
const count = (dir) => {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) count(full)
    else total += fs.statSync(full).size
  }
}
count(stage)

console.log(`stage-linux: ${path.relative(root, stage)} ready`)
console.log(lines.slice(0, 40).join('\n'))
if (lines.length > 40) console.log(`  … ${lines.length - 40} more entries`)
console.log(`stage-linux: ${(total / 1024 / 1024).toFixed(1)} MiB`)
