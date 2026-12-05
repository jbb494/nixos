{ config, lib, pkgs, ... }:

# evo15 stays at the office and is used remotely over Tailscale. This module makes it recover on its own from what
# would otherwise need someone at the power button: a frozen kernel, a wedged network, and load heavy enough to
# starve SSH. Unattended reboots only help once the LUKS disk unlocks without a passphrase (TPM, see
# secure-boot.nix); until then the network watchdog stops short of rebooting.
let
  luksDevice = config.boot.initrd.luks.devices.crypted.device;

  # Every 2 min: does the internet answer, and is Tailscale up? "The internet answers" means an HTTPS response from
  # any one of three companies (Cloudflare by IP, so no DNS needed; Google; Tailscale's control server): one of them
  # being down never counts as a failure. HTTPS, not ping: on 2026-12-05 the wifi lost most traffic for 4.5 h while
  # pings still got through.
  #
  # On consecutive failures, cheapest fix first:
  #   3 (~6 min):   reconnect the network (NetworkManager off/on: what fixed the 2026-12-05 outage by hand)
  #   5 (~10 min):  restart NetworkManager and tailscaled, reload the wifi driver (mt7921e)
  #   15 (~30 min): reboot, only if the TPM can unlock the disk (so it never strands at the passphrase prompt), and
  #                 again every ~35 min while it stays down: harmless during an office outage, each boot comes back.
  # Without the TPM, steps 1-2 repeat every 30 min instead.
  netWatchdog = pkgs.writeShellScript "net-watchdog" ''
    set -u
    PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.jq pkgs.cryptsetup pkgs.gnugrep pkgs.kmod pkgs.networkmanager config.services.tailscale.package config.systemd.package ]}
    state=/run/net-watchdog/fails
    mkdir -p /run/net-watchdog

    internet() {
      for url in https://1.1.1.1/cdn-cgi/trace https://www.google.com/generate_204 "https://controlplane.tailscale.com/key?v=1"; do
        curl -s -o /dev/null --max-time 8 "$url" && return 0
      done
      return 1
    }

    tailscale_up() {
      st=$(timeout 15 tailscale status --json 2>/dev/null | jq -r .BackendState)
      case "$st" in
        Running) return 0 ;;
        # Logged out / key expired: no restart or reboot fixes that, so don't count it.
        NeedsLogin|NeedsMachineAuth) echo "net-watchdog: tailscale is $st (needs a login; not counted)"; return 0 ;;
        *) echo "net-watchdog: tailscale state: ''${st:-no answer}"; return 1 ;;
      esac
    }

    if internet && tailscale_up; then
      rm -f "$state"
      exit 0
    fi

    fails=$(( $(cat "$state" 2>/dev/null || echo 0) + 1 ))
    echo "$fails" > "$state"
    echo "net-watchdog: check failed ($fails in a row)"

    case $(( fails % 15 )) in
      3)
        echo "net-watchdog: reconnecting the network (NetworkManager off/on)"
        nmcli networking off; sleep 5; nmcli networking on
        ;;
      5)
        echo "net-watchdog: restarting NetworkManager and tailscaled, reloading the wifi driver"
        systemctl stop NetworkManager.service
        modprobe -r mt7921e && modprobe mt7921e
        systemctl start NetworkManager.service
        systemctl restart tailscaled.service
        ;;
    esac

    if [ "$fails" -ge 15 ]; then
      if ! cryptsetup luksDump ${luksDevice} | grep -q systemd-tpm2; then
        echo "net-watchdog: would reboot, but the disk has no TPM unlock (it would wait for a passphrase); not rebooting"
        exit 0
      fi
      echo "net-watchdog: 30 min without network, rebooting"
      systemctl reboot
    fi
  '';

in
{
  # Hardware watchdog (SP5100 TCO timer): if the kernel or systemd stops responding for 30 s, the chip resets the
  # machine. A reboot that hangs on the way down is forced after 2 min.
  systemd.settings.Manager = {
    RuntimeWatchdogSec = "30s";
    RebootWatchdogSec = "2min";
  };

  boot.kernel.sysctl = {
    # A panic or oops reboots after 10 s instead of leaving the machine frozen.
    "kernel.panic" = 10;
    "kernel.panic_on_oops" = 1;
    # A CPU stuck in the kernel counts as a panic (so: reboot).
    "kernel.softlockup_panic" = 1;
    # All SysRq functions, so `echo b | sudo tee /proc/sysrq-trigger` force-reboots when `systemctl reboot` hangs.
    "kernel.sysrq" = 1;
  };

  # The MediaTek MT7922 wifi (mt7921e) is known to get stuck losing most traffic with power saving on (likely the
  # 2026-12-05 outage): no wifi power save, no PCIe ASPM for it. ASPM takes effect when the driver next loads (reboot,
  # or the watchdog's reload).
  networking.networkmanager.wifi.powersave = false;
  boot.extraModprobeConfig = ''
    options mt7921e disable_aspm=1
  '';

  # Never sleep: a suspended evo15 is offline until someone opens it. logind already ignores the lid, but Hyprland's
  # lid binding (home/jbellavista/hyprland.nix: lock-and-suspend) calls `systemctl suspend` itself; refusing sleep
  # here stops that and anything else (menus, idle timers). Closing the lid still locks the screen.
  systemd.sleep.settings.Sleep = {
    AllowSuspend = "no";
    AllowHibernation = "no";
    AllowHybridSleep = "no";
    AllowSuspendThenHibernate = "no";
  };

  # sshd and tailscaled are the way in: never picked by the OOM killer, first in line for CPU and disk under load.
  systemd.services.sshd.serviceConfig = {
    OOMScoreAdjust = -1000;
    CPUWeight = 1000;
    IOWeight = 1000;
  };
  systemd.services.tailscaled.serviceConfig = {
    OOMScoreAdjust = -1000;
    CPUWeight = 1000;
    IOWeight = 1000;
  };

  # The journal shares the btrfs pool with everything else (/var/log is a subvolume): cap it.
  services.journald.settings.Journal.SystemMaxUse = "1G";

  systemd.services.net-watchdog = {
    description = "Recover lost network/Tailscale (reconnect, restart, then reboot)";
    after = [ "network-online.target" "tailscaled.service" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = netWatchdog;
    };
  };
  systemd.timers.net-watchdog = {
    wantedBy = [ "timers.target" ];
    timerConfig = {
      # Give a fresh boot time to come online before counting failures.
      OnBootSec = "5min";
      OnUnitActiveSec = "2min";
    };
  };
}
