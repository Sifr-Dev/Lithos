%global debug_package %{nil}

Name:           lithos
Version:        0.2.1
Release:        0
Summary:        Document database with a BSON codec, WAL and MongoDB OP_MSG subset
License:        MIT
Group:          Productivity/Databases/Servers
URL:            https://github.com/Sifr-Dev/Lithos
Source0:        %{url}/archive/refs/tags/v%{version}.tar.gz#/%{name}-%{version}.tar.gz

%if 0%{?suse_version}
BuildRequires:  go >= 1.24
%else
BuildRequires:  golang >= 1.24
%endif

%description
Lithos is a single-process document database written in Go. It stores BSON
documents, protects writes with a CRC-checked write-ahead log and checkpoint
snapshots, maintains ordered indexes, explains query plans, runs an
aggregation pipeline, and answers a subset of the MongoDB OP_MSG wire
protocol.

The package installs three binaries: lithosd (the server), lithos (the
command-line client) and lithos-bench (the end-to-end benchmark runner).

Lithos has no authentication and no TLS. Do not expose it to an untrusted
network.

%prep
%autosetup -n Lithos-%{version}

%build
export CGO_ENABLED=0
export GO111MODULE=on
export GOFLAGS=-trimpath
go build -buildvcs=false -ldflags "-s -w -X main.version=%{version}" -o lithosd ./cmd/lithosd
go build -buildvcs=false -ldflags "-s -w -X main.version=%{version}" -o lithos ./cmd/lithos
go build -buildvcs=false -ldflags "-s -w -X main.version=%{version}" -o lithos-bench ./cmd/lithos-bench

%install
install -Dpm0755 lithosd %{buildroot}%{_bindir}/lithosd
install -Dpm0755 lithos %{buildroot}%{_bindir}/lithos
install -Dpm0755 lithos-bench %{buildroot}%{_bindir}/lithos-bench
install -Dpm0644 README.md %{buildroot}%{_docdir}/%{name}/README.md
install -Dpm0644 docs/architecture.md %{buildroot}%{_docdir}/%{name}/architecture.md
install -Dpm0644 docs/limits.md %{buildroot}%{_docdir}/%{name}/limits.md
install -Dpm0644 docs/verification.md %{buildroot}%{_docdir}/%{name}/verification.md

%files
%license LICENSE
%{_bindir}/lithosd
%{_bindir}/lithos
%{_bindir}/lithos-bench
%{_docdir}/%{name}/README.md
%{_docdir}/%{name}/architecture.md
%{_docdir}/%{name}/limits.md
%{_docdir}/%{name}/verification.md

%changelog
* Thu Dec 03 2026 Mohamed Salahy <264395179+mohamedsalahi@users.noreply.github.com> - 0.2.1-0
- Rebuild from the v0.2.1 tag archive.
* Thu Dec 03 2026 Mohamed Salahy <264395179+mohamedsalahi@users.noreply.github.com> - 0.2.0-0
- Initial openSUSE RPM packaging.
- Built from the v0.2.0 tag archive.
