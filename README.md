# Piso WiFi Appliance (`piso`)

A lightweight, customizable personal Piso WiFi system built for an **x86_64 Mini PC** + **ESP8266 NodeMCU sub-vendos**, featuring zero-friction device fingerprinting across multiple AP SSIDs and a **Windows-style bootable USB TUI installer**.

## Structure

- `server/` — Single static Go binary (`pisod`) managing `nftables`, CAKE SQM + DSCP QoS (MLBB & general anti-lag), `tc` + `ifb0` upload/download limits, `dnsmasq` caching/leases, SQLite state, Captive Portal UI, Admin Dashboard, and ESP8266 WebSocket hub.
- `firmware/esp8266-subvendo/` — PlatformIO firmware for NodeMCU sub-vendos with web-configurable GPIO pins (no rewiring needed).
- `installer/` — Debian `live-build` TUI USB installer (`piso-installer-amd64.iso`), defaulting to `WAN = untagged` + `br-lan (10.0.0.1/22) = vlan.22 + vlan.13`.

## Network Optimization & Gaming QoS

Built in and live-configurable under **Admin -> QoS & Optimization**:
- **Anti-Bufferbloat SQM (`CAKE diffserv4`):** Shapes WAN upload and LAN download with per-host fairness (`dual-srchost` / `dual-dsthost`) and `ack-filter`.
- **Gaming Priority (`EF`):** Prioritizes **MLBB** (enabled by default), CODM, Wild Rift, PUBG Mobile, Free Fire, Roblox, Valorant, and custom ports—with packet-size/conntrack guards so patch downloads stay out of the gaming queue.
- **General Web & Multi-User Boost:** TCP BBR + `fq_codel`, TCP MSS clamping, large `dnsmasq` DNS cache (`10,000` entries), interactive web boost (`AF41` on first 512 KB), and automatic bulk demotion (`CS1` once a download/upload crosses the configurable MB threshold).

## Quick Start on macOS (Dev Mode with Autoreload)

```bash
make dev
```
- Live-reloads UI edits (`html`/`css`/`js`/`svg`) instantly from disk and automatically rebuilds/restarts on `.go` changes (`make dev-once` runs once without watching).
- Customer Portal: `http://127.0.0.1:8080/` (includes a collapsible **Dev Simulator** to test coin drops and AP/MAC roaming)
- Admin Dashboard: `http://127.0.0.1:8080/admin` (default login: `admin` / `admin123`)

## Customizing Portal UI

Without recompiling, place any modified `index.html`, `portal.css`, `portal.js`, or logo image inside `/etc/piso/portal/` on the Mini PC (or `./data/portal/` in `--dev` mode). Files there automatically override the built-in portal.

## Building the Bootable USB Installer ISO

Because Debian `live-build` requires Linux:
- **Option A (GitHub Actions):** Push this repo to GitHub and download `piso-installer-amd64.iso` from the **Actions** tab (`.github/workflows/build-iso.yml`).
- **Option B (Linux / Docker):** Run `sudo ./installer/build-iso.sh` on Debian/Ubuntu.

Write `piso-installer-amd64.iso` to any USB flash drive (Ventoy, Rufus, or `balenaEtcher`), boot the Mini PC from USB, and follow the TUI setup wizard.

## Safe Manual System Updates (Signed + Mandatory Backup + Rollback)

Updates are **100% manual** (no auto-update or background polling). Before replacing anything, `pisod` enforces:
1. **Mandatory Pre-Update Backup:** Snapshot of SQLite (`VACUUM INTO`), `config.yaml`, and custom `/etc/piso/portal/` files downloaded to your device.
2. **Upload & Pre-Flight Verification:** Verifies Ed25519 signature, `linux/amd64` architecture, SHA-256 checksum, and runs `--self-test` against a copy of your live DB before touching the active binary.
3. **Atomic Swap + Auto-Rollback:** Keeps `pisod.prev` and a pending marker; if the new version fails to start, `piso-update-guard` automatically restores the previous binary.

To generate signing keys and pack an update bundle:
```bash
make keygen                                 # copy update-pub.key to /etc/piso/update-pub.key on Mini PC
make pack-update VERSION=1.1.0              # creates bin/piso-update-1.1.0-linux-amd64.tar.gz
```
Then upload the `.tar.gz` in **Admin -> System & Update**.
