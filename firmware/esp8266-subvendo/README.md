# ESP8266 NodeMCU Sub-Vendo Firmware

Drop-in firmware for existing WiFi5Soft-style NodeMCU sub-vendo boxes with **web-configurable GPIO pins** (so you do not need to rewire your boards).

## Default Safe NodeMCU Pinout

| Function | NodeMCU Pin | ESP8266 GPIO | Notes |
| --- | --- | --- | --- |
| Coin Pulse | `D5` | `GPIO 14` | Add 10k pull-up to 3.3V if coinslot is open-collector and experiences ghost credits |
| Coinslot Relay / Enable | `D6` | `GPIO 12` | Disabled by default and automatically disabled if WebSocket disconnects |
| Status LED | `D1` | `GPIO 5` | Lit when coin slot is armed |
| Buzzer | `D2` | `GPIO 4` | Short beep on coin pulse batch |
| Setup Button | `D7` | `GPIO 13` | Hold 5s (or boot held) to open `PisoSubvendo-Setup` AP |

> **Important:** Share a solid common **GND** between the 12V PSU, coinslot, and NodeMCU to prevent ghost credits. Avoid `D3`, `D4`, and `D8` for active-low loads so the NodeMCU boots cleanly.

## First-Time Setup (Zero Rewiring)

1. Flash with PlatformIO:
   ```bash
   cd firmware/esp8266-subvendo
   pio run -t upload
   ```
2. On first boot (or by holding `D7` for 5 seconds), connect to Wi-Fi **`PisoSubvendo-Setup`** and open `http://192.168.4.1/`.
3. Enter your LAN Wi-Fi SSID/password, Mini PC IP (`10.0.0.1`), Sub-Vendo Code (`vendo-1`), Secret (copied from Admin UI -> Sub-Vendos), and adjust any GPIO pins or relay polarity (`Active HIGH` vs `Active LOW`) if your existing board differs.
