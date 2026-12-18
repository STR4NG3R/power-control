"""power_discovery: descubrimiento UDP firmado de power-agents (ver agent/power-agent.py).

Ejemplo:
  power_discovery:
    id: disc
    token: !secret agent_token
    relays:
      - name: nas_power
        agent: openmediavault
        switch_id: nas_power
  text_sensor:
    - platform: power_discovery
      power_discovery_id: disc
      name: agents
"""
import re

import esphome.codegen as cg
from esphome.components import socket
from esphome.components import switch as switch_
import esphome.config_validation as cv
from esphome.const import CONF_ID, CONF_INTERVAL, CONF_NAME, CONF_PORT

CODEOWNERS = ["@str4ng3r"]
DEPENDENCIES = ["network"]
AUTO_LOAD = ["socket", "json", "hmac_sha256", "sha256", "switch", "text_sensor"]
MULTI_CONF = False

CONF_TOKEN = "token"
CONF_RELAYS = "relays"
CONF_AGENT = "agent"
CONF_SWITCH_ID = "switch_id"
CONF_NODE_ID = "node_id"
CONF_HTTP_PORT = "http_port"
CONF_POWER_DISCOVERY_ID = "power_discovery_id"
CONF_BROADCAST_ADDRESS = "broadcast_address"
CONF_BROADCAST_PORT = "broadcast_port"
CONF_RELAY_ACTIVE_LOW = "relay_active_low"

power_discovery_ns = cg.esphome_ns.namespace("power_discovery")
PowerDiscovery = power_discovery_ns.class_("PowerDiscovery", cg.Component)

def _matches(pattern, what):
    rx = re.compile(pattern)

    def validator(value):
        if not rx.fullmatch(value):
            raise cv.Invalid(f"{what} invalido: {value!r}")
        return value

    return validator


_ID = cv.All(cv.string_strict, cv.Length(min=1, max=63), _matches(r"[A-Za-z0-9._-]+", "id"))
_NAME = cv.All(cv.string_strict, cv.Length(min=1, max=32), _matches(r"[A-Za-z0-9._ -]+", "nombre"))

RELAY_SCHEMA = cv.Schema({
    cv.Required(CONF_NAME): _NAME,
    cv.Required(CONF_AGENT): _ID,
    cv.Required(CONF_SWITCH_ID): cv.use_id(switch_.Switch),
})

CONFIG_SCHEMA = cv.All(
    cv.Schema({
        cv.GenerateID(): cv.declare_id(PowerDiscovery),
        cv.Required(CONF_TOKEN): cv.All(cv.string_strict, cv.Length(min=16)),
        cv.Optional(CONF_PORT, default=8766): cv.port,
        # Destino de las consultas: por defecto broadcast limitado al mismo puerto.
        # Util poner el broadcast dirigido (p. ej. 192.168.100.255) si un AP filtra 255.255.255.255.
        cv.Optional(CONF_BROADCAST_ADDRESS, default="255.255.255.255"): cv.ipv4address,
        cv.Optional(CONF_BROADCAST_PORT): cv.port,
        cv.Optional(CONF_HTTP_PORT, default=80): cv.port,
        cv.Optional(CONF_NODE_ID): _ID,
        cv.Optional(CONF_INTERVAL, default="30s"): cv.All(
            cv.positive_time_period_milliseconds, cv.Range(min=cv.TimePeriod(seconds=5))),
        cv.Optional(CONF_RELAYS, default=[]): cv.All(cv.ensure_list(RELAY_SCHEMA), cv.Length(max=8)),
        cv.Optional(CONF_RELAY_ACTIVE_LOW, default=True): cv.boolean,
    }).extend(cv.COMPONENT_SCHEMA),
    # 1 socket permanente + 1 temporal para averiguar la IP local hacia quien consulta
    socket.consume_sockets(2, "power_discovery", socket.SocketType.UDP),
)


async def to_code(config):
    var = cg.new_Pvariable(config[CONF_ID])
    await cg.register_component(var, config)
    cg.add(var.set_token(config[CONF_TOKEN]))
    cg.add(var.set_port(config[CONF_PORT]))
    cg.add(var.set_broadcast(str(config[CONF_BROADCAST_ADDRESS]), config.get(CONF_BROADCAST_PORT, config[CONF_PORT])))
    cg.add(var.set_http_port(config[CONF_HTTP_PORT]))
    cg.add(var.set_interval_ms(config[CONF_INTERVAL].total_milliseconds))
    cg.add(var.set_relay_active_low(config[CONF_RELAY_ACTIVE_LOW]))
    if CONF_NODE_ID in config:
        cg.add(var.set_node_id(config[CONF_NODE_ID]))
    for r in config[CONF_RELAYS]:
        sw = await cg.get_variable(r[CONF_SWITCH_ID])
        cg.add(var.add_relay(r[CONF_NAME], r[CONF_AGENT], sw))
