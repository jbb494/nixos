{ config, lib, pkgs, ... }:

# evo15 stays at the office and is used remotely over Tailscale. This module makes it recover on its own from what
# would otherwise need someone at the power button: a frozen kernel, a wedged network, and load heavy enough to
# starve SSH. Unattended reboots only help once the LUKS disk unlocks without a passphrase (TPM, see
# secure-boot.nix); until then the network watchdog stops short of rebooting.
let
  luksDevice = config.boot.initrd.luks.devices.crypted.device;

  # Every 2 min: is the internet reachable and Tailscale up? After 10 min of failures, restart the network stack; after
  # 30 min, reboot, and again every ~35 min while it stays down (harmless during an office outage: nothing useful runs
  # offline, and each boot comes back by itself). Only when the TPM can unlock the disk, so a reboot never strands it
  # at the passphrase prompt.
  netWatchdog = pkgs.writeShellScript "net-watchdog" ''
    set -u
    PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.iputils pkgs.jq pkgs.cryptsetup pkgs.gnugrep config.services.tailscale.package config.systemd.package ]}
    state=/run/net-watchdog/fails
    mkdir -p /run/net-watchdog

    ok() {
      { ping -c1 -W3 1.1.1.1 || ping -c1 -W3 8.8.8.8 || ping -c1 -W3 9.9.9.9; } >/dev/null 2>&1 || return 1
      [ "$(tailscale status --json 2>/dev/null | jq -r .BackendState)" = Running ]
    }

    if ok; then
      rm -f "$state"
      exit 0
    fi

    fails=$(( $(cat "$state" 2>/dev/null || echo 0) + 1 ))
    echo "$fails" > "$state"
    echo "net-watchdog: check failed ($fails in a row)"

    if [ "$fails" -eq 5 ]; then
      echo "net-watchdog: restarting NetworkManager and tailscaled"
      systemctl restart NetworkManager.service tailscaled.service
    fi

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
    description = "Recover lost network/Tailscale (restart it, then reboot)";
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
