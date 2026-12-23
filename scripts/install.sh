#!/usr/bin/env bash
# Install the official Linux release, without a compiler or container runtime.
# All host changes are confined to main; sourcing this file permits isolated tests.
set -euo pipefail

repo=https://github.com/NLstn/chunkd
binary=/usr/local/bin/chunkd
unit=/etc/systemd/system/chunkd.service
config=/etc/chunkd/chunkd.env
data=/var/lib/chunkd
lock=/run/chunkd-install.lock

die() { printf 'chunkd installer: %s\n' "$*" >&2; exit 1; }
usage() {
    cat <<'HELP'
Usage: install.sh [--version vX.Y.Z] [--origin https://panel.example.org]
Installs or updates Chunkd on a systemd Linux amd64/arm64 host.
The default version is the latest stable release. The origin is initial-install
only; existing configuration is preserved. Back up the data before upgrading.
HELP
}
valid_version() { [[ $1 =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; }
valid_origin() {
    [[ $1 =~ ^https://(\[[0-9a-fA-F:]+\]|[a-zA-Z0-9.-]+)(:[0-9]{1,5})?$ ]]
}
fetch() {
    curl --disable --fail --silent --show-error --location --proto '=https' \
        --proto-redir '=https' --connect-timeout 15 --max-time 300 "$@"
}
check_root() { [[ $EUID -eq 0 ]] || die 'Run with sudo or as root.'; }
check_systemd() { [[ -d /run/systemd/system ]] || die 'Running systemd required.'; }
# The download and manifest must belong to the same pinned release. Check only
# the exact expected basename, never let a downloaded manifest select local paths.
download() {
    local version=$1 arch=$2 dest=$3 resolved asset expected
    if [[ -z $version ]]; then
        resolved=$(fetch --output /dev/null --write-out '%{url_effective}' "$repo/releases/latest")
        version=${resolved#"$repo/releases/tag/"}
        [[ $resolved == "$repo/releases/tag/$version" ]] && valid_version "$version" ||
            die 'Could not resolve a stable release tag; specify --version.'
    fi
    asset=chunkd-linux-$arch
    fetch --output "$dest/$asset" "$repo/releases/download/$version/$asset"
    fetch --output "$dest/SHA256SUMS" "$repo/releases/download/$version/SHA256SUMS"
    expected=$(awk -v asset="$asset" '$2 == asset || $2 == "*" asset {print $1; n++} END {if(n != 1) exit 1}' "$dest/SHA256SUMS") ||
        die "Missing or ambiguous checksum for $asset."
    [[ $expected =~ ^[0-9a-fA-F]{64}$ ]] || die 'Invalid SHA256 checksum.'
    (cd "$dest"; printf '%s  %s\n' "$expected" "$asset" | sha256sum --check --strict -) ||
        die 'Checksum mismatch; nothing installed.'
}
# Refuse symlinks or unexpected objects at any managed target.
regular_or_absent() {
    [[ ! -L $1 && ( ! -e $1 || -f $1 ) ]] || die "Unexpected object: $1"
}
directory_or_absent() {
    [[ ! -L $1 && ( ! -e $1 || -d $1 ) ]] || die "Unexpected directory: $1"
}
atomic_install() {
    local src=$1 dest=$2 mode=$3 staged
    staged=$(mktemp "${dest}.XXXXXX")
    if ! install -m "$mode" -- "$src" "$staged" || ! mv -fT -- "$staged" "$dest"; then
        rm -f -- "$staged"
        die "Could not install $dest"
    fi
}
write_unit() {
    cat <<'UNIT'
# Managed by the official Chunkd installer.
[Unit]
Description=Chunkd Minecraft server manager
Wants=network-online.target
After=network-online.target

[Service]
Type=exec
User=chunkd
Group=chunkd
WorkingDirectory=/var/lib/chunkd
EnvironmentFile=/etc/chunkd/chunkd.env
ExecStart=/usr/local/bin/chunkd
Restart=on-failure
RestartSec=5s
# Let Chunkd send stop to Java processes before systemd signals the entire group.
KillMode=mixed
TimeoutStopSec=120s
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/chunkd

[Install]
WantedBy=multi-user.target
UNIT
}
ensure_account() {
    if ! getent passwd chunkd >/dev/null; then
        # Do not silently adopt a pre-existing, unrelated group.
        ! getent group chunkd >/dev/null || die 'The chunkd group already exists without the service account.'
        useradd --system --user-group --home-dir /var/lib/chunkd --shell /usr/sbin/nologin --no-create-home chunkd
    fi
    local entry name password uid gid gecos home shell
    entry=$(getent passwd chunkd)
    IFS=: read -r name password uid gid gecos home shell <<<"$entry"
    [[ $uid != 0 && $gid != 0 && $home == /var/lib/chunkd && ( $shell == /usr/sbin/nologin || $shell == /sbin/nologin ) && $(id -gn chunkd) == chunkd ]] ||
        die 'Existing chunkd account is not a dedicated non-root service account.'
}
ensure_data() {
    if [[ -e $data ]]; then
        [[ $(stat -c '%U:%G' "$data") == chunkd:chunkd ]] || die "Existing $data is not owned by chunkd; migrate manually."
        [[ $(stat -c '%a' "$data") == 700 ]] || die "Existing $data must have mode 0700; review it manually."
    else
        install -d -m 0700 -o chunkd -g chunkd -- "$data"
    fi
}
healthy() {
    local attempt response
    for attempt in {1..20}; do
        if systemctl is-active --quiet chunkd.service &&
            response=$(curl --disable --silent --fail --max-time 2 --noproxy '*' \
                'http://127.0.0.1:8080/odata/GetSession()') &&
            [[ $response == *'"Authenticated"'* && $response == *'"SetupRequired"'* ]]; then
            return 0
        fi
        sleep 1
    done
    return 1
}
main() {
    local version= origin= arch temp path fragment changed=0 had_binary=0
    while (($#)); do
        case $1 in
            --help|-h) usage; return ;;
            --version) (($# >= 2)) || die 'Missing version.'; version=$2; shift ;;
            --origin) (($# >= 2)) || die 'Missing origin.'; origin=$2; shift ;;
            *) die "Unknown option: $1" ;;
        esac
        shift
    done
    [[ -z $version ]] || valid_version "$version" || die 'Expected a stable tag such as v1.2.3.'
    [[ -z $origin ]] || valid_origin "$origin" || die 'Expected HTTPS origin without path, credentials or trailing slash.'
    check_root
    [[ $(uname -s) == Linux ]] || die 'Linux required.'
    case $(uname -m) in x86_64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; *) die 'Unsupported CPU architecture.' ;; esac
    for tool in curl sha256sum awk systemctl flock install mktemp stat getent id useradd; do
        command -v "$tool" >/dev/null || die "Missing prerequisite: $tool"
    done
    check_systemd
    umask 077
    regular_or_absent "$lock"
    exec 9>"$lock"
    flock -n 9 || die 'Another installation is in progress.'
    directory_or_absent "$(dirname "$config")"
    directory_or_absent "$data"
    for path in "$binary" "$binary.previous" "$unit" "$config"; do regular_or_absent "$path"; done
    for path in "$(dirname "$config")" "$(dirname "$binary")" "$binary" "$binary.previous" "$unit" "$config"; do
        if [[ -e $path ]]; then
            [[ $(stat -c %u "$path") == 0 ]] && (( (8#$(stat -c %a "$path") & 0022) == 0 )) ||
                die "Unsafe owner or permissions: $path"
        fi
    done
    systemctl show --property=Version --value >/dev/null
    fragment=$(systemctl show --property=FragmentPath --value chunkd.service 2>/dev/null || true)
    [[ -z $fragment || $fragment == "$unit" ]] || die "Conflicting systemd unit: $fragment"
    if [[ -e $unit ]]; then
        grep -Fxq '# Managed by the official Chunkd installer.' "$unit" ||
            die 'Existing unmanaged chunkd.service; migrate it manually.'
    elif [[ -e $binary ]]; then
        die 'Existing unmanaged Chunkd binary; migrate it manually.'
    fi
    if [[ -e $config && -n $origin ]]; then
        grep -Fxq "CHUNKD_ORIGIN=$origin" "$config" ||
            die "Existing configuration preserved; edit $config manually instead."
    fi
    temp=$(mktemp -d)
    trap "rm -rf -- $(printf '%q' "$temp")" EXIT
    # Nothing on the host (apart from the temporary download/lock) changes
    # until both official release assets have passed the checksum check.
    download "$version" "$arch" "$temp"
    ensure_account
    ensure_data
    if [[ ! -e $config ]]; then
        install -d -m 0750 -- "$(dirname "$config")"
        {
            printf 'CHUNKD_ORIGIN=%s\n' "${origin:-https://localhost}"
            printf 'CHUNKD_LISTEN=127.0.0.1:8080\nCHUNKD_DATA_DIR=/var/lib/chunkd\nCHUNKD_DEV=false\n'
        } >"$temp/env"
        atomic_install "$temp/env" "$config" 0600
    fi
    if [[ ! -e $unit ]]; then
        write_unit >"$temp/unit"
        atomic_install "$temp/unit" "$unit" 0644
    fi
    if [[ -e $binary ]]; then
        had_binary=1
    fi
    if [[ ! -e $binary ]] || ! cmp -s "$binary" "$temp/chunkd-linux-$arch"; then
        # Stage a binary copy before stopping the old daemon. Retain the old
        # executable for host recovery; never overwrite databases/worlds.
        if ((had_binary)); then
            atomic_install "$binary" "$binary.previous" 0755
        fi
        if ((had_binary)); then systemctl stop chunkd.service; fi
        atomic_install "$temp/chunkd-linux-$arch" "$binary" 0755
        changed=1
    fi
    if ! systemctl daemon-reload || ! systemctl start chunkd.service || ! healthy ||
        ! systemctl enable chunkd.service; then
        # A new binary may already have migrated the database. Do not start
        # an old binary automatically against potentially incompatible data.
        systemctl stop chunkd.service || die 'Could not stop the failed service; inspect systemctl status.'
        systemctl disable chunkd.service || die 'Could not disable the failed service; inspect systemctl status.'
        if ((changed && had_binary)); then
            atomic_install "$binary.previous" "$binary" 0755
            printf '%s\n' 'Previous binary restored; service left stopped. Check database compatibility and logs before restarting.' >&2
        fi
        die 'Service did not start successfully. Inspect journalctl -u chunkd.service; data has not been removed.'
    fi
    printf '\nChunkd installed and running on 127.0.0.1:8080.\n'
    printf 'Configure your HTTPS reverse proxy and matching origin in %s.\n' "$config"
    printf 'On first run, read the private setup token with: sudo cat %s/setup-token\n' "$data"
    printf 'Status/logs: systemctl status chunkd.service; journalctl -u chunkd.service\n'
}
if [[ ${BASH_SOURCE[0]:-} == "$0" || -z ${BASH_SOURCE[0]:-} ]]; then
    main "$@"
fi
