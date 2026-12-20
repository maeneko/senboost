#!/bin/sh
# SenBoost Linux x86_64 installer: extracts the payload to a temp folder,
# runs the setup window and removes the temp folder when setup exits.
set -eu

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

case "$(uname -s)" in
  Linux) ;;
  *) fail "SenBoost-Setup.run поддерживает только Linux." ;;
esac

case "$(uname -m)" in
  x86_64|amd64) ;;
  *) fail "Нужен x86_64 Linux (обнаружено: $(uname -m))." ;;
esac

base="${TMPDIR:-/tmp}"
base="${base%/}"
work="$(mktemp -d "$base/senboost-setup.XXXXXX")" || fail "Не удалось создать временную папку."
cleanup() { rm -rf "$work"; }
keep_work=0
on_exit() { [ "$keep_work" -eq 1 ] || cleanup; }
trap on_exit EXIT
trap 'cleanup; exit 1' HUP INT TERM

marker_line=0
line_no=0
while IFS= read -r line; do
  line_no=$((line_no + 1))
  if [ "$line" = "__SENBOOST_PAYLOAD__" ]; then
    marker_line=$line_no
    break
  fi
done < "$0"
[ "$marker_line" -gt 0 ] || fail "Повреждён установщик: не найден маркер архива."

tail -n +"$((marker_line + 1))" "$0" | tar -xzf - -C "$work" || fail "Не удалось распаковать архив установщика."
[ -f "$work/senboost" ] || fail "Установщик SenBoost не найден в архиве."
[ -f "$work/senboost-helper" ] || fail "Компонент службы SenBoost не найден в архиве."
chmod 755 "$work/senboost" "$work/senboost-helper" 2>/dev/null || true
[ ! -f "$work/assets/zapret2/linux/zapret-rust" ] || chmod 755 "$work/assets/zapret2/linux/zapret-rust" 2>/dev/null || true
[ ! -f "$work/assets/zapret2/linux/cache/bin2/nfqws2" ] || chmod 755 "$work/assets/zapret2/linux/cache/bin2/nfqws2" 2>/dev/null || true

cd "$work"
status=0
./senboost --setup || status=$?
# 42 means the running app took over this launch for maintenance mode; keep
# the unpacked payload so the app can install these new files. The app removes
# the folder after a successful install.
if [ "$status" -eq 42 ]; then
  keep_work=1
fi
exit "$status"
__SENBOOST_PAYLOAD__
