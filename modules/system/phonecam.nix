{ config, pkgs, ... }:

# phonecam: the iPhone as a webcam ("iPhone Cam", /dev/video11). When an app opens the camera, the phone gets a
# notification; tapping it opens the iPhone Cam web app, which streams the phone's camera here over WebRTC.
#
# On the phone, once per machine: open https://<host>.<tailnet>.ts.net:8480 in Safari (Tailscale on), Share > Add to
# Home Screen, open it from the Home Screen and tap "Enable notifications". Only this machine's owner's tailnet login
# may use it.
let
  phonecam = pkgs.callPackage ../../packages/phonecam.nix { tailscale = config.services.tailscale.package; };
  ts = "${config.services.tailscale.package}/bin/tailscale";
  device = "/dev/video11";
  httpsPort = "8480"; # the web app, on the tailnet (Tailscale Serve's HTTPS: the phone needs a real certificate)
  localPort = "18480"; # where phonecam serves it, on localhost only
  udpPort = "8481"; # WebRTC media, on tailscale0 only (a trusted interface in the firewall)
in
{
  boot.extraModulePackages = [ config.boot.kernelPackages.v4l2loopback ];
  boot.kernelModules = [ "v4l2loopback" ];

  # The iPhone Cam v4l2loopback device. Added at runtime rather than through the module's options, so it appears on a
  # switch without reloading the module (which would cut any other loopback camera, like evo15's Clean Cam).
  # exclusive_caps=1 so Chromium/Electron apps list it.
  systemd.services.phonecam-device = {
    description = "iPhone Cam v4l2loopback device (${device})";
    after = [ "systemd-modules-load.service" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
    };
    script = ''
      if [ ! -e /dev/v4l2loopback ]; then
        # /lib/modules is the booted system's: a module added by a switch is only there after a reboot, so load it from
        # the current system (same kernel) when the plain modprobe can't find it.
        ${pkgs.kmod}/bin/modprobe v4l2loopback 2>/dev/null \
          || ${pkgs.kmod}/bin/modprobe -d /run/current-system/kernel-modules v4l2loopback
      fi
      [ -e ${device} ] || ${config.boot.kernelPackages.v4l2loopback.bin}/bin/v4l2loopback-ctl add -n "iPhone Cam" -x 1 ${device}
    '';
  };

  # The web app on the tailnet; re-applied at every boot, as cliproxyapi-tailnet does.
  systemd.services.phonecam-tailnet = {
    description = "iPhone Cam web app on the tailnet (Tailscale Serve)";
    after = [ "tailscaled.service" ];
    wants = [ "tailscaled.service" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStartPre = "-${ts} serve --https=${httpsPort} off";
      ExecStart = "${ts} serve --bg --https=${httpsPort} http://127.0.0.1:${localPort}";
      ExecStop = "${ts} serve --https=${httpsPort} off";
      # tailscaled may not be logged in yet right after boot.
      Restart = "on-failure";
      RestartSec = 5;
    };
  };

  # The daemon runs as jbellavista (it needs no more than the video group), like clean-cam.
  systemd.user.services.phonecam = {
    description = "iPhone Cam: the iPhone as a webcam";
    wantedBy = [ "default.target" ];
    unitConfig.ConditionUser = "jbellavista";
    restartTriggers = [ phonecam ];
    serviceConfig = {
      ExecStart = "${phonecam}/bin/phonecam -device ${device} -listen 127.0.0.1:${localPort} -https-port ${httpsPort} -udp-port ${udpPort}";
      StateDirectory = "phonecam";
      Restart = "always";
      RestartSec = 3;
    };
  };

  environment.systemPackages = [ phonecam ]; # phonecam-fakephone, for testing without the phone
}
