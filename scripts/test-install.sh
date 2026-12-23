#!/usr/bin/env bash
# The fixture never invokes real service/account management or downloads.
set -euo pipefail
cd "$(dirname "$0")"
source ./install.sh
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
binary=$fixture/bin/chunkd
unit=$fixture/system/chunkd.service
config=$fixture/etc/chunkd/chunkd.env
data=$fixture/data
lock=$fixture/lock
mkdir -p "$(dirname "$binary")" "$(dirname "$unit")"
check_root() { :; }
check_systemd() { :; }
ensure_account() { :; }
ensure_data() { mkdir -p "$data"; }
uname() {
    case $1 in -s) echo Linux ;; -m) echo "${architecture:-x86_64}" ;; esac
}
stat() {
    # Root ownership check only; actual paths and writes remain real fixtures.
    case $2 in %u) echo 0 ;; *) command stat "$@" ;; esac
}
systemctl() {
    printf '%s\n' "$*" >>"$fixture/service.log"
    if [[ $1 == start && ${fail_start:-0} == 1 ]]; then return 1; fi
}
healthy() { return 0; }
# Use real SHA256 verification and copy the fake HTTP assets into the real temp download.
fetch() {
    case $1 in
        --output)
            if [[ $2 == /dev/null ]]; then
                echo "$repo/releases/tag/v1.2.3"
            elif [[ $3 == */SHA256SUMS ]]; then
                cp "$fixture/SHA256SUMS" "$2"
            else
                [[ $3 == "$repo/releases/download/"*/chunkd-linux-* ]]
                cp "$fixture/artifact" "$2"
            fi
            printf '%s\n' "${@: -1}" >>"$fixture/download.log"
            ;;
        *) return 1 ;;
    esac
}
release() {
    printf '%s' "$1" >"$fixture/artifact"
    local hash
    hash=$(sha256sum "$fixture/artifact"); hash=${hash%% *}
    printf '%s  chunkd-linux-amd64\n%s  chunkd-linux-arm64\n' "$hash" "$hash" >"$fixture/SHA256SUMS"
}
run() { (main "$@"); }
release first
run --origin https://panel.example.org
[[ $(cat "$binary") == first ]]
grep -Fxq 'CHUNKD_ORIGIN=https://panel.example.org' "$config"
grep -Fxq 'KillMode=mixed' "$unit"
grep -Fxq "$repo/releases/download/v1.2.3/chunkd-linux-amd64" "$fixture/download.log"
printf world >"$data/world"
printf '\n# operator settings\n' >>"$config"
cp "$config" "$fixture/config.before"
: >"$fixture/service.log"
run
! grep -q '^stop ' "$fixture/service.log"
cmp "$fixture/config.before" "$config"
release second
run --version v1.2.4
[[ $(cat "$binary") == second && $(cat "$binary.previous") == first ]]
[[ $(cat "$data/world") == world ]]
cmp "$fixture/config.before" "$config"
grep -Fxq 'stop chunkd.service' "$fixture/service.log"
release third
: >"$fixture/service.log"
printf invalid >"$fixture/SHA256SUMS"
if run --version v1.2.5; then echo 'Accepted bad checksum' >&2; exit 1; fi
[[ $(cat "$binary") == second ]] && ! grep -Eq "^(stop|start|enable|disable|daemon-reload)" "$fixture/service.log"
release third
printf altered >"$fixture/artifact"
if run --version v1.2.5; then echo 'Accepted checksum mismatch' >&2; exit 1; fi
[[ $(cat "$binary") == second ]]
release third
if fail_start=1 run --version v1.2.5; then echo 'Accepted failed startup' >&2; exit 1; fi
[[ $(cat "$binary") == second && $(cat "$data/world") == world ]]
grep -Fxq 'disable chunkd.service' "$fixture/service.log"
release fourth
architecture=aarch64 run --version v1.2.6
grep -Fxq "$repo/releases/download/v1.2.6/chunkd-linux-arm64" "$fixture/download.log"
[[ $(cat "$binary") == fourth ]]
if run --origin https://wrong.example; then echo 'Overwrote config' >&2; exit 1; fi
if run --version ../../bad; then echo 'Accepted invalid tag' >&2; exit 1; fi
if architecture=riscv64 run; then echo 'Accepted unsupported arch' >&2; exit 1; fi
cmp "$fixture/config.before" "$config"
printf '\nInstaller fixture tests passed.\n'
