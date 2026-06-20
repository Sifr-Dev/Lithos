# Lithos packaging

Distribution packaging for Lithos 0.2.0: Debian, Fedora, openSUSE, Gentoo and
Nix. AUR is intentionally out of scope. Nothing here has been submitted to a
distribution, tagged or published.

## Version and source

The packages build from the source tree at commit
`8636bf40780080e884e085756c0841c83d44545e` and stamp the binaries with version
`0.2.0`. That is the tree the packaging was prepared and verified against.

Two version facts matter:

- The newest published upstream tag is `v0.1.0`, and that tag predates
  `cmd/`: it contains the engine, BSON codec and storage packages but no
  `lithos`, `lithosd` or `lithos-bench` commands. It therefore cannot produce
  the binaries this packaging installs.
- `v0.2.0` has **not** been created. Per the packaging instruction, no tag was
  made. The distro metadata is ready for `v0.2.0` at the commit above.

The Gentoo `SRC_URI` and the Nix `fetchTarball` URL point at the `v0.2.0` tag
archive, as required. Their SHA-256 is

```
525259a19ca6a06571fe953e810675101c86be9fbd63ab5bbcaea74998ac13c2
```

The hash was computed from the codeload archive of that tag, reproduced from
the release commit with the same recipe GitHub uses:

```sh
git archive --format=tar --prefix=Lithos-0.2.0/ 8636bf4 | gzip -n \
  | sha256sum
```

That recipe was validated byte-for-byte against the published `v0.1.0` tag
archive (`e059268e333ca91d34204958a391e08e5bec383691e31030e40e8cc6fa3335cd`
for both `git archive` and the downloaded tarball). Until `v0.2.0` exists, fetch
these two channels from a checkout or change the URL to the commit archive
(`.../archive/8636bf4....tar.gz`,
SHA-256 `8ff7452bc8ad95ce85bc31336d210145a09f398ed6dff0ae40fc52cbd2bb55a6`).

## Channels

| Channel | Files | Artefact | Status |
|---|---|---|---|
| Debian | `debian/` | `lithos_0.2.0_amd64.deb` | built and installed into a temporary root |
| Fedora | `fedora/lithos.spec` | `lithos-0.2.0-1.fc43.x86_64.rpm` | built, file list checked, extracted and run |
| openSUSE | `opensuse/lithos.spec` | `lithos-0.2.0-0.x86_64.rpm` | built, file list checked |
| Gentoo | `gentoo/lithos-0.2.0.ebuild`, `Manifest` | source ebuild | manifest hashes computed; ebuild not run |
| Nix | `nix/default.nix` | `/nix/store/...-lithos-0.2.0` | built with the local store and a local source snapshot |

All channels install the same three programs into the system `bin` directory:
`lithosd` (server), `lithos` (CLI) and `lithos-bench` (benchmark runner). The
Go binaries are built with `CGO_ENABLED=0` and are statically linked in the
Debian and RPM packages.

## Debian

`debian/` has no debhelper dependency. `debian/rules` is a plain makefile that
builds the three commands, stages them and calls `dpkg-gencontrol` +
`dpkg-deb`; the only build dependency is the Go toolchain.

```sh
packaging/debian/build-deb.sh
```

The script copies the committed tree to a scratch directory, puts
`packaging/debian` in place as `debian/` and writes the artefacts to
`packaging/debian/output/`. `-d` is passed because this host is Arch and
cannot satisfy `golang-any`; on Debian, install `golang-any` and drop `-d`.

Checked:

```console
$ dpkg-deb -I packaging/debian/output/lithos_0.2.0_amd64.deb
 Package: lithos
 Version: 0.2.0
 Architecture: amd64
 ...
$ dpkg-deb -c packaging/debian/output/lithos_0.2.0_amd64.deb
 -rwxr-xr-x root/root   3481760 ./usr/bin/lithos
 -rwxr-xr-x root/root   4047008 ./usr/bin/lithos-bench
 -rwxr-xr-x root/root   4014240 ./usr/bin/lithosd
 ...
$ root=$(mktemp -d)   # after creating var/lib/dpkg/{info,updates,triggers} and status
$ dpkg --instdir="$root" --admindir="$root/var/lib/dpkg" \
    --force-not-root --force-bad-path -i ...deb
$ dpkg-query --admindir="$root/var/lib/dpkg" \
    -W -f='${Package} ${Version} ${Status}\n' lithos
lithos 0.2.0 install ok installed
$ "$root/usr/bin/lithos" version
0.2.0
$ "$root/usr/bin/lithosd" -version
lithosd 0.2.0
```

The package has no `Depends`: the binaries are static and use no shared
libraries.

## Fedora and openSUSE

Both specs build from the release tarball and use `%autosetup -n
Lithos-%{version}`. The openSUSE spec selects `go` on SUSE and `golang`
elsewhere.

```sh
top=$(mktemp -d)
mkdir -p "$top"/{BUILD,BUILDROOT,RPMS,SOURCES,SPECS,SRPMS}
cp lithos-0.2.0.tar.gz "$top/SOURCES/"
rpmbuild --define "_topdir $top" -ba packaging/fedora/lithos.spec
rpmbuild --define "_topdir $top" -ba packaging/opensuse/lithos.spec
```

`lithos-0.2.0.tar.gz` is the tag archive above; locally it can be produced with
`git archive --format=tar.gz --prefix=Lithos-0.2.0/ 8636bf4`.

Checked with `rpm -qpl` and `rpm -qpi`; the Fedora RPM was also unpacked with
`rpm2cpio | cpio -idm` and both `lithos version` and `lithosd -version` printed
`0.2.0`. A real `rpm -i --root` install was not possible as a non-root user
(the rpm transaction needs `chroot`), so the rpmdb install path is unverified.
The openSUSE spec was additionally built with `--define 'suse_version 1600'` to
exercise the SUSE branch.

## Gentoo

The ebuild uses EAPI 8, `go-module.eclass` and `ego`, installs the three
binaries with `dobin`, and runs `ego test ./...`.

```sh
mkdir -p /var/db/repos/local/lithos
cp packaging/gentoo/* /var/db/repos/local/lithos/
cd /var/db/repos/local/lithos
ebuild lithos-0.2.0.ebuild manifest   # after v0.2.0 is tagged
emerge --ask =lithos-0.2.0
```

Status: `Manifest` contains the BLAKE2B and SHA-512 for the tag archive and
`bash -n` accepts the ebuild, but there is no Portage on this host, so the
ebuild was not executed and the build was not verified. It also cannot fetch
until the `v0.2.0` tag exists.

## Nix

```sh
nix-build -E 'with import <nixpkgs> {}; callPackage ./packaging/nix {}'
```

`default.nix` uses `buildGoModule`, `vendorHash = null` (Lithos has no
third-party modules), builds the three `subPackages`, runs the test suite and
stamps `main.version=0.2.0`. It takes an optional `src` argument so a checkout
or commit archive can be used before the tag exists.

The expression was built successfully with nixpkgs `nixos-25.11`
(Go 1.25.10) using a local store and the 0.2.0 source snapshot:

```sh
nix-build --store /tmp/opencode/nixstore \
  -I nixpkgs=/tmp/opencode/nixpkgs-nixos-25.11 \
  --option sandbox false --no-out-link \
  -E 'with import <nixpkgs> {}; callPackage ./packaging/nix { src = /tmp/opencode/lithos-src; }'
```

The built binaries printed `0.2.0` (`lithosd -version` printed `lithosd
0.2.0`). The default tag-based `src` could not be fetched because `v0.2.0`
does not exist yet.

On this workstation the system Nix store is root-owned and `nix-daemon` is
inactive, so a normal `nix-build` fails with a permission error on
`/nix/var/nix/db/big-lock`; the local `--store` above is why the build could
still be verified.

## Not done

- No AUR package, no distro submission, no tag and no release were created.
- Debian: no source package (`.dsc`) or signing; only the binary package was
  built.
- Fedora/openSUSE: no mock/osc build, no rpmdb install, no GPG signature.
- Gentoo: no Portage run and no `pkgcheck`.
- Nix: no build from the tag archive (tag missing) and no Hydra/CI run.
