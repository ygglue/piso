#include <Arduino.h>
#include <ArduinoJson.h>
#include <ESP8266WiFi.h>
#include <ESP8266WebServer.h>
#include <LittleFS.h>
#include <WebSocketsClient.h>

struct VendoConfig {
  String wifi_ssid = "";
  String wifi_pass = "";
  String server_host = "10.0.0.1";
  uint16_t server_port = 80;
  String vendo_code = "vendo-1";
  String vendo_secret = "";
  uint8_t coin_pin = 14;       // D5
  uint8_t relay_pin = 12;      // D6
  uint8_t led_pin = 5;         // D1
  uint8_t buzzer_pin = 4;      // D2
  uint8_t setup_btn_pin = 13;  // D7
  bool relay_active_low = false;
  uint16_t coin_debounce_ms = 35;
  uint16_t pulse_group_ms = 250;
};

static const char* FW_VERSION = "1.0.0";
static const char* CONFIG_PATH = "/config.json";

VendoConfig cfg;
ESP8266WebServer setupServer(80);
WebSocketsClient ws;

bool setupMode = false;
bool coinArmed = false;
volatile uint32_t pulseCount = 0;
volatile uint32_t lastPulseMs = 0;
uint32_t btnHoldStartMs = 0;
uint32_t lastPingMs = 0;

void setRelay(bool enabled) {
  if (cfg.relay_active_low) {
    digitalWrite(cfg.relay_pin, enabled ? LOW : HIGH);
  } else {
    digitalWrite(cfg.relay_pin, enabled ? HIGH : LOW);
  }
  digitalWrite(cfg.led_pin, enabled ? HIGH : LOW);
}

void disarmCoin() {
  coinArmed = false;
  pulseCount = 0;
  setRelay(false);
}

void armCoin() {
  pulseCount = 0;
  coinArmed = true;
  setRelay(true);
}

void IRAM_ATTR onCoinPulse() {
  if (!coinArmed) return;
  uint32_t now = millis();
  if (now - lastPulseMs >= cfg.coin_debounce_ms) {
    pulseCount++;
    lastPulseMs = now;
  }
}

bool loadConfig() {
  if (!LittleFS.exists(CONFIG_PATH)) return false;
  File f = LittleFS.open(CONFIG_PATH, "r");
  if (!f) return false;
  JsonDocument doc;
  if (deserializeJson(doc, f) != DeserializationError::Ok) {
    f.close();
    return false;
  }
  f.close();

  cfg.wifi_ssid = doc["wifi_ssid"] | "";
  cfg.wifi_pass = doc["wifi_pass"] | "";
  cfg.server_host = doc["server_host"] | "10.0.0.1";
  cfg.server_port = doc["server_port"] | 80;
  cfg.vendo_code = doc["vendo_code"] | "vendo-1";
  cfg.vendo_secret = doc["vendo_secret"] | "";
  cfg.coin_pin = doc["coin_pin"] | 14;
  cfg.relay_pin = doc["relay_pin"] | 12;
  cfg.led_pin = doc["led_pin"] | 5;
  cfg.buzzer_pin = doc["buzzer_pin"] | 4;
  cfg.setup_btn_pin = doc["setup_btn_pin"] | 13;
  cfg.relay_active_low = doc["relay_active_low"] | false;
  cfg.coin_debounce_ms = doc["coin_debounce_ms"] | 35;
  cfg.pulse_group_ms = doc["pulse_group_ms"] | 250;
  return cfg.wifi_ssid.length() > 0 && cfg.vendo_secret.length() > 0;
}

bool saveConfig() {
  JsonDocument doc;
  doc["wifi_ssid"] = cfg.wifi_ssid;
  doc["wifi_pass"] = cfg.wifi_pass;
  doc["server_host"] = cfg.server_host;
  doc["server_port"] = cfg.server_port;
  doc["vendo_code"] = cfg.vendo_code;
  doc["vendo_secret"] = cfg.vendo_secret;
  doc["coin_pin"] = cfg.coin_pin;
  doc["relay_pin"] = cfg.relay_pin;
  doc["led_pin"] = cfg.led_pin;
  doc["buzzer_pin"] = cfg.buzzer_pin;
  doc["setup_btn_pin"] = cfg.setup_btn_pin;
  doc["relay_active_low"] = cfg.relay_active_low;
  doc["coin_debounce_ms"] = cfg.coin_debounce_ms;
  doc["pulse_group_ms"] = cfg.pulse_group_ms;

  File f = LittleFS.open(CONFIG_PATH, "w");
  if (!f) return false;
  serializeJson(doc, f);
  f.close();
  return true;
}

String renderPinOptions(uint8_t selected) {
  struct PinOpt { uint8_t gpio; const char* label; };
  PinOpt opts[] = {
    {5, "D1 (GPIO 5)"},
    {4, "D2 (GPIO 4)"},
    {14, "D5 (GPIO 14)"},
    {12, "D6 (GPIO 12)"},
    {13, "D7 (GPIO 13)"}
  };
  String html;
  for (auto& o : opts) {
    html += "<option value='" + String(o.gpio) + "'";
    if (o.gpio == selected) html += " selected";
    html += ">" + String(o.label) + "</option>";
  }
  return html;
}

void handleSetupRoot() {
  String html = "<!DOCTYPE html><html><head><meta name='viewport' content='width=device-width,initial-scale=1'>"
                "<style>body{font-family:sans-serif;background:#0f172a;color:#f8fafc;padding:16px;max-width:440px;margin:auto}"
                "input,select,button{width:100%;padding:10px;margin:6px 0 12px;border-radius:8px;border:1px solid #334155;background:#1e293b;color:#fff;box-sizing:border-box}"
                "button{background:#3b82f6;border:none;font-weight:700;cursor:pointer}label{font-size:13px;color:#94a3b8}</style></head><body>"
                "<h2>Piso Sub-Vendo Setup</h2><form method='POST' action='/save'>"
                "<label>Wi-Fi SSID</label><input name='wifi_ssid' value='" + cfg.wifi_ssid + "' required>"
                "<label>Wi-Fi Password</label><input name='wifi_pass' type='password' value='" + cfg.wifi_pass + "'>"
                "<label>Mini PC Server Host</label><input name='server_host' value='" + cfg.server_host + "' required>"
                "<label>Server Port</label><input name='server_port' type='number' value='" + String(cfg.server_port) + "' required>"
                "<label>Sub-Vendo Code</label><input name='vendo_code' value='" + cfg.vendo_code + "' required>"
                "<label>Sub-Vendo Secret (from Admin UI)</label><input name='vendo_secret' value='" + cfg.vendo_secret + "' required>"
                "<label>Coin Pulse Pin</label><select name='coin_pin'>" + renderPinOptions(cfg.coin_pin) + "</select>"
                "<label>Coinslot Relay / Enable Pin</label><select name='relay_pin'>" + renderPinOptions(cfg.relay_pin) + "</select>"
                "<label>Status LED Pin</label><select name='led_pin'>" + renderPinOptions(cfg.led_pin) + "</select>"
                "<label>Buzzer Pin</label><select name='buzzer_pin'>" + renderPinOptions(cfg.buzzer_pin) + "</select>"
                "<label>Setup Button Pin</label><select name='setup_btn_pin'>" + renderPinOptions(cfg.setup_btn_pin) + "</select>"
                "<label>Relay Active Polarity</label><select name='relay_active_low'>"
                "<option value='0'" + String(!cfg.relay_active_low ? " selected" : "") + ">Active HIGH</option>"
                "<option value='1'" + String(cfg.relay_active_low ? " selected" : "") + ">Active LOW</option></select>"
                "<label>Debounce (ms)</label><input name='coin_debounce_ms' type='number' value='" + String(cfg.coin_debounce_ms) + "'>"
                "<label>Pulse Group Window (ms)</label><input name='pulse_group_ms' type='number' value='" + String(cfg.pulse_group_ms) + "'>"
                "<button type='submit'>Save & Reboot</button></form></body></html>";
  setupServer.send(200, "text/html", html);
}

void handleSetupSave() {
  cfg.wifi_ssid = setupServer.arg("wifi_ssid");
  cfg.wifi_pass = setupServer.arg("wifi_pass");
  cfg.server_host = setupServer.arg("server_host");
  cfg.server_port = setupServer.arg("server_port").toInt();
  cfg.vendo_code = setupServer.arg("vendo_code");
  cfg.vendo_secret = setupServer.arg("vendo_secret");
  cfg.coin_pin = setupServer.arg("coin_pin").toInt();
  cfg.relay_pin = setupServer.arg("relay_pin").toInt();
  cfg.led_pin = setupServer.arg("led_pin").toInt();
  cfg.buzzer_pin = setupServer.arg("buzzer_pin").toInt();
  cfg.setup_btn_pin = setupServer.arg("setup_btn_pin").toInt();
  cfg.relay_active_low = setupServer.arg("relay_active_low") == "1";
  cfg.coin_debounce_ms = setupServer.arg("coin_debounce_ms").toInt();
  cfg.pulse_group_ms = setupServer.arg("pulse_group_ms").toInt();

  saveConfig();
  setupServer.send(200, "text/html", "<h3>Saved! Rebooting...</h3>");
  delay(1000);
  ESP.restart();
}

void startSetupPortal() {
  setupMode = true;
  disarmCoin();
  WiFi.mode(WIFI_AP);
  WiFi.softAP("PisoSubvendo-Setup");
  setupServer.on("/", HTTP_GET, handleSetupRoot);
  setupServer.on("/save", HTTP_POST, handleSetupSave);
  setupServer.begin();
  Serial.println("Setup AP started at 192.168.4.1");
}

void onWebSocketEvent(WStype_t type, uint8_t* payload, size_t length) {
  switch (type) {
    case WStype_DISCONNECTED:
      disarmCoin();
      break;
    case WStype_CONNECTED: {
      disarmCoin();
      JsonDocument doc;
      doc["type"] = "hello";
      doc["code"] = cfg.vendo_code;
      doc["secret"] = cfg.vendo_secret;
      doc["fw"] = FW_VERSION;
      doc["rssi"] = WiFi.RSSI();
      String out;
      serializeJson(doc, out);
      ws.sendTXT(out);
      break;
    }
    case WStype_TEXT: {
      JsonDocument doc;
      if (deserializeJson(doc, payload, length) != DeserializationError::Ok) return;
      const char* cmd = doc["cmd"] | "";
      if (strcmp(cmd, "enable_coin") == 0) {
        armCoin();
      } else if (strcmp(cmd, "disable_coin") == 0) {
        disarmCoin();
      }
      break;
    }
    default:
      break;
  }
}

void setup() {
  Serial.begin(115200);
  LittleFS.begin();
  bool hasCfg = loadConfig();

  pinMode(cfg.relay_pin, OUTPUT);
  pinMode(cfg.led_pin, OUTPUT);
  pinMode(cfg.buzzer_pin, OUTPUT);
  pinMode(cfg.setup_btn_pin, INPUT_PULLUP);
  pinMode(cfg.coin_pin, INPUT_PULLUP);
  disarmCoin();

  if (!hasCfg || digitalRead(cfg.setup_btn_pin) == LOW) {
    startSetupPortal();
    return;
  }

  attachInterrupt(digitalPinToInterrupt(cfg.coin_pin), onCoinPulse, FALLING);

  WiFi.mode(WIFI_STA);
  WiFi.persistent(false);
  WiFi.setAutoReconnect(true);
  WiFi.begin(cfg.wifi_ssid.c_str(), cfg.wifi_pass.c_str());
  Serial.print("Connecting Wi-Fi");
  uint32_t start = millis();
  while (WiFi.status() != WL_CONNECTED && millis() - start < 15000) {
    if (digitalRead(cfg.setup_btn_pin) == LOW) {
      startSetupPortal();
      return;
    }
    delay(300);
    Serial.print(".");
  }
  if (WiFi.status() == WL_CONNECTED) {
    Serial.println("\nConnected IP: " + WiFi.localIP().toString());
  } else {
    // Keep trying in background (auto-reconnect) instead of locking into Setup AP on power outage
    Serial.println("\nWi-Fi not ready yet; will auto-reconnect in background...");
  }

  ws.begin(cfg.server_host.c_str(), cfg.server_port, "/api/subvendo/ws");
  ws.onEvent(onWebSocketEvent);
  ws.setReconnectInterval(3000);
}

void loop() {
  if (setupMode) {
    setupServer.handleClient();
    return;
  }

  // Hold setup button for 5s to enter setup AP
  if (digitalRead(cfg.setup_btn_pin) == LOW) {
    if (btnHoldStartMs == 0) btnHoldStartMs = millis();
    if (millis() - btnHoldStartMs >= 5000) {
      startSetupPortal();
      return;
    }
  } else {
    btnHoldStartMs = 0;
  }

  ws.loop();

  // Flush completed coin pulse train
  if (coinArmed && pulseCount > 0 && (millis() - lastPulseMs >= cfg.pulse_group_ms)) {
    noInterrupts();
    uint32_t pulses = pulseCount;
    pulseCount = 0;
    interrupts();

    JsonDocument doc;
    doc["type"] = "coin";
    doc["pulses"] = pulses;
    String out;
    serializeJson(doc, out);
    ws.sendTXT(out);

    digitalWrite(cfg.buzzer_pin, HIGH);
    delay(60);
    digitalWrite(cfg.buzzer_pin, LOW);
  }

  // Periodic ping telemetry
  if (millis() - lastPingMs >= 15000) {
    lastPingMs = millis();
    JsonDocument doc;
    doc["type"] = "ping";
    doc["rssi"] = WiFi.RSSI();
    String out;
    serializeJson(doc, out);
    ws.sendTXT(out);
  }
}
