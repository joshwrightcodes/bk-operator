#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
# Check the licences of the modules that the operator binary links, and write their texts.
#
# go-licenses fails on a licence that an MIT binary cannot carry: a copyleft licence, one that
# forbids distribution, or one that it does not know.
#
# go-licenses saves the text of each module that the binary links into build/licenses. It skips
# the Go standard library, so this script adds the Go licence. The same files, with LICENSE,
# go to cmd/bk-operator/kodata/licenses, which ko copies into the image at
# /var/run/ko/licenses. GoReleaser runs this script before a build (before.hooks), so a release
# and a snapshot always carry the notices. build/ and kodata/licenses are git-ignored.
#
# Usage: scripts/licenses.sh        (mise run licenses)
#
# Exit status: 0 success, 1 failure, 2 usage error.
set -euo pipefail

readonly PROG="licenses"

say() { printf '%s: %s\n' "$PROG" "$*"; }
die() {
	printf '%s: %s\n' "$PROG" "$*" >&2
	exit 1
}
usage() {
	sed -n 's/^# Usage: /usage: /p' "${BASH_SOURCE[0]}" >&2
	exit 2
}

[[ $# -eq 0 ]] || usage
command -v go-licenses >/dev/null || die "go-licenses is not on the PATH: run mise run licenses"

root="$(git rev-parse --show-toplevel)"
cd "$root"

out="build/licenses"
kodata="cmd/bk-operator/kodata/licenses"

go-licenses check ./cmd/bk-operator --disallowed_types=forbidden,restricted,unknown

# --ignore leaves this module (MIT, the LICENSE file) out of the third-party texts.
# The warnings about assembly files are not errors: go-licenses cannot read the dependencies of
# non-Go code, and that code (xxhash, x/sys) has no other module.
go-licenses save ./cmd/bk-operator --save_path "$out" --force \
	--ignore github.com/joshwrightcodes/bk-operator

mkdir -p "$out/go-standard-library"
cp "$(go env GOROOT)/LICENSE" "$out/go-standard-library/LICENSE"

rm -rf "${kodata:?}"
mkdir -p "$kodata"
cp LICENSE "$kodata/"
mkdir -p "$kodata/third-party"
cp -R "$out/." "$kodata/third-party/"
say "wrote $out and $kodata"
