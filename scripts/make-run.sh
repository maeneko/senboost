#!/usr/bin/env bash
#
# SenBoost self-extracting installer (.run) — stage 0 skeleton.
#
# The file you are reading is both the installer script and the container for
# its payload. Everything after the marker line at the bottom is a base64
# encoded tar.gz with the application files. The script never executes that
# region: it locates the marker, decodes the payload into a temporary
# directory and runs the documented setup path from there.
#
# Payload layout (tar.gz, flat, no leading directory):
#
#   senboost                 GUI binary (Wails, assets embedded)
#   senboost-helper          privileged helper (service/daemon)
#   senboost.desktop         launcher entry
#   senboost.png             icon (256x256)
#   VERSION                  optional, printed before install
#   senboost.sha256          optional, verified when present
#
# Building the payload is NOT part of this stage. The placeholder at the end of
# this file documents the command; run it on the target OS after `wails3 build`:
#
#   stage="$(mktemp -d)"
#   install -m 0755 bin/senboost        "$stage/senboost"
#   install -m 0755 bin/senboost-helper "$stage/senboost-helper"
#   install -m 0644 build/linux/senboost.desktop "$stage/senboost.desktop"
#   install -m 0644 build/linux/senboost.png     "$stage/senboost.png"
#   ( cd "$stage" && tar -czf - . ) | base64 >> scripts/make-run.sh
#   rm -rf "$stage"
#
# Install mode is intentionally the same two-step model as the other
# platforms: helper setup first, then launch the GUI. If the payload ships a
# helper that already understands `setup --from DIR --to DIR`, that single call
# installs everything. Older helpers only know `--source/--target` and copy the
# helper alone, so the GUI binary, .desktop and icon are installed here as a
# fallback.
#
set -euo pipefail

APP_NAME="SenBoost"
APP_ID="senboost"
MARKER="__SENBOOST_PAYLOAD_BELOW__"

# Machine-wide install root. Matches setup.DefaultTarget() in
# internal/helper/setup (Linux); override with SENBOOST_INSTALL_DIR or --target.
TARGET="${SENBOOST_INSTALL_DIR:-/opt/senboost}"
APPLICATIONS_DIR="${SENBOOST_APPLICATIONS_DIR:-/usr/share/applications}"
ICONS_DIR="${SENBOOST_ICONS_DIR:-/usr/share/icons/hicolor/256x256/apps}"

NO_WINDOW=0
SKIP_DEPS=0
ASSUME_YES=0
VERBOSE=0

WORKDIR=""

usage() {
	cat <<'EOF'
SenBoost installer (.run)

Usage: senboost-<version>-linux-<arch>.run [options]

  --no-window        install only, do not start the application
  --target DIR       install root (default: /opt/senboost)
  --skip-deps        skip GTK3/WebKit2GTK/nft/polkit checks
  --yes              assume yes for the confirmation prompt
  --verbose          echo every privileged command
  --uninstall        run `senboost-helper remove --target DIR` and exit
  -h, --help         show this help

Environment:
  SENBOOST_INSTALL_DIR       same as --target
  SENBOOST_SKIP_DEPS=1       same as --skip-deps
  WEBKIT_DISABLE_DMABUF_RENDERER
                             forced to 1 automatically on NVIDIA systems
EOF
}

log() { printf '%s\n' "==> $*"; }
warn() { printf '%s\n' "warning: $*" >&2; }
die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

# shellcheck disable=SC2329  # called from the EXIT/INT/TERM trap below
cleanup() {
	if [ -n "$WORKDIR" ] && [ -d "$WORKDIR" ]; then
		rm -rf -- "$WORKDIR"
	fi
}
trap cleanup EXIT
trap 'cleanup; exit 130' INT TERM

parse_args() {
	while [ "$#" -gt 0 ]; do
		case "$1" in
		--no-window) NO_WINDOW=1 ;;
		--skip-deps) SKIP_DEPS=1 ;;
		--yes | -y) ASSUME_YES=1 ;;
		--verbose | -v) VERBOSE=1 ;;
		--target)
			[ "$#" -ge 2 ] || die "--target needs a directory"
			TARGET="$2"
			shift
			;;
		--target=*) TARGET="${1#*=}" ;;
		--uninstall)
			UNINSTALL=1
			;;
		-h | --help)
			usage
			exit 0
			;;
		*) die "unknown option: $1 (try --help)" ;;
		esac
		shift
	done
	if [ "${SENBOOST_SKIP_DEPS:-0}" = "1" ]; then
		SKIP_DEPS=1
	fi
}

# ---------------------------------------------------------------------------
# payload
# ---------------------------------------------------------------------------

payload_offset() {
	# First line after the marker. `exit 0` above the marker keeps a plain
	# `bash make-run.sh` from ever reaching the base64 blob.
	awk -v marker="$MARKER" '
		$0 == marker { print NR + 1; found = 1; exit }
		END { if (!found) exit 1 }
	' "$0"
}

extract_payload() {
	local offset bytes base
	offset="$(payload_offset)" || die "payload marker not found — this .run was not assembled"
	bytes="$(tail -n +"$offset" "$0" | wc -c | tr -d '[:space:]')"
	if [ "$bytes" -eq 0 ]; then
		die "payload is empty: this is the unpackaged skeleton. See the build recipe at the top of scripts/make-run.sh"
	fi

	base="${TMPDIR:-/tmp}"
	base="${base%/}"
	WORKDIR="$(mktemp -d "$base/senboost-run.XXXXXX")"
	log "extracting payload to $WORKDIR"
	# `base64 -d` is supported by GNU coreutils and by macOS since 10.13;
	# fall back to `openssl base64 -d` for older environments.
	if ! tail -n +"$offset" "$0" | base64 -d 2>/dev/null | tar -xzf - -C "$WORKDIR"; then
		rm -rf -- "$WORKDIR"
		WORKDIR="$(mktemp -d "$base/senboost-run.XXXXXX")"
		tail -n +"$offset" "$0" | openssl base64 -d | tar -xzf - -C "$WORKDIR" ||
			die "cannot decode payload"
	fi

	[ -x "$WORKDIR/senboost" ] || die "payload has no executable senboost"
	if [ -f "$WORKDIR/senboost.sha256" ]; then
		log "verifying payload checksums"
		if command -v sha256sum >/dev/null 2>&1; then
			(cd "$WORKDIR" && sha256sum -c senboost.sha256) || die "payload checksum mismatch"
		else
			(cd "$WORKDIR" && shasum -a 256 -c senboost.sha256) || die "payload checksum mismatch"
		fi
	fi
	if [ -f "$WORKDIR/VERSION" ]; then
		log "payload version: $(cat "$WORKDIR/VERSION")"
	fi
}

# ---------------------------------------------------------------------------
# dependencies
# ---------------------------------------------------------------------------

have_pkgconfig() { command -v pkg-config >/dev/null 2>&1; }

has_lib() {
	# has_lib <pkg-config name> <ldconfig substring>
	if have_pkgconfig && pkg-config --exists "$1" 2>/dev/null; then
		return 0
	fi
	if command -v ldconfig >/dev/null 2>&1; then
		ldconfig -p 2>/dev/null | grep -q -- "$2"
		return $?
	fi
	return 1
}

check_deps() {
	if [ "$SKIP_DEPS" -eq 1 ]; then
		warn "dependency checks skipped (--skip-deps)"
		return 0
	fi
	if [ "$(uname -s)" != "Linux" ]; then
		warn "this .run targets Linux; skipping distribution checks on $(uname -s)"
		return 0
	fi

	local soft_missing=() hard_missing=()

	command -v nft >/dev/null 2>&1 || soft_missing+=("nft (nftables)")
	if ! command -v pkcheck >/dev/null 2>&1 &&
		! command -v pkaction >/dev/null 2>&1 &&
		[ ! -x /usr/lib/polkit-1/polkitd ]; then
		soft_missing+=("polkit")
	fi
	has_lib gtk+-3.0 "libgtk-3.so" || hard_missing+=("GTK3")
	has_lib webkit2gtk-4.1 "libwebkit2gtk-4.1.so" || hard_missing+=("WebKit2GTK 4.1")

	local apt_hint="sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev nftables policykit-1"

	if [ "${#soft_missing[@]}" -gt 0 ]; then
		warn "missing optional runtime pieces: ${soft_missing[*]}"
		warn "install them with: $apt_hint"
	fi
	if [ "${#hard_missing[@]}" -gt 0 ]; then
		printf 'error: missing required GUI libraries: %s\n' "${hard_missing[*]}" >&2
		printf 'install them with:\n  %s\n' "$apt_hint" >&2
		printf 'or rerun with --skip-deps if you manage packages yourself.\n' >&2
		exit 3
	fi
	log "dependency check passed"
}

configure_webkit() {
	# WebKitGTK's DMA-BUF renderer is broken with the proprietary NVIDIA
	# driver. The upstream workaround is to disable it for the process tree.
	if [ -n "${WEBKIT_DISABLE_DMABUF_RENDERER:-}" ]; then
		return 0
	fi
	if [ -e /proc/driver/nvidia/version ] || command -v nvidia-smi >/dev/null 2>&1; then
		export WEBKIT_DISABLE_DMABUF_RENDERER=1
		log "NVIDIA detected: WEBKIT_DISABLE_DMABUF_RENDERER=1"
	fi
}

# ---------------------------------------------------------------------------
# install
# ---------------------------------------------------------------------------

as_root() {
	if [ "$VERBOSE" -eq 1 ]; then
		printf '+ %s\n' "$*" >&2
	fi
	if [ "$(id -u)" -eq 0 ]; then
		"$@"
	elif command -v sudo >/dev/null 2>&1; then
		sudo -E "$@"
	else
		die "root privileges required for: $* (sudo not found)"
	fi
}

path_writable() {
	# Walk up to the nearest existing ancestor: /opt/senboost does not exist
	# yet, /opt does.
	local dir="$1"
	while [ ! -e "$dir" ]; do
		dir="$(dirname "$dir")"
	done
	[ -w "$dir" ]
}

priv_to() {
	# Elevate only for destinations the current user cannot write, so a
	# --target inside $HOME needs no sudo at all.
	local dir="$1"
	shift
	if path_writable "$dir"; then
		"$@"
	else
		as_root "$@"
	fi
}

helper_supports_from() {
	# Future helper interface: `setup --from DIR --to DIR`. Detect it instead
	# of assuming, because the current helper only knows --source/--target.
	"$1" setup --help 2>&1 | grep -q -- '--from'
}

install_with_from() {
	local helper="$1"
	log "installing $APP_NAME into $TARGET via helper (--from)"
	priv_to "$TARGET" "$helper" setup --from "$WORKDIR" --to "$TARGET"
}

install_gui_side() {
	# Fallback for the stage-0 helper, which copies only itself. The GUI
	# binary, launcher and icon still have to land on disk.
	local helper="$1"
	log "installing $APP_NAME into $TARGET via helper (--source/--target)"
	priv_to "$TARGET" "$helper" setup --source "$helper" --target "$TARGET"

	log "installing GUI binary and desktop entry"
	priv_to "$TARGET" install -d -m 0755 "$TARGET/bin"
	priv_to "$TARGET/bin" install -m 0755 "$WORKDIR/senboost" "$TARGET/bin/senboost"

	if [ -f "$WORKDIR/senboost.desktop" ]; then
		priv_to "$APPLICATIONS_DIR" install -d -m 0755 "$APPLICATIONS_DIR"
		sed "s|^Exec=.*|Exec=$TARGET/bin/senboost|" \
			"$WORKDIR/senboost.desktop" >"$WORKDIR/senboost.desktop.tmp"
		priv_to "$APPLICATIONS_DIR" install -m 0644 "$WORKDIR/senboost.desktop.tmp" \
			"$APPLICATIONS_DIR/$APP_ID.desktop"
	fi
	if [ -f "$WORKDIR/senboost.png" ]; then
		priv_to "$ICONS_DIR" install -d -m 0755 "$ICONS_DIR"
		priv_to "$ICONS_DIR" install -m 0644 "$WORKDIR/senboost.png" "$ICONS_DIR/$APP_ID.png"
	fi
}

confirm() {
	[ "$ASSUME_YES" -eq 1 ] && return 0
	if [ ! -t 0 ]; then
		return 0
	fi
	printf 'Install %s to %s? [Y/n] ' "$APP_NAME" "$TARGET"
	local answer
	read -r answer || answer=""
	case "$answer" in
	"" | y | Y | yes | YES) return 0 ;;
	*) die "aborted by user" ;;
	esac
}

do_install() {
	confirm
	if [ -x "$WORKDIR/senboost-helper" ]; then
		if helper_supports_from "$WORKDIR/senboost-helper"; then
			install_with_from "$WORKDIR/senboost-helper"
		else
			install_gui_side "$WORKDIR/senboost-helper"
		fi
	elif [ -x "$WORKDIR/senboost" ]; then
		# No helper in the payload: the GUI owns the whole setup path.
		log "helper not found, delegating to: senboost --setup"
		priv_to "$TARGET" "$WORKDIR/senboost" --setup
	else
		die "payload contains neither senboost-helper nor senboost"
	fi

	[ -x "$TARGET/bin/senboost" ] || warn "$TARGET/bin/senboost not found; check the install manifest"
	log "installed. Manifest: $TARGET/install.json"
}

do_uninstall() {
	local helper="$TARGET/bin/senboost-helper"
	[ -x "$helper" ] || die "helper not installed at $helper"
	priv_to "$TARGET" "$helper" remove --target "$TARGET"
	log "removed $APP_NAME from $TARGET"
}

launch() {
	local app="$TARGET/bin/senboost"
	[ -x "$app" ] || app="$WORKDIR/senboost"
	if [ "$NO_WINDOW" -eq 1 ]; then
		log "--no-window: not starting the application"
		return 0
	fi
	log "starting $APP_NAME"
	# The extracted directory is no longer needed; clear the trap target so
	# the GUI sees a clean temporary directory.
	rm -rf -- "$WORKDIR"
	WORKDIR=""
	exec "$app"
}

main() {
	UNINSTALL=0
	parse_args "$@"
	if [ "$UNINSTALL" -eq 1 ]; then
		do_uninstall
		return 0
	fi
	extract_payload
	check_deps
	configure_webkit
	do_install
	launch
}

main "$@"

# Installer body ends here. Everything below is the payload container.
# Do not add code after this line: it must stay the last plain-text line.
exit 0
# shellcheck disable=SC2317  # the marker and everything below it are payload
__SENBOOST_PAYLOAD_BELOW__
