#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
WORK_DIR="${ROOT_DIR}/installer/work"
OUT_DIR="${ROOT_DIR}/bin"

mkdir -p "$OUT_DIR"

echo "==> Cross-compiling pisod for linux/amd64..."
(
  cd "${ROOT_DIR}/server"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o "${OUT_DIR}/pisod-linux-amd64" ./cmd/pisod
)

echo "==> Preparing live-build workspace..."
rm -rf "$WORK_DIR"
mkdir -p "$WORK_DIR"
cp -a "${ROOT_DIR}/installer/live-config/." "${WORK_DIR}/config/"
mkdir -p "${WORK_DIR}/config/includes.chroot/usr/local/bin" "${WORK_DIR}/config/includes.chroot/etc/piso"
cp "${OUT_DIR}/pisod-linux-amd64" "${WORK_DIR}/config/includes.chroot/usr/local/bin/pisod"
chmod +x "${WORK_DIR}/config/includes.chroot/usr/local/bin/pisod"
if [[ -f "${ROOT_DIR}/update-pub.key" ]]; then
  cp "${ROOT_DIR}/update-pub.key" "${WORK_DIR}/config/includes.chroot/etc/piso/update-pub.key"
fi

cd "$WORK_DIR"

lb config \
  --distribution bookworm \
  --architecture amd64 \
  --binary-images iso-hybrid \
  --debian-installer none \
  --archive-areas "main contrib non-free-firmware" \
  --bootappend-live "boot=live components quiet" \
  --apt-recommends false

lb build

ISO_FILE=$(ls -1 "${WORK_DIR}"/*.iso | head -n 1)
cp "$ISO_FILE" "${OUT_DIR}/piso-installer-amd64.iso"
echo "==> Built ${OUT_DIR}/piso-installer-amd64.iso"
