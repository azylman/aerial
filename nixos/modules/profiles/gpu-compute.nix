{ config, lib, pkgs, ... }:
{
  nixpkgs.config.allowUnfree = true;
  hardware.graphics.enable = true;
  services.xserver.videoDrivers = [ "nvidia" ];
  hardware.nvidia = {
    modesetting.enable = true;
    open = false;
    nvidiaSettings = false;
    package = config.boot.kernelPackages.nvidiaPackages.stable;
  };
  hardware.nvidia-container-toolkit.enable = true;

  virtualisation.docker = {
    enable = true;
    enableOnBoot = true;
    autoPrune.enable = true;
    logDriver = "json-file";
    daemon.settings = {
      "registry-mirrors" = [ "https://mirror.gcr.io" ];
      "log-opts" = {
        "max-size" = "10m";
        "max-file" = "3";
      };
      runtimes.nvidia = {
        path = "${pkgs.nvidia-container-toolkit.tools}/bin/nvidia-container-runtime.cdi";
      };
    };
  };

  systemd.services.docker.path = with pkgs; [
    cifs-utils
    iptables
    nftables
    nvidia-container-toolkit.tools
  ];

  systemd.services.k3s.path = with pkgs; [
    nvidia-container-toolkit.tools
    runc
  ];

  # k3s auto-detects nvidia-container-runtime on its PATH and writes the
  # containerd "nvidia" runtime itself. NixOS only supports CDI mode, so the
  # runtime must be told to use it (the runtime fails in its default auto mode).
  environment.etc."nvidia-container-runtime/config.toml".text = ''
    [nvidia-container-runtime]
    mode = "cdi"
    runtimes = ["docker-runc", "runc", "crun"]
  '';

  aerial.node.extraGroups = [ "docker" "video" "render" ];

  aerial.k3s = {
    enable = lib.mkDefault true;
    embeddedRegistry = lib.mkDefault true;
    nodeLabels = [
      "compute-tier=performance"
      "accelerator=nvidia-gpu"
    ];
  };
}
