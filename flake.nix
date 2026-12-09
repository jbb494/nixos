{
  description = "Declarative NixOS config for the Slimbook EVO15";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    nixpkgs-master.url = "github:NixOS/nixpkgs/master";
    # Last nixpkgs revision that still packaged ags v2 / astal (the bar uses the ags v2 API).
    nixpkgs-ags.url = "github:NixOS/nixpkgs/7fd4004d0511991fff3a0524856a9be09e28c5f0";

    disko = {
      url = "github:nix-community/disko/latest";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    home-manager = {
      url = "github:nix-community/home-manager/master";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    lanzaboote = {
      url = "github:nix-community/lanzaboote";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    eve-protocol-observatory = {
      url = "path:./stubs/eve-protocol-observatory";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    nvim-config = {
      url = "github:jbb494/nvim";
      flake = false;
    };

    rollnroll-devtools.url = "path:./stubs/rollnroll-devtools";

    # Claude Desktop: Anthropic's official Linux build (their signed apt repo), packaged and kept current by this flake.
    claude-desktop = {
      url = "github:danielbodart/claude-desktop";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Hex: Anomaly's local voice dictation (+ Annotate, hex CLI/MCP). Follows our
    # nixpkgs so it links the same glibc as the system's Vulkan drivers.
    hex = {
      url = "github:anomalyco/hex";
      inputs.nixpkgs.follows = "nixpkgs";
      inputs.home-manager.follows = "home-manager";
    };

    # npm metadata for one opencode v2 release; packages/opencode2.nix reads
    # version + integrity from it. Pinned to a version, not /latest: that
    # document changes with every release and the locked hash then fails
    # evaluation. To upgrade: bump the version here, `nix flake update
    # opencode2-npm`. Newest: `npm view @opencode/cli-linux-x64 version`.
    opencode2-npm = {
      url = "file+https://registry.npmjs.org/@opencode/cli-linux-x64/2.4.3";
      flake = false;
    };
  };

  outputs = inputs@{ self, nixpkgs, disko, home-manager, ... }:
    let
      system = "x86_64-linux";
      pkgs = import nixpkgs {
        inherit system;
        config.allowUnfree = true;
      };
      masterPkgs = import inputs.nixpkgs-master {
        inherit system;
        config.allowUnfree = true;
      };
      agsPkgs = inputs.nixpkgs-ags.legacyPackages.${system};
      xkeyboardConfigErgodox = pkgs.callPackage ./packages/xkeyboard-config-ergodox.nix { };
      eveAvailable = inputs.eve-protocol-observatory.available or false;
      eveRuntimePackages = if eveAvailable then inputs.eve-protocol-observatory.ags.packages.${system} else [ ];
      eveShellModule = if eveAvailable then inputs.eve-protocol-observatory.ags.shellModule.${system} else null;
    in
    {
      nixosConfigurations.evo15 = nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = {
          inherit inputs self masterPkgs xkeyboardConfigErgodox;
        };
        modules = [
          disko.nixosModules.disko
          home-manager.nixosModules.home-manager
          inputs.lanzaboote.nixosModules.lanzaboote
          ./hosts/evo15/configuration.nix
        ];
      };

      nixosConfigurations.evo15-bootstrap = nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = {
          inherit inputs self masterPkgs xkeyboardConfigErgodox;
        };
        modules = [
          disko.nixosModules.disko
          ./hosts/evo15/configuration-bootstrap.nix
        ];
      };

      nixosConfigurations.desktop = nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = {
          inherit inputs self masterPkgs xkeyboardConfigErgodox;
        };
        modules = [
          disko.nixosModules.disko
          home-manager.nixosModules.home-manager
          inputs.lanzaboote.nixosModules.lanzaboote
          ./hosts/desktop/configuration.nix
        ];
      };

      nixosConfigurations.desktop-bootstrap = nixpkgs.lib.nixosSystem {
        inherit system;
        specialArgs = {
          inherit inputs self masterPkgs xkeyboardConfigErgodox;
        };
        modules = [
          disko.nixosModules.disko
          ./hosts/desktop/configuration-bootstrap.nix
        ];
      };

      packages.${system} = {
        inherit xkeyboardConfigErgodox;
        summon = pkgs.callPackage ./packages/summon.nix { };
        jbellavista-shell = pkgs.callPackage ./packages/jbellavista-shell.nix {
          rollnrollShellModule = inputs.rollnroll-devtools.shellModules.ags.rollnroll or null;
          inherit eveRuntimePackages eveShellModule;
          inherit (agsPkgs) ags astal networkmanager;
        };
        opencode2 = pkgs.callPackage ./packages/opencode2.nix { npmMeta = inputs.opencode2-npm; };
        opencode-desktop = pkgs.callPackage ./packages/opencode-desktop.nix { };
        raddebugger = pkgs.callPackage ./packages/raddebugger.nix { };
        deadbolt = pkgs.callPackage ./packages/deadbolt.nix { };
        clean-cam = pkgs.callPackage ./packages/clean-cam.nix { };
        install-evo15 = pkgs.callPackage ./apps/install-evo15.nix {
          diskoPackage = disko.packages.${system}.disko;
          nixosInstallTools = pkgs.nixos-install-tools;
        };
        install-desktop = pkgs.callPackage ./apps/install-desktop.nix {
          diskoPackage = disko.packages.${system}.disko;
          nixosInstallTools = pkgs.nixos-install-tools;
        };
      };

      apps.${system} = {
        jbellavista-shell = {
          type = "app";
          program = "${self.packages.${system}.jbellavista-shell}/bin/jbellavista-shell";
          meta.description = "Experimental AGS shell replacement for Hyprpanel";
        };

        install-evo15 = {
          type = "app";
          program = "${self.packages.${system}.install-evo15}/bin/install-evo15";
          meta.description = "Guarded destructive installer for the Slimbook EVO15";
        };

        install-desktop = {
          type = "app";
          program = "${self.packages.${system}.install-desktop}/bin/install-desktop";
          meta.description = "Guarded destructive installer for the desktop";
        };
      };

      checks.${system}.xkb-ergodox = pkgs.callPackage ./packages/check-xkb-ergodox.nix {
        inherit xkeyboardConfigErgodox;
      };

      formatter.${system} = pkgs.nixpkgs-fmt;
    };
}
