{ config, lib, pkgs, ... }:
let
  cfg = config.aerial.k3s;
  imageGCConf = ''
    apiVersion: kubelet.config.k8s.io/v1beta1
    kind: KubeletConfiguration
    imageGCHighThresholdPercent: ${toString cfg.imageGCHighThresholdPercent}
    imageGCLowThresholdPercent: ${toString cfg.imageGCLowThresholdPercent}
    imageMinimumGCAge: ${cfg.imageMinimumGCAge}
  '' + lib.optionalString (cfg.maxParallelImagePulls > 0) ''
    serializeImagePulls: false
    maxParallelImagePulls: ${toString cfg.maxParallelImagePulls}
  '';
  imageGCFile = pkgs.writeText "50-image-gc.conf" imageGCConf;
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
    imageGCHighThresholdPercent = lib.mkOption {
      type = lib.types.ints.between 1 100;
      default = 70;
      description = "Kubelet imageGCHighThresholdPercent";
    };
    imageGCLowThresholdPercent = lib.mkOption {
      type = lib.types.ints.between 0 99;
      default = 55;
      description = "Kubelet imageGCLowThresholdPercent (must be below the high threshold)";
    };
    imageMinimumGCAge = lib.mkOption {
      type = lib.types.str;
      default = "1h";
      description = "Kubelet imageMinimumGCAge";
    };
    maxParallelImagePulls = lib.mkOption {
      type = lib.types.ints.unsigned;
      default = 0;
      description = "Kubelet maxParallelImagePulls; 0 leaves the kubelet default unset";
    };
    ioWeight = lib.mkOption {
      type = lib.types.ints.between 1 10000;
      default = 1000;
      description = "systemd IOWeight for k3s.slice (1-10000)";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [{
      assertion = cfg.imageGCLowThresholdPercent < cfg.imageGCHighThresholdPercent;
      message = "aerial.k3s.imageGCLowThresholdPercent must be less than imageGCHighThresholdPercent";
    }];

    boot.kernelModules = [ "bfq" ];
    services.udev.extraRules = ''
      ACTION=="add|change", SUBSYSTEM=="block", ENV{DEVTYPE}=="disk", KERNEL=="sd[a-z]*|nvme[0-9]*n[0-9]*", ATTR{queue/scheduler}="bfq"
      ACTION=="add|change", SUBSYSTEM=="block", ENV{DEVTYPE}=="disk", KERNEL=="sd[a-z]*|nvme[0-9]*n[0-9]*", ATTR{queue/rotational}=="0", ATTR{queue/iosched/slice_idle}="0"
    '';

    systemd.tmpfiles.rules = [
      "d /var/lib/aerial 0755 root root -"
      "d /var/lib/aerial/brain-data 0755 1000 1000 -"
      "d /var/lib/aerial/ci-cache 0755 1000 1000 -"
      "d /var/lib/aerial/codex-auth 0755 1000 1000 -"
      "d /var/lib/rancher/k3s/agent/etc/kubelet.conf.d 0755 root root -"
      "L+ /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/50-image-gc.conf - - - - ${imageGCFile}"
    ];

    systemd.slices.k3s.sliceConfig = {
      CPUWeight = cfg.cpuWeight;
      IOWeight = cfg.ioWeight;
    };

    systemd.services.k3s.serviceConfig.Slice = "k3s.slice";
    systemd.services.k3s.restartTriggers = [ imageGCFile ];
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
        (lib.optionals (cfg.role == "server") [
          "--disable=traefik"
          "--disable=servicelb"
          "--disable=helm-controller"
        ])
        ++ (lib.optional (cfg.role == "server" && cfg.embeddedRegistry) "--embedded-registry")
        ++ (map (l: "--node-label ${l}") cfg.nodeLabels)
        ++ (map (t: "--node-taint ${t}") cfg.nodeTaints)
        ++ cfg.extraFlags
      );
    };
  };
}
