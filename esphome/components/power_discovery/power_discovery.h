#pragma once

#include "esphome/core/component.h"
#include "esphome/core/defines.h"
#include "esphome/components/socket/socket.h"
#include "esphome/components/switch/switch.h"
#include "esphome/components/text_sensor/text_sensor.h"

#include <array>
#include <memory>
#include <string>
#include <vector>

namespace esphome::power_discovery {

/// Descubrimiento UDP firmado de power-agents.
/// Paquete: "PA1 <hmac_hex> <json>", hmac = HMAC-SHA256(k, json), k = HMAC-SHA256(token, contexto).
class PowerDiscovery : public Component {
 public:
  void set_token(const std::string &token) { this->token_ = token; }
  void set_port(uint16_t port) { this->port_ = port; }
  void set_broadcast(const std::string &addr, uint16_t port) {
    this->bcast_addr_ = addr;
    this->bcast_port_ = port;
  }
  void set_http_port(uint16_t port) { this->http_port_ = port; }
  void set_interval_ms(uint32_t ms) { this->interval_ms_ = ms; }
  void set_node_id(const std::string &id) { this->node_id_ = id; }
  void set_agents_sensor(text_sensor::TextSensor *s) { this->agents_sensor_ = s; }
  void add_relay(const std::string &name, const std::string &agent, switch_::Switch *sw) {
    this->relays_.push_back({name, agent, sw});
  }

  void setup() override;
  void loop() override;
  void dump_config() override;
  float get_setup_priority() const override { return setup_priority::AFTER_WIFI; }

  /// Envia una consulta ahora (ademas de la periodica).
  void query_now() { this->next_query_ = 0; }
  /// URL del dashboard/API de un agente ("" si no se conoce o esta caducado).
  std::string url_of(const std::string &agent_id) const;
  /// true si el agente respondio recientemente.
  bool is_online(const std::string &agent_id) const;
  /// JSON con la lista de agentes (lo mismo que publica el text_sensor).
  std::string agents_json() const;

  // ---- reles con pin asignable en tiempo de ejecucion ----
  /// Logica del modulo de reles: true = activo en bajo (lo habitual).
  void set_relay_active_low(bool v) { this->relay_active_low_ = v; }
  /// Pin permitido como salida de rele en este chip.
  static bool pin_allowed(int pin);
  /// Lista de pines permitidos, p. ej. "1,2,4,5,..." (para mostrar en logs/UI).
  static std::string allowed_pins_str();
  /// Asigna `pin` al rele `key`. Falla si el pin no esta permitido, lo usa otro rele
  /// o el rele esta cortando energia. Libera el pin anterior (rele en reposo).
  bool claim_relay_pin(const std::string &key, int pin);
  /// Activa (cut=true, energia cortada) o desactiva el rele `key`.
  bool set_relay(const std::string &key, bool cut);
  int relay_pin(const std::string &key) const;
  bool relay_cut(const std::string &key) const;

 protected:
  struct Relay {
    std::string name;
    std::string agent;
    switch_::Switch *sw;
  };
  struct Peer {
    std::string id;
    std::string ip;
    uint16_t port;
    std::string model;
    uint32_t last_seen;
  };
  struct Nonce {
    char hex[33];
    uint32_t t;
  };

  void send_query_();
  void handle_packet_(const uint8_t *data, size_t len, const struct sockaddr_in &src);
  bool sign_(const char *body, size_t len, char *out_hex) const;
  bool verify_(const uint8_t *data, size_t len, const char **body, size_t *body_len) const;
  void send_signed_(const std::string &body, const struct sockaddr_in &to);
  void expire_(uint32_t now);
  void publish_();
  static void random_hex_(char *out, size_t bytes);
  static std::string local_ip_for_(const struct sockaddr_in &dst);

  std::string token_;
  std::array<uint8_t, 32> key_{};
  uint16_t port_{8766};
  std::string bcast_addr_{"255.255.255.255"};
  uint16_t bcast_port_{8766};
  uint16_t http_port_{80};
  uint32_t interval_ms_{30000};
  std::string node_id_;
  text_sensor::TextSensor *agents_sensor_{nullptr};
  std::vector<Relay> relays_;

  std::unique_ptr<socket::Socket> sock_;
  uint32_t next_query_{0};
  uint32_t next_publish_{0};
  std::string last_published_;
  std::vector<Peer> peers_;
  std::vector<Nonce> pending_;   // consultas propias
  std::vector<Nonce> seen_;      // consultas ajenas (anti-replay)
  uint32_t rate_window_{0};
  uint8_t rate_count_{0};

  struct RelayPin {
    std::string key;
    int pin;
    bool cut;
  };
  std::vector<RelayPin> relay_pins_;
  bool relay_active_low_{true};
  RelayPin *find_relay_pin_(const std::string &key);
  void write_pin_(int pin, bool active);
  void release_pin_(int pin);
};

}  // namespace esphome::power_discovery
