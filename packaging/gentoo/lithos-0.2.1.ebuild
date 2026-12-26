# Copyright 2026 Mohamed Abdullah Salahi
# Distributed under the terms of the MIT license.

EAPI=8

inherit go-module

DESCRIPTION="Document database with a BSON codec, a WAL and a MongoDB OP_MSG subset"
HOMEPAGE="https://github.com/Sifr-Dev/Lithos"
SRC_URI="https://github.com/Sifr-Dev/Lithos/archive/refs/tags/v${PV}.tar.gz -> ${P}.tar.gz"

LICENSE="MIT"
SLOT="0"
KEYWORDS="~amd64 ~arm64"
IUSE=""

BDEPEND=">=dev-lang/go-1.24"

S="${WORKDIR}/Lithos-${PV}"

src_compile() {
	local -x CGO_ENABLED=0
	ego build -buildvcs=false -trimpath -ldflags "-s -w -X main.version=${PV}" -o lithosd ./cmd/lithosd
	ego build -buildvcs=false -trimpath -ldflags "-s -w -X main.version=${PV}" -o lithos ./cmd/lithos
	ego build -buildvcs=false -trimpath -ldflags "-s -w -X main.version=${PV}" -o lithos-bench ./cmd/lithos-bench
}

src_test() {
	ego test ./...
}

src_install() {
	dobin lithosd lithos lithos-bench
	dodoc README.md LICENSE
	dodoc docs/architecture.md docs/limits.md docs/verification.md
}
