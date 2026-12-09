{ buildGoModule
, ffmpeg-headless
, lib
, makeWrapper
, tailscale
}:

# The iPhone as a webcam: a v4l2loopback device fed over WebRTC by a web app on the phone, which a Web Push
# notification opens when an app here opens the camera. See packages/phonecam/main.go.
buildGoModule {
  pname = "phonecam";
  version = "0.1.0";
  src = lib.fileset.toSource {
    root = ./phonecam;
    fileset = lib.fileset.fileFilter (f: f.hasExt "go" || f.hasExt "mod" || f.hasExt "sum" || f.hasExt "html"
      || f.hasExt "js" || f.hasExt "webmanifest") ./phonecam;
  };
  vendorHash = "sha256-7B2dI2uaaqf+/xMQChdHw8bLVGW40dFpWR0QEuCvdcI=";
  # fakephone: a stand-in phone (ffmpeg's test pattern) for testing without the iPhone.
  subPackages = [ "." "cmd/fakephone" ];

  nativeBuildInputs = [ makeWrapper ];
  postInstall = ''
    wrapProgram $out/bin/phonecam --prefix PATH : ${lib.makeBinPath [ ffmpeg-headless tailscale ]}
    mv $out/bin/fakephone $out/bin/phonecam-fakephone
    wrapProgram $out/bin/phonecam-fakephone --prefix PATH : ${lib.makeBinPath [ ffmpeg-headless ]}
  '';

  meta = {
    description = "Use an iPhone as this machine's webcam (WebRTC + Web Push, over Tailscale)";
    platforms = lib.platforms.linux;
    license = lib.licenses.mit;
    mainProgram = "phonecam";
  };
}
