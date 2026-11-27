FROM debian:bookworm

RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y \
    live-build \
    debootstrap \
    xorriso \
    squashfs-tools \
    syslinux-utils \
    isolinux \
    grub-efi-amd64-bin \
    grub-pc-bin \
    golang-go \
    ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
