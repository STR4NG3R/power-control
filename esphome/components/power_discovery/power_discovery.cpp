#include "power_discovery.h"

#include "esphome/components/hmac_sha256/hmac_sha256.h"
#include "esphome/components/json/json_util.h"
#include "esphome/components/network/util.h"
#include "esphome/core/application.h"
#include "esphome/core/hal.h"
#include "esphome/core/helpers.h"
#include "esphome/core/log.h"

#include <cerrno>
#include <cstring>

#ifdef USE_ESP32
#include <driver/gpio.h>
#endif

namespace esphome::power_discovery {

static const char *const TAG = "power_discovery";
static const char CONTEXT[] = "power-agent/discovery/v1";
static constexpr size_t MAX_PACKET = 1024;
static constexpr uint32_t PENDING_TTL = 10000;
static constexpr uint32_t SEEN_TTL = 120000;
static constexpr size_t MAX_PEERS = 16;
static constexpr size_t MAX_NONCES = 64;
static constexpr uint8_t RATE_MAX = 20;  // respuestas propias por ventana de 10 s

static bool valid_id(const char *s) {
  size_t n = 0;
  for (; s[n]; n++) {
    char c = s[n];
    if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' ||
          c == '-'))
      return false;
    if (n >= 63)
      return false;
  }
  return n > 0;
}

static bool valid_nonce(const char *s) {
  size_t n = 0;
  for (; s[n]; n++) {
    char c = s[n];
    if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')))
      return false;
  }
  return n == 32;
}

static std::string ip_str(const struct sockaddr_in &a) {
  const uint8_t *b = reinterpret_cast<const uint8_t *>(&a.sin_addr.s_addr);
  char buf[16];
  snprintf(buf, sizeof(buf), "%u.%u.%u.%u", b[0], b[1], b[2], b[3]);
  return buf;
}

// IP local que la pila usa para llegar a `dst` (connect UDP no envia nada).
// Funciona en hosts con varias interfaces y no depende del componente wifi/ethernet.
std::string PowerDiscovery::local_ip_for_(const struct sockaddr_in &dst) {
  // 1) La IP que conoce el componente de red (wifi/ethernet). En el ESP32 es lo fiable:
  //    allí abrir un socket temporal puede fallar por el límite de sockets de lwIP.
  for (auto &a : network::get_ip_addresses()) {
    if (a.is_ip4()) {
      char b[network::IP_ADDRESS_BUFFER_SIZE];
      a.str_to(b);
      if (strcmp(b, "0.0.0.0") != 0)
        return b;
    }
  }
  // 2) Respaldo (plataforma host, sin componente wifi): preguntar a la pila por la ruta.
  auto s = socket::socket(AF_INET, SOCK_DGRAM, IPPROTO_IP);
  if (s == nullptr)
    return "";
  struct sockaddr_in to = dst;
  std::string out;
  if (s->connect(reinterpret_cast<struct sockaddr *>(&to), sizeof(to)) == 0) {
    struct sockaddr_in me {};
    socklen_t len = sizeof(me);
    if (s->getsockname(reinterpret_cast<struct sockaddr *>(&me), &len) == 0 && me.sin_addr.s_addr != 0)
      out = ip_str(me);
  }
  s->close();
  return out;
}

void PowerDiscovery::random_hex_(char *out, size_t bytes) {
  uint8_t raw[32];
  if (bytes > sizeof(raw))
    bytes = sizeof(raw);
  if (!random_bytes(raw, bytes)) {
    // Muy improbable; aun asi no usar un nonce predecible.
    for (size_t i = 0; i < bytes; i++)
      raw[i] = static_cast<uint8_t>(random_uint32());
  }
  format_hex_to(out, bytes * 2 + 1, raw, bytes);
}

void PowerDiscovery::setup() {
  if (this->node_id_.empty())
    this->node_id_ = App.get_name().c_str();

  // Clave derivada: el token de apagado nunca se usa directamente en UDP.
  hmac_sha256::HmacSHA256 kdf;
  kdf.init(reinterpret_cast<const uint8_t *>(this->token_.data()), this->token_.size());
  kdf.add(CONTEXT, sizeof(CONTEXT) - 1);
  kdf.calculate();
  kdf.get_bytes(this->key_.data());
  this->token_.assign(this->token_.size(), '\0');
  this->token_.clear();

  this->sock_ = socket::socket(AF_INET, SOCK_DGRAM, IPPROTO_IP);
  if (this->sock_ == nullptr) {
    ESP_LOGE(TAG, "no se pudo crear el socket");
    this->mark_failed();
    return;
  }
  int enable = 1;
  this->sock_->setsockopt(SOL_SOCKET, SO_REUSEADDR, &enable, sizeof(enable));
  this->sock_->setsockopt(SOL_SOCKET, SO_BROADCAST, &enable, sizeof(enable));
  if (this->sock_->setblocking(false) < 0) {
    ESP_LOGE(TAG, "setblocking: errno %d", errno);
    this->mark_failed();
    return;
  }
  struct sockaddr_in addr {};
  addr.sin_family = AF_INET;
  addr.sin_addr.s_addr = ESPHOME_INADDR_ANY;
  addr.sin_port = htons(this->port_);
  if (this->sock_->bind(reinterpret_cast<struct sockaddr *>(&addr), sizeof(addr)) != 0) {
    ESP_LOGE(TAG, "bind a :%u: errno %d", this->port_, errno);
    this->mark_failed();
    return;
  }
  for (auto &r : this->relays_)
    r.sw->add_on_state_callback([this](bool) { this->next_publish_ = 0; });
  this->publish_();
}

void PowerDiscovery::dump_config() {
  ESP_LOGCONFIG(TAG,
                "Power discovery:\n"
                "  Node id: %s\n"
                "  UDP port: %u (consultas a %s:%u)\n"
                "  HTTP port anunciado: %u\n"
                "  Intervalo: %u ms\n"
                "  Reles: %u",
                this->node_id_.c_str(), this->port_, this->bcast_addr_.c_str(), this->bcast_port_, this->http_port_,
                (unsigned) this->interval_ms_, (unsigned) this->relays_.size());
  for (const auto &r : this->relays_)
    ESP_LOGCONFIG(TAG, "    %s -> %s", r.name.c_str(), r.agent.c_str());
}

void PowerDiscovery::loop() {
  if (this->sock_ == nullptr)
    return;
  uint32_t now = millis();
  if (network::is_connected() && (int32_t) (now - this->next_query_) >= 0) {
    this->send_query_();
    this->expire_(now);
    this->next_query_ = now + this->interval_ms_;
  }
  uint8_t buf[MAX_PACKET + 1];
  for (int i = 0; i < 8; i++) {  // no acaparar el loop
    struct sockaddr_in src {};
    socklen_t slen = sizeof(src);
    ssize_t len = this->sock_->recvfrom(buf, sizeof(buf), reinterpret_cast<struct sockaddr *>(&src), &slen);
    if (len <= 0)
      break;
    if (static_cast<size_t>(len) > MAX_PACKET || src.sin_family != AF_INET)
      continue;
    this->handle_packet_(buf, static_cast<size_t>(len), src);
  }
  if ((int32_t) (now - this->next_publish_) >= 0) {
    this->publish_();
    this->next_publish_ = now + 5000;
  }
}

// ---------------------------------------------------------------- firma
bool PowerDiscovery::sign_(const char *body, size_t len, char *out_hex) const {
  hmac_sha256::HmacSHA256 h;
  h.init(this->key_.data(), this->key_.size());
  h.add(body, len);
  h.calculate();
  h.get_hex(out_hex);
  return true;
}

bool PowerDiscovery::verify_(const uint8_t *data, size_t len, const char **body, size_t *body_len) const {
  // "PA1 " + 64 hex + " " + json
  if (len < 4 + 64 + 1 + 2 || memcmp(data, "PA1 ", 4) != 0 || data[68] != ' ')
    return false;
  const char *b = reinterpret_cast<const char *>(data + 69);
  size_t bl = len - 69;
  char expected[65];
  this->sign_(b, bl, expected);
  // Comparacion en tiempo constante (equals_hex usa strncmp).
  uint8_t diff = 0;
  for (size_t i = 0; i < 64; i++) {
    char c = static_cast<char>(data[4 + i]);
    if (c >= 'A' && c <= 'F')
      c = static_cast<char>(c - 'A' + 'a');
    diff |= static_cast<uint8_t>(c ^ expected[i]);
  }
  if (diff != 0)
    return false;
  *body = b;
  *body_len = bl;
  return true;
}

void PowerDiscovery::send_signed_(const std::string &body, const struct sockaddr_in &to) {
  if (body.size() + 69 > MAX_PACKET) {
    ESP_LOGW(TAG, "mensaje demasiado grande (%u B), no se envia", (unsigned) body.size());
    return;
  }
  std::string pkt;
  pkt.reserve(body.size() + 69);
  char mac[65];
  this->sign_(body.data(), body.size(), mac);
  pkt.append("PA1 ").append(mac, 64).append(" ").append(body);
  this->sock_->sendto(pkt.data(), pkt.size(), 0, reinterpret_cast<const struct sockaddr *>(&to), sizeof(to));
}

// ---------------------------------------------------------------- consultas propias
void PowerDiscovery::send_query_() {
  Nonce n{};
  random_hex_(n.hex, 16);
  n.t = millis();
  if (this->pending_.size() >= MAX_NONCES)
    this->pending_.erase(this->pending_.begin());
  this->pending_.push_back(n);
  std::string body = json::build_json([&](JsonObject root) {
    root["t"] = "q";
    root["n"] = n.hex;
    root["from"] = this->node_id_;
  });
  struct sockaddr_in to {};
  to.sin_family = AF_INET;
  to.sin_port = htons(this->bcast_port_);
  if (inet_aton(this->bcast_addr_.c_str(), &to.sin_addr) == 0) {
    ESP_LOGW(TAG, "broadcast_address invalida: %s", this->bcast_addr_.c_str());
    return;
  }
  this->send_signed_(body, to);
  ESP_LOGV(TAG, "consulta enviada");
}

void PowerDiscovery::expire_(uint32_t now) {
  auto old = [now](uint32_t t, uint32_t ttl) { return now - t >= ttl; };
  for (size_t i = 0; i < this->pending_.size();)
    old(this->pending_[i].t, PENDING_TTL) ? (void) this->pending_.erase(this->pending_.begin() + i) : (void) i++;
  for (size_t i = 0; i < this->seen_.size();)
    old(this->seen_[i].t, SEEN_TTL) ? (void) this->seen_.erase(this->seen_.begin() + i) : (void) i++;
  for (size_t i = 0; i < this->peers_.size();)
    old(this->peers_[i].last_seen, 10 * this->interval_ms_) ? (void) this->peers_.erase(this->peers_.begin() + i)
                                                             : (void) i++;
}

// ---------------------------------------------------------------- recepcion
void PowerDiscovery::handle_packet_(const uint8_t *data, size_t len, const struct sockaddr_in &src) {
  const char *body;
  size_t body_len;
  if (!this->verify_(data, len, &body, &body_len)) {
    ESP_LOGVV(TAG, "paquete sin firma valida de %s", ip_str(src).c_str());
    return;
  }
  std::string src_ip = ip_str(src);
  uint32_t now = millis();

  json::parse_json(reinterpret_cast<const uint8_t *>(body), body_len, [&](JsonObject root) -> bool {
    const char *t = root["t"] | "";
    const char *nonce = root["n"] | "";
    if (!valid_nonce(nonce))
      return false;

    if (strcmp(t, "r") == 0) {
      // Respuesta: solo si el nonce es de una consulta nuestra reciente.
      bool ours = false;
      for (const auto &p : this->pending_)
        if (strcmp(p.hex, nonce) == 0 && now - p.t < PENDING_TTL)
          ours = true;
      if (!ours)
        return false;
      const char *role = root["role"] | "";
      const char *id = root["id"] | "";
      const char *ip = root["ip"] | "";
      int port = root["port"] | 0;
      if (strcmp(role, "agent") != 0 || !valid_id(id) || port < 1 || port > 65535)
        return false;
      if (src_ip != ip) {
        ESP_LOGW(TAG, "respuesta de %s descartada: la IP firmada (%s) no coincide", src_ip.c_str(), ip);
        return false;
      }
      std::string model;
      const char *m = root["model"] | "";
      for (size_t i = 0; m[i] && model.size() < 48; i++)
        if (m[i] >= 0x20 && m[i] < 0x7f && m[i] != '"' && m[i] != '\\')
          model.push_back(m[i]);
      for (auto &p : this->peers_) {
        if (p.id == id) {
          if (p.ip != ip || p.port != port)
            ESP_LOGI(TAG, "agente %s ahora en %s:%d", id, ip, port);
          p.ip = ip;
          p.port = static_cast<uint16_t>(port);
          p.model = model;
          p.last_seen = now;
          this->next_publish_ = 0;
          return true;
        }
      }
      if (this->peers_.size() >= MAX_PEERS) {
        ESP_LOGW(TAG, "lista de agentes llena, se ignora %s", id);
        return false;
      }
      this->peers_.push_back({id, ip, static_cast<uint16_t>(port), model, now});
      ESP_LOGI(TAG, "agente descubierto: %s en %s:%d", id, ip, port);
      this->next_publish_ = 0;
      return true;
    }

    if (strcmp(t, "q") == 0) {
      // Consulta de un agente: responder como controlador (anti-replay + limite).
      const char *from = root["from"] | "";
      if (strcmp(from, this->node_id_.c_str()) == 0)
        return false;
      for (const auto &s : this->seen_)
        if (strcmp(s.hex, nonce) == 0)
          return false;
      if (now - this->rate_window_ >= 10000) {
        this->rate_window_ = now;
        this->rate_count_ = 0;
      }
      if (++this->rate_count_ > RATE_MAX)
        return false;
      Nonce n{};
      strncpy(n.hex, nonce, 32);
      n.t = now;
      if (this->seen_.size() >= MAX_NONCES)
        this->seen_.erase(this->seen_.begin());
      this->seen_.push_back(n);

      std::string my_ip = local_ip_for_(src);
      if (my_ip.empty()) {
        ESP_LOGW(TAG, "no se pudo determinar la IP local hacia %s", src_ip.c_str());
        return false;
      }
      std::string reply = json::build_json([&](JsonObject r) {
        r["t"] = "r";
        r["n"] = nonce;
        r["role"] = "controller";
        r["id"] = this->node_id_;
        r["ip"] = my_ip;
        r["port"] = this->http_port_;
        r["model"] = "ESP32 power-control";
        JsonArray rel = r["relays"].to<JsonArray>();
        for (const auto &x : this->relays_) {
          JsonObject o = rel.add<JsonObject>();
          o["name"] = x.name;
          o["agent"] = x.agent;
          o["on"] = x.sw->state;
        }
      });
      this->send_signed_(reply, src);
      return true;
    }
    return false;
  });
}

// ---------------------------------------------------------------- API para el YAML
std::string PowerDiscovery::url_of(const std::string &agent_id) const {
  for (const auto &p : this->peers_)
    if (p.id == agent_id)
      return "http://" + p.ip + ":" + std::to_string(p.port);
  return "";
}

bool PowerDiscovery::is_online(const std::string &agent_id) const {
  uint32_t now = millis();
  for (const auto &p : this->peers_)
    if (p.id == agent_id)
      return now - p.last_seen < this->interval_ms_ * 5 / 2;
  return false;
}

std::string PowerDiscovery::agents_json() const {
  uint32_t now = millis();
  return json::build_json([&](JsonObject root) {
    JsonArray arr = root["agents"].to<JsonArray>();
    for (const auto &p : this->peers_) {
      JsonObject o = arr.add<JsonObject>();
      o["id"] = p.id;
      o["url"] = "http://" + p.ip + ":" + std::to_string(p.port) + "/";
      o["model"] = p.model;
      o["online"] = now - p.last_seen < this->interval_ms_ * 5 / 2;
      for (const auto &r : this->relays_)
        if (r.agent == p.id)
          o["relay"] = r.name;
    }
    JsonArray miss = root["missing"].to<JsonArray>();  // reles cuyo agente no se ha visto
    for (const auto &r : this->relays_) {
      bool found = false;
      for (const auto &p : this->peers_)
        found |= (p.id == r.agent);
      if (!found)
        miss.add(r.agent);
    }
  });
}

void PowerDiscovery::publish_() {
  if (this->agents_sensor_ == nullptr)
    return;
  std::string j = this->agents_json();
  if (j.size() > 250) {
    // Las entidades de texto de ESPHome admiten 255 caracteres: version compacta.
    j = json::build_json([&](JsonObject root) {
      JsonArray arr = root["agents"].to<JsonArray>();
      for (const auto &p : this->peers_)
        arr.add(p.id + "@" + p.ip + ":" + std::to_string(p.port));
    });
    if (j.size() > 250)
      j = j.substr(0, 247) + "...";
  }
  if (j != this->last_published_) {
    this->last_published_ = j;
    this->agents_sensor_->publish_state(j);
  }
}

// ---------------------------------------------------------------- reles con pin asignable
// Pines seguros como salida. Excluidos: arranque (strapping), USB, flash/PSRAM y UART0.
#if defined(USE_ESP32_VARIANT_ESP32S3)
static const int ALLOWED_PINS[] = {1, 2, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 21, 38, 39, 40, 41, 42, 47, 48};
#elif defined(USE_ESP32_VARIANT_ESP32)
static const int ALLOWED_PINS[] = {4, 13, 14, 16, 17, 18, 19, 21, 22, 23, 25, 26, 27, 32, 33};
#elif defined(USE_HOST)
static const int ALLOWED_PINS[] = {1, 2, 4, 5, 6, 7, 8, 9, 10};  // solo pruebas: no hay GPIO real
#else
static const int ALLOWED_PINS[] = {-1};  // variante sin lista revisada: ningun pin permitido
#endif

bool PowerDiscovery::pin_allowed(int pin) {
  if (pin < 0)
    return false;
  for (int p : ALLOWED_PINS)
    if (p == pin)
      return true;
  return false;
}

std::string PowerDiscovery::allowed_pins_str() {
  std::string out;
  for (int p : ALLOWED_PINS) {
    if (p < 0)
      continue;
    if (!out.empty())
      out += ",";
    out += std::to_string(p);
  }
  return out;
}

PowerDiscovery::RelayPin *PowerDiscovery::find_relay_pin_(const std::string &key) {
  for (auto &r : this->relay_pins_)
    if (r.key == key)
      return &r;
  return nullptr;
}

void PowerDiscovery::write_pin_(int pin, bool active) {
  bool level = active != this->relay_active_low_;  // activo en bajo: active -> 0
#ifdef USE_ESP32
  gpio_set_level(static_cast<gpio_num_t>(pin), level ? 1 : 0);
#else
  ESP_LOGD(TAG, "GPIO%d <- %d (simulado)", pin, level ? 1 : 0);
#endif
}

void PowerDiscovery::release_pin_(int pin) {
  this->write_pin_(pin, false);
#ifdef USE_ESP32
  gpio_reset_pin(static_cast<gpio_num_t>(pin));  // entrada con pull-up: modulo activo en bajo en reposo
#endif
}

bool PowerDiscovery::claim_relay_pin(const std::string &key, int pin) {
  RelayPin *cur = this->find_relay_pin_(key);
  if (cur != nullptr && cur->pin == pin)
    return true;
  if (!pin_allowed(pin)) {
    ESP_LOGW(TAG, "%s: GPIO%d no permitido. Permitidos: %s", key.c_str(), pin, allowed_pins_str().c_str());
    return false;
  }
  for (const auto &r : this->relay_pins_) {
    if (r.key != key && r.pin == pin) {
      ESP_LOGW(TAG, "%s: GPIO%d ya lo usa %s", key.c_str(), pin, r.key.c_str());
      return false;
    }
  }
  if (cur != nullptr && cur->cut) {
    ESP_LOGW(TAG, "%s: no se cambia el pin con la energia cortada (enciende primero la placa)", key.c_str());
    return false;
  }
#ifdef USE_ESP32
  gpio_reset_pin(static_cast<gpio_num_t>(pin));
  gpio_set_direction(static_cast<gpio_num_t>(pin), GPIO_MODE_OUTPUT);
#endif
  this->write_pin_(pin, false);  // primero en reposo (energia conectada)
  if (cur != nullptr) {
    int old = cur->pin;
    cur->pin = pin;
    if (old >= 0)
      this->release_pin_(old);
    ESP_LOGI(TAG, "%s: rele movido de GPIO%d a GPIO%d", key.c_str(), old, pin);
  } else {
    this->relay_pins_.push_back({key, pin, false});
    ESP_LOGI(TAG, "%s: rele en GPIO%d", key.c_str(), pin);
  }
  return true;
}

bool PowerDiscovery::set_relay(const std::string &key, bool cut) {
  RelayPin *r = this->find_relay_pin_(key);
  if (r == nullptr || r->pin < 0) {
    if (!cut)
      return true;  // sin pin aun = no se acciona nada = reposo (p. ej. restore al arrancar)
    ESP_LOGE(TAG, "%s: sin pin asignado; no se acciona el rele", key.c_str());
    return false;
  }
  r->cut = cut;
  this->write_pin_(r->pin, cut);
  ESP_LOGI(TAG, "%s: rele GPIO%d %s", key.c_str(), r->pin, cut ? "ACTIVO (energia cortada)" : "reposo");
  return true;
}

int PowerDiscovery::relay_pin(const std::string &key) const {
  for (const auto &r : this->relay_pins_)
    if (r.key == key)
      return r.pin;
  return -1;
}

bool PowerDiscovery::relay_cut(const std::string &key) const {
  for (const auto &r : this->relay_pins_)
    if (r.key == key)
      return r.cut;
  return false;
}

}  // namespace esphome::power_discovery
