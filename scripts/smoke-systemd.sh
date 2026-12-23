#!/usr/bin/env bash
# Real systemd test restricted to an ephemeral GitHub-hosted Linux runner.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux && $EUID -eq 0 ]] || {
    echo 'Only run on a disposable GitHub-hosted Linux runner as root.' >&2; exit 1;
}
[[ $# == 3 ]] || { echo 'Usage: smoke-systemd.sh INITIAL_ASSETS UPGRADE_ASSETS PYTHON_TEST' >&2; exit 1; }
initial=$(realpath "$1"); upgrade=$(realpath "$2"); checks=$(realpath "$3")
for p in /usr/local/bin/chunkd /usr/local/bin/chunkd.previous /etc/systemd/system/chunkd.service /etc/chunkd /var/lib/chunkd; do
    [[ ! -e $p && ! -L $p ]] || { echo "Unexpected pre-existing state: $p" >&2; exit 1; }
done
! getent passwd chunkd >/dev/null || { echo 'Unexpected existing chunkd account' >&2; exit 1; }
[[ $(ps -p 1 -o comm=) == systemd ]] || { echo 'Expected systemd PID 1 on hosted VM' >&2; exit 1; }
# Hosted runner images may make /usr/local/bin writable by their tooling user.
# The production installer correctly refuses this. Prepare only this directory
# with standard root ownership and permissions on the ephemeral VM; restore it
# during cleanup. Never weaken the installer ownership checks.
original_owner=$(stat -c '%u:%g' /usr/local/bin)
original_mode=$(stat -c '%a' /usr/local/bin)
state=$(mktemp -d)
cleanup() {
    local rc=$?
    if (( rc != 0 )); then systemctl status chunkd.service --no-pager || true; fi
    systemctl disable --now chunkd.service >/dev/null 2>&1 || true
    chown "$original_owner" /usr/local/bin
    chmod "$original_mode" /usr/local/bin
    rm -rf -- "$state"
}
trap cleanup EXIT
chown root:root /usr/local/bin
chmod 0755 /usr/local/bin
install_local_release() (
    # Use the actual installer, redirect only release downloads to checked local
    # assets. All filesystem/account/service management is real on this VM.
    assets=$1; version=$2
    source "$assets/install.sh"
    fetch() {
        [[ $# == 3 && $1 == --output ]] || return 1
        case ${3##*/} in chunkd-linux-amd64|SHA256SUMS) cp -- "$assets/${3##*/}" "$2" ;; *) return 1 ;; esac
    }
    main --version "$version" --origin https://panel.example.test
)
install_local_release "$initial" v0.0.1
systemctl is-active --quiet chunkd.service
systemctl is-enabled --quiet chunkd.service
[[ $(systemctl show -p User --value chunkd.service) == chunkd ]]
pid=$(systemctl show -p MainPID --value chunkd.service)
[[ $pid -gt 0 && $(ps -p "$pid" -o user= | xargs) == chunkd ]]
[[ $(stat -c '%U:%G %a' /var/lib/chunkd) == 'chunkd:chunkd 700' ]]
[[ $(stat -c '%U %a' /etc/chunkd/chunkd.env) == 'root 600' ]]
cp /etc/chunkd/chunkd.env "$state/config"
python3 "$checks" setup "$state"
install_local_release "$initial" v0.0.1
[[ $(systemctl show -p MainPID --value chunkd.service) == "$pid" ]]
cmp "$state/config" /etc/chunkd/chunkd.env
python3 "$checks" check "$state"
install_local_release "$upgrade" v0.0.2
systemctl is-active --quiet chunkd.service
systemctl is-enabled --quiet chunkd.service
cmp "$upgrade/chunkd-linux-amd64" /usr/local/bin/chunkd
cmp "$initial/chunkd-linux-amd64" /usr/local/bin/chunkd.previous
cmp "$state/config" /etc/chunkd/chunkd.env
python3 "$checks" check "$state"
systemctl restart chunkd.service
for _ in {1..20}; do curl --fail --silent --max-time 2 http://127.0.0.1:8080/odata/GetSession\(\) >/dev/null && break; sleep 1; done
python3 "$checks" logout "$state"
echo 'Real systemd install, health, no-op update, executable upgrade, config and session persistence passed.'
