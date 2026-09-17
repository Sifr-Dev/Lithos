# Lithos packaging

Distribution packaging for Lithos 0.2.1: Debian, Fedora, openSUSE, Gentoo and
Nix. AUR is intentionally out of scope. Nothing here has been submitted to a
distribution.

## Version and source

The packages build from the `v0.2.1` tag (commit
`9be5f6131e86b62c2aafab265ba154796dfd2ca4`) and stamp the binaries with
version `0.2.1`. The release is published at
<https://github.com/Sifr-Dev/Lithos/releases/tag/v0.2.1>.

The tag archive GitHub serves is reproducible from the tag with the same recipe
GitHub uses:

```sh
git archive --format=tar --prefix=Lithos-0.2.1/ v0.2.1 | gzip -n \
  | sha256sum
```

That command and the downloaded
`https://github.com/Sifr-Dev/Lithos/archive/refs/tags/v0.2.1.tar.gz` both
produce the same 94535-byte archive:

| Hash | Value |
|---|---|
| SHA-256 | `d8dc9bbd0efaea369cc7c1520ee259b98908491647b77efc41ad4ce3fbe57eab` |
| BLAKE2B-512 | `b9186d1f7e72823bf4730939e8a2adca318e1d716833c56b4ef6bc692a2b82e2f1bdd6e7c7172f0e09e27385544f2c38761ef6c8bf6435aa6e326229f808f581` |
| SHA-512 | `c277f3d2a8f309142ad03cb601779b394125767a831585bfe15ca13be4e2c71cc288333e227612a1344b7e177a096bfc90284fd94ec4e74b4b881f4aa0314353` |
| NAR SHA-256 (Nix base32) | `1y4fp1189554ff8qkny1z88dcam3g6hs0gqba421qz1q73mj1sh0` |
| Size | 94535 bytes |

The Gentoo `SRC_URI` and the Nix `fetchTarball` URL point at that tag archive.
The Nix `sha256` is the hash of the unpacked tree (NAR), not of the tarball
file; `nix hash path` over the extracted `Lithos-0.2.1` directory gives it.

The older `v0.1.0` tag predates `cmd/`: it contains the engine, BSON codec and
storage packages but no `lithos`, `lithosd` or `lithos-bench` commands. It
therefore cannot produce the binaries this packaging installs, which is why
the recipes start at `v0.2.0`.

The recipes are re-pinned on `main` after each tag is published, because the
archive hashes only exist once the tag exists. The `packaging/` copy inside the
`v0.2.1` source archive therefore still targets `v0.2.0`; use the recipes from
`main`, which is what this document describes.

## Channels

| Channel | Files | Artefact | Status |
|---|---|---|---|
| Debian | `debian/` | `lithos_0.2.1_amd64.deb` | built from the tag and installed into a temporary root |
| Fedora | `fedora/lithos.spec` | `lithos-0.2.1-1.x86_64.rpm` | built from the tag archive, installed into a temporary rpm root and run |
| openSUSE | `opensuse/lithos.spec` | `lithos-0.2.1-0.x86_64.rpm` | built from the tag archive, file list checked |
| Gentoo | `gentoo/lithos-0.2.1.ebuild`, `Manifest` | source ebuild | manifest hashes verified against the tag archive; ebuild not run |
| Nix | `nix/default.nix` | `/nix/store/...-lithos-0.2.1` | NAR hash verified against the tag archive; build not rerun |

All channels install the same three programs into the system `bin` directory:
`lithosd` (server), `lithos` (CLI) and `lithos-bench` (benchmark runner). The
Go binaries are built with `CGO_ENABLED=0` and are statically linked in the
Debian and RPM packages.

## Debian

`debian/` has no debhelper dependency. `debian/rules` is a plain makefile that
builds the three commands, stages them and calls `dpkg-gencontrol` +
`dpkg-deb`; the only build dependency is the Go toolchain.

```sh
packaging/debian/build-deb.sh v0.2.1
```

The script copies the requested git ref (the tag here, `HEAD` by default) to a
scratch directory, puts `packaging/debian` in place as `debian/` and writes the
artefacts to `packaging/debian/output/`. `-d` is passed because this host is
Arch and cannot satisfy `golang-any`; on Debian, install `golang-any` and drop
`-d`.

Checked:

```console
$ dpkg-deb -I packaging/debian/output/lithos_0.2.1_amd64.deb
 Package: lithos
 Version: 0.2.1
 Architecture: amd64
 ...
$ dpkg-deb -c packaging/debian/output/lithos_0.2.1_amd64.deb
 -rwxr-xr-x root/root   3481760 ./usr/bin/lithos
 -rwxr-xr-x root/root   4047008 ./usr/bin/lithos-bench
 -rwxr-xr-x root/root   4014240 ./usr/bin/lithosd
 ...
$ root=$(mktemp -d)   # after creating var/lib/dpkg/{info,updates,triggers} and status
$ dpkg --instdir="$root" --admindir="$root/var/lib/dpkg" \
    --force-not-root --force-bad-path -i ...deb
$ dpkg-query --admindir="$root/var/lib/dpkg" \
    -W -f='${Package} ${Version} ${Status}\n' lithos
lithos 0.2.1 install ok installed
$ "$root/usr/bin/lithos" version
0.2.1
$ "$root/usr/bin/lithosd" -version
lithosd 0.2.1
$ "$root/usr/bin/lithos-bench" -version
lithos-bench 0.2.1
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
cp lithos-0.2.1.tar.gz "$top/SOURCES/"
rpmbuild --define "_topdir $top" --nodeps -bb packaging/fedora/lithos.spec
rpmbuild --define "_topdir $top" --nodeps \
  --define 'suse_version 1600' -bb packaging/opensuse/lithos.spec
```

`lithos-0.2.1.tar.gz` is the tag archive hashed above. `--nodeps` is needed on
this Arch host because the `golang` RPM is not installed; there it resolves to
the system Go toolchain.

The Fedora RPM was built from the tag archive, its file list was checked with
`rpm -qpl`, and it was installed into a temporary rpmdb root. `rpm --root`
needs `chroot`, so the install ran in a user namespace:

```sh
root=$(mktemp -d)
mkdir -p "$root/var/lib/rpm"
unshare -rm --map-root-user sh -c "
  rpm --root '$root' --dbpath '$root/var/lib/rpm' --initdb
  rpm --root '$root' --dbpath '$root/var/lib/rpm' \
    --nodeps --noscripts --nosignature --nodigest -i lithos-0.2.1-1.x86_64.rpm
  rpm --root '$root' --dbpath '$root/var/lib/rpm' -q lithos"
lithos-0.2.1-1.x86_64
$ "$root/usr/bin/lithos" version
0.2.1
$ "$root/usr/bin/lithosd" -version
lithosd 0.2.1
$ "$root/usr/bin/lithos-bench" -version
lithos-bench 0.2.1
```

The RPMs are unsigned, hence `--nosignature`; a real installation would use a
signed package and the normal transaction scripts. The openSUSE spec was built
with the same source and `--define 'suse_version 1600'` to exercise the SUSE
branch; its RPM was not installed.

## Gentoo

The ebuild uses EAPI 8, `go-module.eclass` and `ego`, installs the three
binaries with `dobin`, and runs `ego test ./...`.

```sh
mkdir -p /var/db/repos/local/lithos
cp packaging/gentoo/* /var/db/repos/local/lithos/
cd /var/db/repos/local/lithos
ebuild lithos-0.2.1.ebuild manifest
emerge --ask =lithos-0.2.1
```

Status: the `Manifest` now carries the BLAKE2B and SHA-512 of the published
`v0.2.1` tag archive, and the size and both hashes match the downloaded
archive. `bash -n` accepts the ebuild. There is no Portage on this host, so the
ebuild was not executed and `emerge` was not run.

## Nix

```sh
nix-build -E 'with import <nixpkgs> {}; callPackage ./packaging/nix {}'
```

`default.nix` uses `buildGoModule`, `vendorHash = null` (Lithos has no
third-party modules), builds the three `subPackages`, runs the test suite and
stamps `main.version=0.2.1`. It takes an optional `src` argument.

The NAR `sha256` in `default.nix` was computed with `nix hash path` over the
extracted `v0.2.1` archive. The `v0.2.0` expression was built from its tag
archive with nixpkgs `nixos-25.11` (Go 1.25.10) using a local store; the `v0.2.1`
rebuild did not finish on this host because that store lives on `/tmp` and ran
out of space. The archive was supplied through `fetchTarball` with the same
`sha256` as the recipe, so the hash was exercised, not bypassed:

```sh
nix-build --store /tmp/opencode/nixstore \
  -I nixpkgs=/tmp/opencode/nixpkgs-nixos-25.11 \
  --option sandbox false --no-out-link \
  -E 'with import <nixpkgs> {}; callPackage ./packaging/nix {
        src = builtins.fetchTarball {
          url = "file:///tmp/opencode/lithos-0.2.1-codeload.tar.gz";
          sha256 = "1y4fp1189554ff8qkny1z88dcam3g6hs0gqba421qz1q73mj1sh0";
        };
      }'
```

The `v0.2.0` build printed `0.2.0` (`lithosd -version` printed `lithosd
0.2.0`). On this workstation the system Nix store is root-owned and
`nix-daemon` is inactive, so a normal `nix-build` fails with a permission error
on `/nix/var/nix/db/big-lock`; the local `--store` above is the only way to
build. It has no room left for the `v0.2.1` build, so only the hash was checked
for this release.

## Not done

- No AUR package and no submission to any distribution.
- Debian: no source package (`.dsc`) or signing; only the binary package was
  built.
- Fedora/openSUSE: no mock/osc build and no GPG signature.
- Gentoo: no Portage run and no `pkgcheck`.
- Nix: no Hydra/CI build.
