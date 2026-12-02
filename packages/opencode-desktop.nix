{ lib
, appimageTools
, fetchurl
}:

let
  pname = "opencode-desktop";
  # Official AppImage, kept on the same release as opencode2 (the CLI).
  # nixpkgs' opencode-desktop lags behind (2.2.6 at the time of writing).
  version = "2.4.3";

  src = fetchurl {
    url = "https://github.com/anomalyco/opencode/releases/download/v${version}/opencode-desktop-linux-x86_64.AppImage";
    hash = "sha256-OaeGnb/GUBWV8FlA2pak16UxL9MtUuQzd5+UTpqZ0Fk=";
  };

  contents = appimageTools.extractType2 { inherit pname version src; };
in
appimageTools.wrapType2 {
  inherit pname version src;

  extraInstallCommands = ''
    for f in ${contents}/*.desktop; do
      install -Dm644 "$f" "$out/share/applications/${pname}.desktop"
      substituteInPlace "$out/share/applications/${pname}.desktop" \
        --replace-quiet 'Exec=AppRun' 'Exec=${pname}'
      sed -i -E 's|^Exec=[^ ]*|Exec=${pname}|' "$out/share/applications/${pname}.desktop"
      break
    done
    if [ -d ${contents}/usr/share/icons ]; then
      cp -r ${contents}/usr/share/icons $out/share/
    fi
  '';

  meta = {
    description = "OpenCode desktop app";
    homepage = "https://opencode.ai/desktop";
    license = lib.licenses.mit;
    mainProgram = pname;
    platforms = [ "x86_64-linux" ];
    sourceProvenance = [ lib.sourceTypes.binaryNativeCode ];
  };
}
