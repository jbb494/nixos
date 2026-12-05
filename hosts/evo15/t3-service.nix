{ pkgs, ... }:

# T3 Code keeps serving after a reboot with nobody logged in (evo15 stays at the office): the server runs as a user
# service instead of inside the desktop app, and lingering starts jbellavista's user services at boot.
#
# - t3code: `t3 serve` on 127.0.0.1:3773 with the default data directory (~/.t3), so threads and paired browsers stay.
#   It runs this flake's t3code (with the carried patches), not the "pinned runtime" `t3 service install` would copy
#   into ~/.t3. The unit settings follow `t3 service install`'s. Only one server can own ~/.t3 at a time (T3 holds
#   userdata/server-owner.sqlite), so a desktop app opened alongside can't write the same database.
#   Reached at https://evo15.tail7fff6e.ts.net (Tailscale Serve, kept by tailscaled) and via the tunnel below.
# - t3-tunnel-desktop-1: forwards desktop-1's 127.0.0.1:3773 to this server over SSH (it used to be started by hand
#   with systemd-run and was gone after every reboot). Retries while desktop-1 is off.
let
  user = "jbellavista";
in
{
  users.users.${user}.linger = true;

  home-manager.users.${user} = {
    systemd.user.services.t3code = {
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

    systemd.user.services.t3-tunnel-desktop-1 = {
      Unit = {
        Description = "Forward desktop-1's 127.0.0.1:3773 to T3 Code on evo15";
        After = [ "t3code.service" ];
        # Keep retrying however long desktop-1 is off.
        StartLimitIntervalSec = 0;
      };
      Service = {
        ExecStart = builtins.concatStringsSep " " [
          "${pkgs.openssh}/bin/ssh -N"
          "-o BatchMode=yes -o IdentitiesOnly=yes -i %h/.ssh/id_ed25519_personal"
          "-o ExitOnForwardFailure=yes -o ServerAliveInterval=30 -o ServerAliveCountMax=3"
          "-R 127.0.0.1:3773:127.0.0.1:3773 jbellavista@desktop-1"
        ];
        Restart = "always";
        RestartSec = 10;
      };
      Install.WantedBy = [ "default.target" ];
    };
  };
}
