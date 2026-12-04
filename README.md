# NixOS EVO15

Declarative NixOS configuration for the Slimbook EVO15-AI9-STP laptop.

## Prepare Installer USB

From the current Linux system:

1. Download the graphical NixOS installer ISO from `https://channels.nixos.org/nixos-25.11/latest-nixos-graphical-x86_64-linux.iso`.
2. Identify the USB disk with `lsblk`; use the whole disk path, for example `/dev/sdX`, not a partition like `/dev/sdX1`.
3. Unmount any mounted USB partitions.
4. Write the ISO to the USB disk.
5. Reboot and select the USB device from the firmware boot menu.

Example write command:

```sh
sudo dd if=nixos-graphical.iso of=/dev/sdX bs=4M status=progress conv=fsync
sync
```

This wipes the selected USB disk.

## Installer Flow

Boot the graphical NixOS installer USB, connect networking, then run:

```sh
loadkeys es
nmtui
sudo nix --experimental-features "nix-command flakes" run github:jbb494/nixos#install-evo15
```

The installer command is intentionally guarded. It refuses to continue unless the target disk looks like the EVO15 SSD and you confirm the destructive install prompt. By default it installs `evo15-bootstrap`, a bootstrap configuration that avoids building the full desktop/home-manager closure inside the RAM-backed installer.

During install:

- `disko`/`cryptsetup` asks interactively for the disk encryption passphrase.
- The installer asks interactively for the `jbellavista` login/sudo password after NixOS is installed under `/mnt`.
- Passwords are not stored in this repository.

After rebooting into the bootstrap system, unlock LUKS, log in, connect networking if needed, then switch to the full desktop configuration:

```sh
sudo nixos-rebuild switch --flake github:jbb494/nixos#evo15
```

If you intentionally want to install the full configuration directly from the installer, override the target configuration:

```sh
sudo env NIXOS_FLAKE_REF=github:jbb494/nixos#evo15 nix --experimental-features "nix-command flakes" run github:jbb494/nixos#install-evo15
```

## Post-Install Checklist

- Reboot into the installed system and unlock LUKS with the passphrase chosen during install.
- Log in as `jbellavista` with the password chosen during install.
- SSH authorized keys are intentionally not stored in this repository. If you want SSH access after install, add a key from a trusted client with `ssh-copy-id -i ~/.ssh/id_ed25519_<host>.pub jbellavista@<new-host-ip>`.
- If creating a host-specific SSH key, use `ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519_<host> -C "jbellavista@<host>"`, then copy only the public key with `ssh-copy-id`.
- If using private GitHub identities, keep repository remotes and dependency URLs on normal `github.com` URLs. Home Manager configures `~/personal` repositories to rewrite `github.com` to the personal SSH alias locally, so public repos do not need machine-specific hostnames in `package.json` or `.git/config`.
- For other private GitHub identities, keep the Git rewrite in a private local include outside this repository. Example shape:

  ```ini
  [url "git@github.com-private:"]
    insteadOf = git@github.com:

  [url "ssh://git@github.com-private/"]
    insteadOf = ssh://git@github.com/

  [url "git+ssh://git@github.com-private/"]
    insteadOf = git+ssh://git@github.com/
  ```

  With this setup, raw remotes stay portable, for example `git@github.com:org/repo.git`, while Git displays and accesses them through the local alias. Check raw vs rewritten with `git config --get remote.origin.url` and `git remote get-url origin`.
- Verify the personal GitHub SSH alias: `ssh -T github.com-personal`.
- Verify personal Git identity selection in `~/personal` repositories: `git config --show-origin user.email`.
- Add any non-personal Git/SSH identities locally after install; keep those out of this public repository.
- Run `sudo nixos-rebuild switch --flake github:jbb494/nixos#evo15` if you are still on the EVO15 bootstrap configuration.
- Run `hyprctl devices` and update the Ergodox per-device match if the device name differs.

## Disk Layout

- `/boot`: 1 GiB EFI system partition.
- `/`: LUKS2 encrypted Btrfs root.
- Btrfs subvolumes for `/`, `/home`, `/nix`, and `/var/log`.
- No disk swap; `zramSwap` is enabled instead.

## Keyboard Policy

- Console and LUKS prompt: plain `es` keymap for safety.
- Laptop GUI default: `es(cat)` with `us` as secondary layout.
- Ergodox GUI devices: `ergodox-dvorak` with `us` as secondary layout.
- Ergodox Oryx firmware layout: [Default minimalist Starcraft II](https://configure.zsa.io/ergodox-ez/layouts/7mKlb/latest/0) ([debounce settings](https://configure.zsa.io/ergodox-ez/layouts/7mKlb/latest/config/debounce)).
- The flashable firmware and locally maintained QMK keymap source are in [`firmware/ergodox-ez/default-minimalist-starcraft-ii`](firmware/ergodox-ez/default-minimalist-starcraft-ii).
- Hyprland layout switch fallback: `Super+F12`.

The first boot should verify actual Hyprland device names with:

```sh
hyprctl devices
```

## Summon popups

The Home Manager configuration provides a generic popup broker through `programs.summon`. Registered terminal tools are prepared on the hidden `special:summon` workspace and exposed through:

```sh
summonctl status
summonctl open <id>
summonctl close <id>
```

Closing a preloaded popup terminates that command and prepares a clean replacement in the background. Popup processes run in independent transient systemd scopes, so commands handed off by a popup survive broker restarts. The broker owns only windows whose configured class and spawned process both match; it never injects commands into unrelated terminals. Per-popup logs live under `$XDG_RUNTIME_DIR/summon`.

Flake inputs can contribute registrations by exporting a Home Manager module as `summonModules.default`. Those modules are discovered generically, so application names, commands, and desktop metadata remain owned by their source repositories. The broker backend and `summonctl` protocol can evolve without changing those registrations.

## Optional Desktop Secure Boot

This procedure applies only to `nixosConfigurations.desktop`. For the EVO15 see
"EVO15 Secure Boot + TPM unlock" below. Lanzaboote-signed desktop
generations boot whether firmware Secure Boot is enabled or disabled.

Keep Secure Boot disabled until a signed desktop generation has been installed
and verified. Signing keys are machine-local state under `/var/lib/sbctl`; never
commit them to this repository.

One-time setup on the desktop:

1. Create the signing keys while Secure Boot is still disabled:

   ```sh
   nix shell nixpkgs#sbctl -c sh -c 'sudo env PATH="$PATH" sbctl create-keys'
   ```

2. Install and verify a signed desktop generation:

   ```sh
   sudo nixos-rebuild switch --flake .#desktop
   sudo sbctl verify
   ```

   The bootloader and files under `/boot/EFI/Linux/` must be signed. It is
   expected that legacy `/boot/EFI/nixos/kernel-*.efi` files are unsigned; do
   not sign them manually.

3. Reboot-test NixOS once while Secure Boot is still disabled.

4. Back up `/var/lib/sbctl` to encrypted offline storage. The backup contains
   private signing keys and must not be stored unencrypted or committed to Git.

5. If Windows is installed, run `manage-bde -status C:` there before changing
   firmware keys. Save its recovery key and suspend protection first if
   BitLocker or device encryption is enabled.

6. On the MSI MAG B850 TOMAHAWK MAX WIFI, use these firmware settings:

   - Secure Boot: **Disabled**
   - Secure Boot Mode: **Custom**
   - Secure Boot Preset: **Maximum Security**
   - Factory Key Provision: **Disabled**
   - Key Management: **Reset to Setup Mode**

   Do not select **Restore Factory Keys** or **Enroll EFI Image**. Save, leave
   Secure Boot disabled, and boot NixOS again. `sbctl` reports firmware quirk
   `FQ0001` for MSI desktop boards even after selecting Maximum Security.

7. Confirm Setup Mode and enroll both the local and Microsoft keys. Microsoft
   keys are required for Windows and may also be needed by device option ROMs:

   ```sh
   sudo sbctl status
   sudo sbctl enroll-keys --microsoft
   sudo sbctl status
   ```

8. Reboot into firmware, keep Custom mode, Maximum Security, and Factory Key
   Provision disabled, then enable Secure Boot. After booting NixOS, verify:

   ```sh
   bootctl status
   sudo sbctl status
   ```

If a firmware reset or update removes the enrolled local keys, disable Secure
Boot and restore/re-enroll the backed-up keys. Do not generate replacement keys
unless intentionally rotating them.

## EVO15 Secure Boot + TPM unlock

evo15 lives at the office and is used remotely, so it must reboot without anyone typing the LUKS passphrase
(`hosts/evo15/secure-boot.nix`, and `hosts/evo15/remote-resilience.nix` for the watchdogs that reboot it). The TPM
holds a key for the disk bound to PCR 7: it only unlocks a boot signed with this machine's Secure Boot keys. With Secure
Boot off, or after the firmware's key databases change, it asks for the passphrase again. The passphrase slot stays as
the fallback.

One-time setup, with the laptop in front of you:

1. Create the signing keys **before** the first switch with lanzaboote (the switch fails without them):

   ```sh
   nix shell nixpkgs#sbctl -c sh -c 'sudo env PATH="$PATH" sbctl create-keys'
   ```

2. Switch and verify the signed generation:

   ```sh
   sudo nixos-rebuild switch --flake ~/personal/nixos#evo15 --override-input rollnroll-devtools ~/rollnroll/devtools
   sudo sbctl verify
   ```

   Legacy `/boot/EFI/nixos/kernel-*.efi` files show as unsigned; that's expected.

3. Reboot once with Secure Boot still disabled (it asks for the passphrase as before).

4. Back up `/var/lib/sbctl` to encrypted offline storage (private signing keys: never into Git).

5. In the firmware (F2 at boot), Security → Secure Boot: erase the keys / reset to **Setup Mode**, keep Secure Boot
   disabled, save, and boot NixOS. Then:

   ```sh
   sudo sbctl status                    # Setup Mode: Enabled
   sudo sbctl enroll-keys --microsoft   # Microsoft keys too: device option ROMs may need them
   ```

6. Firmware again: enable Secure Boot. Boot NixOS and check `bootctl status` (Secure Boot: enabled (user)).

7. Enroll the TPM, bound to PCR 7 (asks for the passphrase):

   ```sh
   sudo systemd-cryptenroll --tpm2-device=auto --tpm2-pcrs=7 /dev/disk/by-partlabel/disk-main-luks
   ```

8. Reboot: it should reach the login screen without a passphrase.

If it asks for the passphrase again later (firmware update, Secure Boot keys changed), type it and re-enroll:
`sudo systemd-cryptenroll --wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs=7 /dev/disk/by-partlabel/disk-main-luks`.

## Non-Destructive Checks

From a machine with Nix installed:

```sh
nix flake show
nix build .#checks.x86_64-linux.xkb-ergodox
nix build .#packages.x86_64-linux.install-evo15
nix build .#nixosConfigurations.evo15-bootstrap.config.system.build.toplevel --dry-run
nix build .#nixosConfigurations.evo15.config.system.build.toplevel --dry-run
```
