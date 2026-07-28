let
  version = "0.2.0";
in
{ lib
, buildGoModule
, src ? fetchTarball {
    url = "https://github.com/Sifr-Dev/Lithos/archive/refs/tags/v${version}.tar.gz";
    sha256 = "0yp8a905zm575da74d6yg872hfb6ys4gkxvszyy0j490518xi0il";
  }
}:

buildGoModule rec {
  pname = "lithos";
  inherit version src;

  # Lithos has no third-party Go modules, so there is nothing to vendor.
  vendorHash = null;

  subPackages = [
    "cmd/lithosd"
    "cmd/lithos"
    "cmd/lithos-bench"
  ];

  ldflags = [
    "-s"
    "-w"
    "-X"
    "main.version=${version}"
  ];

  doCheck = true;

  meta = {
    description = "Document database with a BSON codec, a WAL and a MongoDB OP_MSG subset";
    homepage = "https://github.com/Sifr-Dev/Lithos";
    license = lib.licenses.mit;
    mainProgram = "lithos";
    platforms = lib.platforms.linux ++ lib.platforms.darwin;
  };
}
