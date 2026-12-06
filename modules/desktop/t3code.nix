{ lib, pkgs, ... }:

# T3 Code, the native desktop app, as a client of the T3 server on evo15 (a headless user service there, see
# hosts/evo15/t3-service.nix). "T3 evo15" in the launcher opens it (home/jbellavista/home.nix).
#
# The app always starts a server of its own, and it refuses to start while another server owns its data directory
# (on evo15 the background server owns ~/.t3). So `t3code-desktop` runs with its own home, ~/.t3-app, and is paired
# once with evo15's server (`t3 pair` on evo15, then open the app link): T3's documented way, "set a separate
# T3CODE_HOME and pair with the running server". Its own local environment stays empty. The `t3` CLI keeps the
# default ~/.t3 (on evo15: the background server).
{
  # T3 0.1.12 with two upstream PRs carried as source patches until a release has them: an idle Claude thread wakes
  # when its background command finishes (#36029), and a fixed-time task can run a missed slot once (#25930).
  # packages/t3code/default.nix: pinned (nixpkgs 0.1.8 -> 0.1.12); a patch that stops applying fails the build.
  nixpkgs.overlays = [
    (_final: prev: {
      t3code = prev.callPackage ../../packages/t3code { inherit (prev) t3code; };
    })
  ];

  environment.systemPackages = [
    pkgs.t3code
    # Wins over pkgs.t3code's own t3code-desktop.
    (lib.hiPrio (pkgs.writeShellScriptBin "t3code-desktop" ''
      export T3CODE_HOME="$HOME/.t3-app"
      # The app keeps its paired connections' credentials in Electron safeStorage and refuses without encryption
      # ("Desktop secure storage is unavailable"). Electron only picks the keyring by itself on GNOME-like desktops,
      # not Hyprland, so name it.
      exec ${pkgs.t3code}/bin/t3code-desktop --password-store=gnome-libsecret "$@"
    ''))
  ];

  # The keyring behind it: gnome-keyring (Secret Service), unlocked by the login password at the greetd login.
  services.gnome.gnome-keyring.enable = true;
  security.pam.services.greetd.enableGnomeKeyring = true;

  # No telemetry (app, `t3`, servers).
  environment.sessionVariables.T3CODE_TELEMETRY_ENABLED = "false";
  # The app writes its own t3code:// handler (~/.local/share/applications/com.t3tools.T3Code.desktop); without this
  # it points at bare electron, which fails ("Unable to find Electron app") for links and launches.
  environment.sessionVariables.T3CODE_DESKTOP_LAUNCHER_PATH = "/run/current-system/sw/bin/t3code-desktop";
}
