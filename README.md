# power-control

Encendido, apagado y suspensión de los equipos de casa desde cualquiera de ellos.

- **[`agent/`](agent/README.md)**: `power-agent`, un binario para Linux, macOS y
  Windows. Los nodos se descubren solos en la LAN. Cada uno puede despertar a los
  demás por Wake-on-LAN, y apagarlos o suspenderlos con órdenes firmadas. El
  dashboard y la API REST están solo en `http://127.0.0.1:8770/` de cada equipo.
- **[`esphome/`](esphome/)**: firmware del ESP32-S3 con relés para el NAS y la
  Orange Pi. Usa el mismo descubrimiento firmado y pide el apagado ordenado
  (`/shutdown`) al agente antes de cortar la energía.

Descarga los binarios en **Releases** y sigue [agent/README.md](agent/README.md).
