#!/bin/sh
# Builds the Linux amd64 .deb for a desktop release from an already built
# stage/cove binary.
#
#   package-linux-deb.sh version <tag>
#   package-linux-deb.sh build <tag> <arch> <stage-dir> <out-dir>
set -eu
export LC_ALL=C
unset CDPATH

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
MAINTAINER="Cove Maintainers <noreply@github.com>"
HOMEPAGE="https://github.com/JessieKaa/cove"

die() {
  echo "package-linux-deb: $*" >&2
  exit 1
}

# debian_version maps a desktop release tag to a Debian version. The first "-"
# becomes "~" so pre-releases and -fork builds sort below their final release.
debian_version() {
  tag=$1
  version=${tag#v}
  case "$version" in
    *-*)
      prefix=${version%%-*}
      rest=${version#*-}
      version="${prefix}~${rest}"
      ;;
  esac
  printf '%s\n' "$version" | grep -Eq '^[0-9][A-Za-z0-9.+~]*$' ||
    die "unsupported Debian version ${version} from tag ${tag}"
  printf '%s\n' "$version"
}

validate_tag() {
  "$ROOT_DIR/scripts/validate-release-tag.sh" desktop "$1" ||
    die "invalid desktop release tag: $1"
}

cmd=${1:-}
case "$cmd" in
  version)
    [ "$#" -eq 2 ] || die "usage: package-linux-deb.sh version <tag>"
    validate_tag "$2"
    debian_version "$2"
    ;;
  build)
    [ "$#" -eq 5 ] || die "usage: package-linux-deb.sh build <tag> <arch> <stage-dir> <out-dir>"
    tag=$2
    arch=$3
    stage=$4
    out=$5
    validate_tag "$tag"
    [ "$arch" = "amd64" ] || die "unsupported architecture: $arch"
    [ -x "$stage/cove" ] || die "missing built binary: $stage/cove"
    command -v dpkg-deb >/dev/null 2>&1 || die "dpkg-deb not found"

    version=$(debian_version "$tag")
    work=$(mktemp -d)
    cleanup() { rm -rf "$work"; }
    trap cleanup EXIT INT TERM
    root="$work/root"

    mkdir -p "$root/usr/bin" "$root/usr/share/applications" \
      "$root/usr/share/icons/hicolor/512x512/apps" "$root/usr/share/doc/cove" "$root/DEBIAN"
    cp "$stage/cove" "$root/usr/bin/cove"
    cp "$ROOT_DIR/assets/cove.desktop" "$root/usr/share/applications/cove.desktop"
    cp "$ROOT_DIR/assets/icon.png" "$root/usr/share/icons/hicolor/512x512/apps/cove.png"
    cp "$ROOT_DIR/LICENSE" "$root/usr/share/doc/cove/copyright"
    chmod 0755 "$root/usr/bin/cove"
    chmod 0644 "$root/usr/share/applications/cove.desktop" \
      "$root/usr/share/icons/hicolor/512x512/apps/cove.png" \
      "$root/usr/share/doc/cove/copyright"
    # Directory modes must not depend on the builder's umask.
    chmod 0755 "$root"
    find "$root/usr" -type d -exec chmod 0755 {} +

    installed_size=$(du -sk "$root/usr" | cut -f1)
    cat > "$root/DEBIAN/control" <<EOF
Package: cove
Version: ${version}
Section: devel
Priority: optional
Architecture: ${arch}
Maintainer: ${MAINTAINER}
Homepage: ${HOMEPAGE}
Installed-Size: ${installed_size}
Depends: libgtk-4-1 (>= 4.14), libglib2.0-0, libcairo2, libgdk-pixbuf-2.0-0, git
Recommends: libx11-6, libxtst6, libsecret-1-0, libgtk4-layer-shell0, libwebkitgtk-6.0-4, gh, xdg-utils
Description: Cove desktop workspace for AI coding agents
 Lightweight, pure-Go desktop workspace for running and reviewing
 multiple AI coding agents in parallel across isolated Git worktrees.
EOF
    (
      cd "$root"
      find usr -type f | sort | xargs md5sum > DEBIAN/md5sums
    )

    epoch=${SOURCE_DATE_EPOCH:-$(git -C "$ROOT_DIR" log -1 --format=%ct 2>/dev/null || echo 0)}
    [ -n "$epoch" ] || epoch=0
    SOURCE_DATE_EPOCH=$epoch
    export SOURCE_DATE_EPOCH
    find "$root" -exec touch -h -d "@${epoch}" {} +

    if [ "$(dpkg --print-architecture)" = "$arch" ]; then
      got=$("$stage/cove" --version)
      [ "$got" = "cove ${tag}" ] ||
        die "binary version mismatch: got '${got}', want 'cove ${tag}'"
    fi

    mkdir -p "$out"
    deb="$out/Cove-${tag}-linux-${arch}.deb"
    rm -f "$deb"
    dpkg-deb --root-owner-group -Zxz --build "$root" "$deb" >/dev/null
    printf '%s\n' "$deb"
    ;;
  *)
    die "usage: package-linux-deb.sh version <tag> | build <tag> <arch> <stage-dir> <out-dir>"
    ;;
esac
