{ autoPatchelfHook
, fetchurl
, fontconfig
, lib
, libGL
, libgcc
, libxkbcommon
, stdenv
, vulkan-loader
, wayland
, xorg
}:

# Deadbolt (Anomaly): decentralized password manager, CLI + daemon + desktop app.
# Alpha, dev channel only (no stable releases yet). Pinned prebuilt binaries
# from Anomaly's release service; bump version + hash from
#   https://anoma.ly/release/deadbolt/cli/dev.json  (release.targets."linux-x64")
# `deadbolt update` can't replace a store path: update here instead.
stdenv.mkDerivation rec {
  pname = "deadbolt";
  version = "0.0.0-dev-283";

  src = fetchurl {
    url = "https://anoma.ly/release/deadbolt/files/678043864f1626c764b0ccf7a0e9ce2a3cd8228359256771daccf7000cabefe1/deadbolt-${version}-linux-x64.tar.gz";
    sha256 = "678043864f1626c764b0ccf7a0e9ce2a3cd8228359256771daccf7000cabefe1";
  };
  sourceRoot = ".";

  nativeBuildInputs = [ autoPatchelfHook ];
  buildInputs = [ libgcc ];
  # deadbolt-ui opens its windowing/GPU libraries at runtime (dlopen).
  runtimeDependencies = [
    fontconfig
    libGL
    libxkbcommon
    vulkan-loader
    wayland
    xorg.libX11
    xorg.libXcursor
    xorg.libXi
    xorg.libXrandr
  ];

  dontBuild = true;
  installPhase = ''
    runHook preInstall
    install -Dm0755 deadbolt $out/bin/deadbolt
    install -Dm0755 deadbolt-ui $out/bin/deadbolt-ui
    runHook postInstall
  '';

  meta = {
    description = "Decentralized password manager (Anomaly), alpha dev build";
    homepage = "https://github.com/anomalyco/deadbolt";
    license = lib.licenses.mit;
    platforms = [ "x86_64-linux" ];
    mainProgram = "deadbolt";
  };
}
