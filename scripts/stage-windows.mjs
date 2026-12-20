#!/usr/bin/env node
// Assembles the Windows SFX payload in stage/windows.
//
// Layout consumed by build/windows/nsis/sfx.nsi:
//
//   stage/windows/senboost.exe
//   stage/windows/senboost-helper.exe
//   stage/windows/assets/zapret2/win/{bin,lists,lua}
//
// The GUI's setup service looks for `assets` next to its own executable
// (internal/app/services/setup.go, assetsDir), then passes that directory to
// `senboost-helper setup --assets`. The helper copies it to <target>/assets and
// installs the engine from assets/zapret2/win into <target>/zapret2. Without
// these files a clean install silently skips the engine — hence the hard
// failure below instead of a warning.

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const bin = path.join(root, 'bin')
const stage = path.join(root, 'stage', 'windows')
const zapret2 = path.join(root, 'resources', 'zapret2', 'win')

const required = [
  [path.join(bin, 'senboost.exe'), 'run `wails3 build` first (or `wails3 task windows:build`)'],
  [path.join(bin, 'senboost-helper.exe'), 'run `wails3 task windows:build:helper` first'],
  [path.join(zapret2, 'bin', 'winws2.exe'), 'run `node scripts/fetch-zapret2.mjs` first'],
]

const missing = required.filter(([file]) => !fs.existsSync(file))
if (missing.length > 0) {
  for (const [file, hint] of missing) {
    console.error(`stage-windows: missing ${path.relative(root, file)} — ${hint}`)
  }
  process.exit(1)
}

fs.rmSync(stage, { recursive: true, force: true })
fs.mkdirSync(stage, { recursive: true })

for (const name of ['senboost.exe', 'senboost-helper.exe']) {
  fs.copyFileSync(path.join(bin, name), path.join(stage, name))
}

// assets/ (not resources/) is the path assetsDir() probes next to the GUI.
fs.cpSync(zapret2, path.join(stage, 'assets', 'zapret2', 'win'), {
  recursive: true,
  dereference: true,
})

// Optional version marker for the installer/logs.
const versionFile = path.join(root, 'build', 'windows', 'info.json')
if (fs.existsSync(versionFile)) {
  try {
    const info = JSON.parse(fs.readFileSync(versionFile, 'utf8'))
    const productVersion = info.productVersion ?? info.fixed?.product_version
    if (productVersion) {
      fs.writeFileSync(path.join(stage, 'VERSION'), `${productVersion}\n`)
    }
  } catch (err) {
    console.warn(`stage-windows: could not read ${versionFile}: ${err.message}`)
  }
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

console.log(`stage-windows: ${path.relative(root, stage)} ready`)
console.log(lines.slice(0, 40).join('\n'))
if (lines.length > 40) console.log(`  … ${lines.length - 40} more entries`)
console.log(`stage-windows: ${(total / 1024 / 1024).toFixed(1)} MiB`)
