{ config, lib, pkgs, ... }:
let
  cfg = config.aerial.k3s;
in
{
  options.aerial.k3s = {
    enable = lib.mkEnableOption "Aerial k3s configuration";
    role = lib.mkOption {
      type = lib.types.enum [ "server" "agent" ];
      default = "agent";
      description = "K3s node role (server or agent)";
    };
    serverAddr = lib.mkOption {
      type = lib.types.str;
      default = "https://k3s-server.lan:6443";
      description = "Address of the k3s server";
    };
    tokenFile = lib.mkOption {
      type = lib.types.path;
      default = "/etc/rancher/k3s/cluster-token";
      description = "Path to the k3s cluster join token file";
    };
    embeddedRegistry = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Enable Spegel embedded P2P OCI registry mirror (server only)";
    };
    dockerHubMirrors = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ "https://mirror.gcr.io" ];
      description = "Upstream registry mirror endpoints for docker.io in /etc/rancher/k3s/registries.yaml";
    };
    nodeLabels = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Node labels in key=value format";
    };
    nodeTaints = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Node taints in key=value:effect format";
    };
    extraFlags = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Additional CLI flags to pass to k3s";
    };
    cpuWeight = lib.mkOption {
      type = lib.types.ints.between 1 10000;
      default = 1000;
      description = "systemd CPUWeight for k3s.slice (1-10000)";
    };
    ioWeight = lib.mkOption {
      type = lib.types.ints.between 1 10000;
      default = 1000;
      description = "systemd IOWeight for k3s.slice (1-10000)";
    };
  };

  config = lib.mkIf cfg.enable {
    systemd.slices.k3s.sliceConfig = {
      CPUWeight = cfg.cpuWeight;
      IOWeight = cfg.ioWeight;
    };

    systemd.services.k3s.serviceConfig.Slice = "k3s.slice";
    environment.etc."rancher/k3s/registries.yaml" = lib.mkIf (cfg.dockerHubMirrors != [ ] || cfg.embeddedRegistry) {
      text =
        if cfg.dockerHubMirrors == [ ] then ''
          mirrors:
            docker.io:
        '' else ''
          mirrors:
            docker.io:
              endpoint:
          ${lib.concatMapStrings (m: "      - \"${m}\"\n") cfg.dockerHubMirrors}
        '';
    };

    services.k3s = {
      enable = true;
      role = cfg.role;
      serverAddr = if cfg.role == "agent" then cfg.serverAddr else "";
      tokenFile = cfg.tokenFile;
      extraFlags = lib.concatStringsSep " " (
        (lib.optional (cfg.role == "server") "--disable=traefik")
        ++ (lib.optional (cfg.role == "server" && cfg.embeddedRegistry) "--embedded-registry")
        ++ (map (l: "--node-label ${l}") cfg.nodeLabels)
        ++ (map (t: "--node-taint ${t}") cfg.nodeTaints)
        ++ cfg.extraFlags
      );
    };
  };
}
