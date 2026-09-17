#!/bin/sh
# Build the Lithos .deb from this repository without requiring debhelper.
#
# The Debian packaging lives under packaging/debian, while dpkg insists on a
# debian/ directory at the source root. This script copies the committed tree
# to a scratch directory, drops packaging/debian in place as debian/, builds a
# binary-only package and leaves the artefacts in packaging/debian/output/.
#
# Pass a git ref to build that revision instead of the working tree's HEAD,
# for example: packaging/debian/build-deb.sh v0.2.1
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo=$(CDPATH= cd -- "$here/../.." && pwd)
ref=${1:-HEAD}
root=$(mktemp -d "${TMPDIR:-/tmp}/lithos-deb.XXXXXX")
src=$root/src
out=$here/output

cleanup() {
	rm -rf "$root"
}
trap cleanup EXIT INT TERM

mkdir -p "$src" "$out"
git -C "$repo" archive --format=tar "$ref" | tar -x -C "$src"
cp -R "$here" "$src/debian"
rm -rf "$src/debian/output"

cd "$src"
# -d: this host is not Debian, so dpkg cannot satisfy golang-any. A Debian
# build host will have the Build-Depends installed and can drop -d.
dpkg-buildpackage -b -us -uc -d

cp "$root"/lithos_*.deb "$out"/
cp "$root"/lithos_*.buildinfo "$out"/ 2>/dev/null || true
cp "$root"/lithos_*.changes "$out"/ 2>/dev/null || true

echo "artefacts in $out:"
ls -l "$out"
