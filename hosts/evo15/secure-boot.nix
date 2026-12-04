{ lib, pkgs, ... }:

# Secure Boot (lanzaboote, as on desktop) + TPM2 unlock of the LUKS disk, so evo15 reboots unattended at the office.
# Secure Boot is what makes the TPM unlock safe: the TPM key is bound to PCR 7 (the Secure Boot state and keys), so it
# only releases the disk to a boot signed with this machine's keys; turn Secure Boot off or boot anything else and it's
# back to the passphrase. Signing keys live in /var/lib/sbctl (machine-local, never in Git). Setup steps: README,
# "EVO15 Secure Boot + TPM unlock".
{
  boot = {
    loader.systemd-boot.enable = lib.mkForce false;
    lanzaboote = {
      enable = true;
      pkiBundle = "/var/lib/sbctl";
    };

    # The (systemd) initrd reads tpm2-device= from crypttab. Without an enrolled TPM key it asks for the passphrase as
    # before.
    initrd.luks.devices.crypted.crypttabExtraOpts = [ "tpm2-device=auto" ];
  };

  environment.systemPackages = [ pkgs.sbctl ];
}
