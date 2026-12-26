#!/usr/bin/env bash
# Helpers shared by install.sh, rootfs.sh and dev-up.sh. Sourced, never executed.
#
# The only thing worth keeping in one place is render(): the executor/gateway configurations are the one set of
# files whose placeholder set has to stay in step with what the services expect, and two copies of that list is
# how a new placeholder ends up empty in one path and correct in the other.
#
# Callers must have exported the variables before calling render() (install.sh and dev-up.sh both load
# /etc/flame/flame.env or .devrun/flame.env first).

log()  { printf '\033[36m==> %s\033[0m\n' "$*"; }
warn() { printf '\033[33m    warning: %s\033[0m\n' "$*"; }
die()  { printf '%s: %s\n' "${0##*/}" "$*" >&2; exit 1; }

# Hex, not base64: this value lands inside a URL (the LiteLLM DSN) and inside shell assignments, where base64's
# +, / and = would need escaping in both.
rand_hex() { openssl rand -hex 24; }

# Variables a template may reference. Keep in step with config/sandboxd.yaml, browserd.yaml, sandboxg.yaml,
# browserg.yaml and redis/redis.conf.tmpl - dev-up.sh checks the set and fails loudly on an unlisted placeholder.
RENDER_VARS="SANDBOX_TOKEN BROWSER_TOKEN REDIS_PASSWORD FLAME_TAG FLAME_IMAGE_NS FLAME_CONSUL_ADDR_HOST FLAME_CONSUL_ADDR_NET FLAME_REDIS_ADDR"

# The one place an image name is built: `flame` is what a locally built release uses, a registry delivery sets it to
# e.g. ghcr.io/acme/flame (install.sh --registry does that). compose, sandboxd.yaml and images.sh all repeat the
# default rather than reading this file - compose is a data file and images.sh never sources it - so a change here has
# to be mirrored in those three places.
: "${FLAME_IMAGE_NS:=flame}"
export FLAME_IMAGE_NS

# render <template> <output> [mode] - substitute ${VAR} for the variables above.
#
# sed over a named list rather than envsubst: envsubst replaces every $NAME it can resolve, which would also eat
# the nginx-style $host / $http_upgrade in a template that ever grows one. A placeholder that survives is
# reported: an empty token is not a startup error, it is a 401 three weeks later.
render() {
    local src=$1 dst=$2 mode=${3:-0644} tmp v val
    tmp=$(mktemp)
    cp "$src" "$tmp"
    for v in $RENDER_VARS; do
        val=${!v:-}
        val=$(printf '%s' "$val" | sed -e 's/[\\/&|]/\\&/g')
        sed -i "s|\${${v}}|${val}|g" "$tmp"
    done
    if grep -q '\${' "$tmp"; then
        warn "unresolved placeholder in $dst: $(grep -o '\${[A-Za-z_]*}' "$tmp" | sort -u | tr '\n' ' ')"
    fi
    mkdir -p "$(dirname "$dst")"
    install -m "$mode" "$tmp" "$dst"
    rm -f "$tmp"
}

# check_render_vars <config dir> - fail if a *rendered* template uses an unknown placeholder.
#
# nexus.yaml is deliberately excluded: its ${VAR} placeholders are expanded by nexus from the environment at
# startup, not by render(), and it never passes through this script.
check_render_vars() {
    local dir=$1 used
    used=$(grep -oh '\${[A-Za-z_]*}' \
        "$dir"/sandboxd.yaml "$dir"/browserd.yaml "$dir"/sandboxg.yaml "$dir"/browserg.yaml \
        "$dir"/redis/redis.conf.tmpl 2>/dev/null | tr -d '${}' | sort -u)
    local unknown=""
    for v in $used; do
        case " $RENDER_VARS " in
            *" $v "*) ;;
            *) unknown="$unknown $v" ;;
        esac
    done
    [ -z "$unknown" ] || die "templates use placeholders render() does not set:$unknown (add them to RENDER_VARS)"
}

# ---------------------------------------------------------------------------
# Image names
# ---------------------------------------------------------------------------
# One definition each, because three callers ask the same question: images.sh builds and pushes them, install.sh checks
# they are present, release.sh writes the same set into the bundle. The upstream images are read from compose.yaml
# instead of being repeated - the tag written there is exactly the tag that has to be pulled, and a second copy would
# drift the first time compose is bumped.

# flame_images <namespace> <tag> - the five images this repository builds; base first, because the others are FROM it.
flame_images() {
    printf '%s\n' \
        "$1/base:$2" \
        "$1/nexus:$2" \
        "$1/gateway:$2" \
        "$1/web:$2" \
        "$1/sandbox:$2"
}

# flame_runtime_images <namespace> <tag> - what a running host needs. base is build-time only: the final images carry
# its layers, so pulling or saving it separately would add a few hundred megabytes and satisfy nothing.
flame_runtime_images() {
    flame_images "$1" "$2" | grep -v '/base:'
}

# upstream_images <deploy/prod> - the literal image references compose pulls (consul, postgres, redis, litellm).
# Lines starting with a `$` are skipped on purpose: those are the Flame images, whose namespace is the caller's.
upstream_images() {
    grep -hE '^[[:space:]]+image:' "$1/compose.yaml" "$1/compose.multi-host.yaml" 2>/dev/null \
        | sed -e 's/^[[:space:]]*image:[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/^"//' -e 's/"$//' \
        | grep -v '^[$]' \
        | sort -u
}

# required_images <deploy/prod> <namespace> <tag> - everything `flame up -d` can ask for, on either delivery path.
required_images() {
    { flame_runtime_images "$2" "$3"; upstream_images "$1"; } | sort -u
}

# ---------------------------------------------------------------------------
# nsjail rootfs permissions
# ---------------------------------------------------------------------------
# Two host shapes, one rule each:
#
# - a normal Linux host honours the setuid bit on nsjail. It runs as euid 0, creates its mount targets as root and
#   the rootfs root stays root:root 0755. Nothing is required from the installer.
# - where setuid is not honoured (WSL2, a nosuid filesystem, a container without CAP_SETUID) nsjail falls back to an
#   unprivileged user namespace: uid 0 inside it maps to host uid 1000, and nsjail then creates the same mount
#   targets (/workspace, /proc, ...) inside the rootfs root as uid 1000. That one directory has to be group 1000
#   and group-writable (0775). rootfs.sh applies it to every export, install.sh checks it and repairs it on a real
#   install, so a new image generation cannot be forgotten.
FLAME_ROOTFS_GID=1000

# nsjail_unprivileged [nsjail-path] - true when this host cannot rely on setuid for nsjail (the WSL2 case), false on
# the normal setuid host.
#
# Probed the INSTALL.md §4 way: a throwaway setuid copy of the id binary (usually /usr/bin/id), run as uid 1000, prints
# euid=0 when setuid is honoured and euid=1000 when it is ignored (a shell copy would be unreliable: some shells drop
# privileges). id rather than /bin/sh is the same idea with no dependency on the shell's privilege handling.
# When the probe cannot run (not root, a read-only directory) WSL is recognised by its kernel string or the variable
# WSL sets, and elsewhere the setuid bit on nsjail itself is the best available answer.
nsjail_unprivileged() {
    local bin=${1:-/usr/local/bin/nsjail} dir probe idbin out
    # Probe on the same filesystem as the binary (that is the mount whose nosuid flag matters); a bare name in PATH
    # is not a directory, so fall back to the install location the template uses.
    case "$bin" in
        */*) dir=$(dirname -- "$bin") ;;
        *)   dir=/usr/local/bin ;;
    esac
    if [ "$(id -u)" -eq 0 ] && probe=$(mktemp "$dir/.flame-setuid-probe.XXXXXX" 2>/dev/null); then
        idbin=$(command -v id 2>/dev/null || true)
        if [ -n "$idbin" ] && cp "$idbin" "$probe" 2>/dev/null && chmod 4755 "$probe" 2>/dev/null; then
            if command -v setpriv >/dev/null 2>&1; then
                out=$(setpriv --reuid=1000 --regid=1000 --clear-groups "$probe" 2>/dev/null || true)
            elif id flame >/dev/null 2>&1; then
                out=$(runuser -u flame -- "$probe" 2>/dev/null || true)
            else
                out=""
            fi
            rm -f "$probe"
            case "$out" in
                *euid=0*) return 1 ;;
                *euid=*)  return 0 ;;
            esac
        else
            rm -f "$probe"
        fi
    fi
    if grep -qi microsoft /proc/version 2>/dev/null || [ -n "${WSL_DISTRO_NAME:-}" ]; then
        return 0
    fi
    [ -f "$bin" ] || return 1
    [ "$(stat -c %a "$bin" 2>/dev/null | cut -c1)" != "4" ]
}

# wsl1 - true on WSL1, the syscall-translation layer: it has no Linux kernel of its own, so cgroup v2 and user
# namespaces do not exist and nsjail cannot run at all. WSL2 (a real kernel in a VM) is the only WSL that is supported;
# both rootfs.sh and install.sh reject WSL1 rather than letting it fall into the WSL2 fallback branch below.
wsl1() {
    grep -qi microsoft /proc/version 2>/dev/null || [ -n "${WSL_DISTRO_NAME:-}" ] || return 1
    grep -qi 'microsoft-standard' /proc/version 2>/dev/null && return 1
    uname -r 2>/dev/null | grep -qi 'wsl2' && return 1
    return 0
}

# rootfs_perm_ok <dir> - does the rootfs root carry the permission an unprivileged nsjail needs (group 1000,
# group rwx)? Only asked about on the nsjail_unprivileged branch; a setuid host does not care.
rootfs_perm_ok() {
    local r=$1 mode
    [ -d "$r" ] || return 1
    [ "$(stat -c %g "$r" 2>/dev/null)" = "$FLAME_ROOTFS_GID" ] || return 1
    mode=$(stat -c %a "$r" 2>/dev/null || echo 0)
    [ $(( 8#$mode & 8#770 )) -eq $(( 8#770 )) ]
}

# rootfs_fix_perm <dir> - give the rootfs root the permission an unprivileged nsjail needs (group 1000, mode 0775).
rootfs_fix_perm() {
    chgrp "$FLAME_ROOTFS_GID" "$1"
    chmod 0775 "$1"
}
