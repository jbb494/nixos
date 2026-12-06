{ lib, pkgs, ... }:

# T3 Code keeps serving after a reboot with nobody logged in (evo15 stays at the office): the server runs as a user
# service instead of inside the desktop app, and lingering starts jbellavista's user services at boot.
#
# t3code: `t3 serve` on 127.0.0.1:3773 with the default data directory (~/.t3), so threads and paired browsers stay.
# It runs this flake's t3code (with the carried patches), not the "pinned runtime" `t3 service install` would copy into
# ~/.t3. The unit settings follow `t3 service install`'s. Only one server can own ~/.t3 at a time (T3 holds
# userdata/server-owner.sqlite), so a desktop app opened alongside can't write the same database.
#
# The desktop app can't share ~/.t3 with a running server (it refuses to start), so `t3code-desktop` is wrapped to use
# its own home, ~/.t3-app, and connects to this server as a paired environment (T3's documented way: "set a separate
# T3CODE_HOME and pair with the running server"). The `t3` CLI keeps using ~/.t3, i.e. this server.
#
# Open it at https://evo15.tail7fff6e.ts.net (Tailscale Serve, kept by tailscaled across reboots). There is no SSH
# tunnel to other machines' localhost any more: after a reboot of evo15 the far end kept the dead tunnel's port for
# hours, so the link broke.
let
  user = "jbellavista";
in
{
  users.users.${user}.linger = true;

  # Wins over pkgs.t3code's own t3code-desktop (configuration.nix installs both).
  environment.systemPackages = [
    (lib.hiPrio (pkgs.writeShellScriptBin "t3code-desktop" ''
      export T3CODE_HOME="$HOME/.t3-app"
      exec ${pkgs.t3code}/bin/t3code-desktop "$@"
    ''))
  ];

  home-manager.users.${user}.systemd.user.services.t3code = {
    Unit = {
      Description = "T3 Code server (headless, 127.0.0.1:3773)";
      StartLimitIntervalSec = 300;
      StartLimitBurst = 5;
    };
    Service = {
      Type = "simple";
      WorkingDirectory = "%h";
      Environment = [ "T3CODE_TELEMETRY_ENABLED=false" ];
      ExecStart = "${pkgs.t3code}/bin/t3 serve --host 127.0.0.1 --port 3773 --no-browser";
      KillMode = "mixed";
      OOMPolicy = "continue";
      Restart = "always";
      RestartSec = 5;
      CPUWeight = 1000;
      IOWeight = 1000;
      MemoryLow = "1536M";
      OOMScoreAdjust = 100;
      ManagedOOMPreference = "avoid";
    };
    Install.WantedBy = [ "default.target" ];
  };
}
