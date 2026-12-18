#!/usr/bin/env python3
"""Pruebas del descubrimiento UDP firmado de power-agent (sin red real ni root).

Levanta un agente en 127.0.0.1 en modo --dry-run y actua contra el como:
  - controlador legitimo (consultas validas)
  - atacante (firma invalida, replay, IP falsa, nonce desconocido, paquete enorme)
  - par legitimo que responde a las consultas del agente

Uso:  python3 agent/tests/test_discovery.py
"""
import base64
import hashlib
import hmac
import json
import os
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import unittest
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
AGENT = os.path.join(HERE, "..", "power-agent.py")
TOKEN = b"token-de-prueba-0123456789abcdef"
KEY = hmac.new(TOKEN, b"power-agent/discovery/v1", hashlib.sha256).digest()
HTTP_PORT, AGENT_UDP, PEER_UDP = 18765, 18766, 18767
AUTH = "Basic " + base64.b64encode(b"admin:clave-de-prueba-123").decode()


def pack(obj, key=KEY):
    body = json.dumps(obj, separators=(",", ":")).encode()
    return b"PA1 " + hmac.new(key, body, hashlib.sha256).hexdigest().encode() + b" " + body


def unpack(data, key=KEY):
    magic, mac, body = data.split(b" ", 2)
    assert magic == b"PA1"
    assert hmac.compare_digest(hmac.new(key, body, hashlib.sha256).hexdigest().encode(), mac)
    return json.loads(body)


class DiscoveryTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.mkdtemp()
        tok = os.path.join(cls.tmp, "token")
        with open(tok, "wb") as f:
            f.write(TOKEN)
        os.chmod(tok, 0o600)
        auth = os.path.join(cls.tmp, "auth")
        line = subprocess.run([sys.executable, AGENT, "--make-dashboard-auth", "admin"],
                              input="clave-de-prueba-123\n", capture_output=True, text=True, check=True).stdout
        with open(auth, "w") as f:
            f.write(line)
        os.chmod(auth, 0o600)
        # Un "par" escucha en PEER_UDP: el agente le manda sus consultas ahi.
        cls.peer = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        cls.peer.bind(("127.0.0.1", PEER_UDP))
        cls.peer.settimeout(8)
        cls.log = open(os.path.join(cls.tmp, "agent.log"), "w")
        cls.proc = subprocess.Popen(
            [sys.executable, AGENT, "--bind", "127.0.0.1", "--port", str(HTTP_PORT), "--token-file", tok,
             "--dashboard-auth-file", auth, "--web-dir", os.path.join(HERE, "..", "web"), "--dry-run",
             "--node-id", "agente-prueba", "--discovery-port", str(AGENT_UDP),
             "--discovery-broadcast-port", str(PEER_UDP), "--discovery-broadcast", "127.0.0.1",
             "--discovery-interval", "5"],
            stdout=cls.log, stderr=subprocess.STDOUT)
        for _ in range(50):
            try:
                urllib.request.urlopen(f"http://127.0.0.1:{HTTP_PORT}/health", timeout=1)
                break
            except OSError:
                time.sleep(0.2)
        cls.client = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        cls.client.bind(("127.0.0.1", 0))
        cls.client.settimeout(1.5)

    @classmethod
    def tearDownClass(cls):
        cls.proc.terminate()
        cls.proc.wait(5)
        cls.log.close()
        for s in (cls.client, cls.peer):
            s.close()

    def ask(self, pkt):
        self.client.sendto(pkt, ("127.0.0.1", AGENT_UDP))
        try:
            return self.client.recvfrom(2048)[0]
        except socket.timeout:
            return None

    def nodes(self):
        req = urllib.request.Request(f"http://127.0.0.1:{HTTP_PORT}/api/nodes", headers={"Authorization": AUTH})
        return json.load(urllib.request.urlopen(req, timeout=2))

    # ------------------------------------------------------------ el agente como respondedor
    def test_01_consulta_valida_recibe_respuesta_firmada(self):
        n = secrets.token_hex(16)
        r = self.ask(pack({"t": "q", "n": n, "from": "esp32"}))
        self.assertIsNotNone(r, "sin respuesta a una consulta valida")
        m = unpack(r)
        self.assertEqual((m["t"], m["n"], m["role"], m["id"]), ("r", n, "agent", "agente-prueba"))
        self.assertEqual((m["ip"], m["port"]), ("127.0.0.1", HTTP_PORT))

    def test_02_firma_invalida_ignorada(self):
        q = {"t": "q", "n": secrets.token_hex(16), "from": "x"}
        self.assertIsNone(self.ask(pack(q, key=b"otra-clave")))
        self.assertIsNone(self.ask(pack(q, key=TOKEN)))  # el token crudo tampoco vale: clave derivada
        good = pack(q)
        self.assertIsNone(self.ask(good[:-2] + b"9}"))  # cuerpo alterado

    def test_03_replay_ignorado(self):
        pkt = pack({"t": "q", "n": secrets.token_hex(16), "from": "esp32"})
        self.assertIsNotNone(self.ask(pkt))
        self.assertIsNone(self.ask(pkt), "respondio dos veces al mismo nonce")

    def test_04_basura_y_paquete_enorme(self):
        for junk in (b"", b"hola", b"PA1 x y", b"PA1 " + b"0" * 64 + b" {}", b"A" * 4000,
                     pack({"t": "q", "n": "corto", "from": "x"}), pack(["no", "dict"])):
            self.assertIsNone(self.ask(junk))
        self.assertIsNotNone(self.ask(pack({"t": "q", "n": secrets.token_hex(16), "from": "x"})),
                             "el agente dejo de responder tras recibir basura")

    def test_05_limite_por_ip(self):
        time.sleep(10.5)  # vaciar la ventana de los tests anteriores
        got = sum(self.ask(pack({"t": "q", "n": secrets.token_hex(16), "from": "x"})) is not None
                  for _ in range(15))
        self.assertLessEqual(got, 10)
        self.assertGreaterEqual(got, 9)

    # ------------------------------------------------------------ el agente como descubridor
    def wait_query(self):
        # Vaciar consultas antiguas acumuladas (su nonce ya caduco) y esperar una nueva.
        self.peer.setblocking(False)
        try:
            while True:
                self.peer.recvfrom(2048)
        except BlockingIOError:
            pass
        self.peer.settimeout(8)
        while True:
            data, src = self.peer.recvfrom(2048)
            m = unpack(data)
            if m.get("t") == "q":
                return m, src

    def test_06_descubre_par_legitimo_y_rechaza_falsos(self):
        q, src = self.wait_query()
        self.assertEqual(q["from"], "agente-prueba")
        n = q["n"]
        fake = [
            pack({"t": "r", "n": n, "role": "agent", "id": "falso-ip", "ip": "192.168.100.66", "port": 1}),
            pack({"t": "r", "n": secrets.token_hex(16), "role": "agent", "id": "falso-nonce", "ip": "127.0.0.1", "port": 1}),
            pack({"t": "r", "n": n, "role": "agent", "id": "falso-firma", "ip": "127.0.0.1", "port": 1}, key=b"x"),
            pack({"t": "r", "n": n, "role": "root", "id": "falso-rol", "ip": "127.0.0.1", "port": 1}),
            pack({"t": "r", "n": n, "role": "agent", "id": "../../etc", "ip": "127.0.0.1", "port": 1}),
            pack({"t": "r", "n": n, "role": "agent", "id": "falso-puerto", "ip": "127.0.0.1", "port": 70000}),
        ]
        good = pack({"t": "r", "n": n, "role": "controller", "id": "power-control", "ip": "127.0.0.1",
                     "port": 80, "model": "ESP32\x07 test",
                     "relays": [{"name": "nas_power", "agent": "openmediavault", "on": True},
                                {"name": "<script>", "agent": "x", "on": True}]})
        for p in fake + [good]:
            self.peer.sendto(p, src)
        time.sleep(0.5)
        nodes = {x["id"]: x for x in self.nodes()["nodes"]}
        self.assertEqual(set(nodes), {"power-control"}, f"nodos aceptados: {set(nodes)}")
        ctl = nodes["power-control"]
        self.assertEqual((ctl["role"], ctl["ip"], ctl["port"], ctl["online"]), ("controller", "127.0.0.1", 80, True))
        self.assertEqual(ctl["model"], "ESP32 test")  # caracteres de control eliminados
        self.assertEqual(ctl["relays"], [{"name": "nas_power", "agent": "openmediavault", "on": True}])

    def test_07_api_nodes_requiere_auth(self):
        with self.assertRaises(urllib.error.HTTPError) as e:
            urllib.request.urlopen(f"http://127.0.0.1:{HTTP_PORT}/api/nodes", timeout=2)
        self.assertEqual(e.exception.code, 401)

    def test_08_respuesta_tardia_rechazada(self):
        q, src = self.wait_query()
        time.sleep(10.5)  # > PENDING_TTL
        self.peer.sendto(pack({"t": "r", "n": q["n"], "role": "agent", "id": "tardio",
                               "ip": "127.0.0.1", "port": 1}), src)
        time.sleep(0.5)
        self.assertNotIn("tardio", {x["id"] for x in self.nodes()["nodes"]})


if __name__ == "__main__":
    unittest.main(verbosity=2)
