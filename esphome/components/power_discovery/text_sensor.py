import esphome.codegen as cg
from esphome.components import text_sensor
import esphome.config_validation as cv

from . import CONF_POWER_DISCOVERY_ID, PowerDiscovery

DEPENDENCIES = ["power_discovery"]

CONFIG_SCHEMA = text_sensor.text_sensor_schema(icon="mdi:lan").extend({
    cv.GenerateID(CONF_POWER_DISCOVERY_ID): cv.use_id(PowerDiscovery),
})


async def to_code(config):
    parent = await cg.get_variable(config[CONF_POWER_DISCOVERY_ID])
    sens = await text_sensor.new_text_sensor(config)
    cg.add(parent.set_agents_sensor(sens))
