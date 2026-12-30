#!/usr/bin/env bash
#
# Assembles the SenBoost Linux self-extracting installer (.run).
#
# The output is the setup header script (scripts/linux-setup-header.sh) followed
# by a gzip-compressed tar of stage/linux with the payload at archive root:
#
#   senboost
#   senboost-helper
#   assets/zapret2/linux/{nfqws,bin,lists,bat,META.json}
#
# The header ends with the marker line __SENBOOST_PAYLOAD__; at install time it
# finds that line and extracts everything after it with
# `tail -n +<marker+1> "$0" | tar -xzf -`.
#
# Usage:
#   bash scripts/build-linux-run.sh [--stage DIR] [--header FILE] [--out FILE]
#
# Defaults:
#   --stage  stage/linux
#   --header scripts/linux-setup-header.sh
#   --out    build/linux/SenBoost-Setup.run

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
stage="$root/stage/linux"
header="$root/scripts/linux-setup-header.sh"
out="$root/build/linux/SenBoost-Setup.run"
marker="__SENBOOST_PAYLOAD__"

usage() {
  cat <<'EOF'
usage: bash scripts/build-linux-run.sh [--stage DIR] [--header FILE] [--out FILE]

  --stage DIR    staged payload directory (default: stage/linux)
  --header FILE  setup header script (default: scripts/linux-setup-header.sh)
  --out FILE     output installer (default: build/linux/SenBoost-Setup.run)
EOF
}

die() {
  printf 'build-linux-run: %s\n' "$*" >&2
  exit 1
}

absolute() {
  case "$1" in
    /*) printf '%s\n' "$1" ;;
    *) printf '%s\n' "$PWD/$1" ;;
  esac
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --stage)
      [ "$#" -ge 2 ] || die "--stage requires a value"
      stage="$2"
      shift 2
      ;;
    --stage=*) stage="${1#*=}"; shift ;;
    --header)
      [ "$#" -ge 2 ] || die "--header requires a value"
      header="$2"
      shift 2
      ;;
    --header=*) header="${1#*=}"; shift ;;
    --out)
      [ "$#" -ge 2 ] || die "--out requires a value"
      out="$2"
      shift 2
      ;;
    --out=*) out="${1#*=}"; shift ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      usage >&2
      die "unknown argument: $1"
      ;;
  esac
done

stage="$(absolute "$stage")"
header="$(absolute "$header")"
out="$(absolute "$out")"

[ -f "$header" ] || die "header not found: $header"

# The header must end with a newline, otherwise appending the archive would
# glue the first bytes of gzip data to the marker line.
if [ -n "$(tail -c 1 "$header")" ]; then
  die "header must end with a newline: $header"
fi

if ! awk -v marker="$marker" '$0 == marker { found = 1 } END { exit !found }' "$header"; then
  die "header does not contain the marker line $marker: $header"
fi

last_line="$(tail -n 1 "$header")"
if [ "$last_line" != "$marker" ]; then
  die "header must end with the marker line $marker as its last line: $header"
fi

for rel in senboost senboost-helper assets/zapret2/linux/nfqws; do
  if [ ! -f "$stage/$rel" ]; then
    die "stage is missing $rel ($stage) — run node scripts/stage-linux.mjs first"
  fi
done

out_dir="$(dirname "$out")"
mkdir -p "$out_dir"

payload="$(mktemp "${TMPDIR:-/tmp}/senboost-payload.XXXXXX")"
tmp="$(mktemp "${out}.XXXXXX")"
cleanup() {
  rm -f "$payload" "$tmp"
}
trap cleanup EXIT

# COPYFILE_DISABLE=1 keeps macOS AppleDouble (._*) files out of the archive.
# bsdtar and GNU tar both support --no-xattrs; older tar does not, so retry
# without it if the first attempt fails.
if ! COPYFILE_DISABLE=1 tar --no-xattrs --exclude '._*' --exclude '.DS_Store' \
  -czf "$payload" -C "$stage" . 2>/dev/null; then
  rm -f "$payload"
  COPYFILE_DISABLE=1 tar --exclude '._*' --exclude '.DS_Store' -czf "$payload" -C "$stage" .
fi

cat "$header" "$payload" > "$tmp"
chmod 755 "$tmp"
mv -f "$tmp" "$out"
trap - EXIT
rm -f "$payload"

marker_line="$(awk -v marker="$marker" '$0 == marker { print NR; exit }' "$header")"
size="$(wc -c < "$out" | tr -d '[:space:]')"
printf 'build-linux-run: %s (%s bytes, marker line %s)\n' "$out" "$size" "$marker_line"
