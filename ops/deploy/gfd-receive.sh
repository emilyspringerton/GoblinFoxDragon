#!/usr/bin/env bash
# gfd-receive -- the game box's half of GFD auto-deploy (.github/workflows/deploy.yml).
#
# Installed as /usr/local/sbin/gfd-receive on play.okemily.com and bound to the CI deploy key as a
# forced command in root's authorized_keys:
#   restrict,command="/usr/local/sbin/gfd-receive" ssh-ed25519 AAAA... gfd-ci-deploy
# so that key can do exactly one thing: hand this script a release tarball on stdin. Whatever command the
# client asks for is ignored. The tarball holds bin/mud, bin/server-go, data/, ops/genesis/ and REVISION.
#
# Steps: unpack into a staging dir, validate the layout, back up the live bin/ data/ ops/genesis to .prev/,
# install, restart gfd-server-go + gfd-mud, health-check. If the check fails, restore .prev/, restart, and
# exit 1 so the CI run goes red. State (/srv/games/gfd/var) is never touched.
set -euo pipefail

ROOT="${GFD_ROOT:-/srv/games/gfd}"   # override only for local tests; sshd forced commands get no client env
MAX_BYTES=$((256 * 1024 * 1024))
UNITS=(gfd-server-go gfd-mud)

log() { printf '[gfd-receive] %s\n' "$*"; }
die() { log "ERROR: $*" >&2; exit 1; }

exec 9>"${GFD_LOCK:-/run/lock/gfd-deploy.lock}"
flock -w 300 9 || die "another deploy holds the lock"

umask 022
stage="$(mktemp -d "$ROOT/.incoming.XXXXXX")"
trap 'rm -rf "$stage"' EXIT

# 1. Unpack. GNU tar refuses absolute and '..' member names by default; ownership comes from root, not the archive.
head -c "$MAX_BYTES" | tar -xz --no-same-owner -C "$stage" || die "bad tarball"

# 2. Validate: the expected layout only, no symlinks, no devices.
[ -z "$(find "$stage" -type l -o -type b -o -type c -o -type p -o -type s | head -1)" ] || die "tarball has links or special files"
for f in bin/mud bin/server-go; do [ -f "$stage/$f" ] && [ -x "$stage/$f" ] || die "missing executable $f"; done
[ -d "$stage/data" ] || die "missing data/"
[ -d "$stage/ops/genesis" ] || die "missing ops/genesis/"
for top in "$stage"/* ; do
  case "$(basename "$top")" in bin|data|ops|REVISION) ;; *) die "unexpected entry $(basename "$top")";; esac
done
rev="$(head -c 64 "$stage/REVISION" 2>/dev/null | tr -cd '0-9a-f')"
[ -n "$rev" ] || die "missing REVISION"
log "received $rev (live: $(cat "$ROOT/REVISION" 2>/dev/null || echo unknown))"

# 3. Back up what's live.
rm -rf "$ROOT/.prev" && mkdir -p "$ROOT/.prev/ops"
cp -a "$ROOT/bin" "$ROOT/.prev/bin"
[ -d "$ROOT/data" ] && cp -a "$ROOT/data" "$ROOT/.prev/data"
[ -d "$ROOT/ops/genesis" ] && cp -a "$ROOT/ops/genesis" "$ROOT/.prev/ops/genesis"
[ -f "$ROOT/REVISION" ] && cp -a "$ROOT/REVISION" "$ROOT/.prev/REVISION"

swap_dir() { # swap_dir <src> <dest>: replace dest with an exact copy of src
  rm -rf "$2.new"; cp -a "$1" "$2.new"; rm -rf "$2"; mv "$2.new" "$2"
}
install_from() { # install_from <dir>
  local src="$1"
  mkdir -p "$ROOT/bin" "$ROOT/ops"
  for b in mud server-go; do
    install -m 0755 "$src/bin/$b" "$ROOT/bin/.$b.new" && mv -f "$ROOT/bin/.$b.new" "$ROOT/bin/$b"
  done
  [ -d "$src/data" ] && swap_dir "$src/data" "$ROOT/data"
  [ -d "$src/ops/genesis" ] && swap_dir "$src/ops/genesis" "$ROOT/ops/genesis"
  if [ -f "$src/REVISION" ]; then cp "$src/REVISION" "$ROOT/REVISION"; fi
}

tcp_up() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }
healthy() {
  local i
  for i in $(seq 1 30); do
    if tcp_up 2323 && tcp_up 8480 && tcp_up 7070; then break; fi
    sleep 1
  done
  tcp_up 2323 && tcp_up 8480 && tcp_up 7070 || return 1
  sleep 5   # still up a few seconds later = not crash-looping under Restart=always
  for u in "${UNITS[@]}"; do systemctl is-active --quiet "$u" || return 1; done
  tcp_up 2323 && tcp_up 8480
}

# 4. Install and restart.
install_from "$stage"
systemctl restart "${UNITS[@]}"

if healthy; then
  log "deployed $rev: ${UNITS[*]} active; telnet 2323, web 8480, worldapi 7070 answering"
  exit 0
fi

# 5. Roll back.
log "health check FAILED for $rev; rolling back" >&2
journalctl -u gfd-mud -u gfd-server-go -n 40 --no-pager >&2 || true
install_from "$ROOT/.prev"
systemctl restart "${UNITS[@]}"
if healthy; then log "rolled back to $(cat "$ROOT/REVISION" 2>/dev/null || echo previous)" >&2
else log "ROLLBACK ALSO UNHEALTHY -- needs a human" >&2; fi
exit 1
