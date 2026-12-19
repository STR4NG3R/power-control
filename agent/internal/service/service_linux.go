package service

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	unitPath = "/etc/systemd/system/power-agent.service"
	oldAvahi = "/etc/avahi/services/power-agent.service"
)

func DefaultPaths() Paths {
	// El token mantiene la ruta del agente Python para que una actualizacion lo conserve.
	return Paths{Bin: "/usr/local/bin/power-agent", Token: "/etc/power-agent.token",
		State: "/var/lib/power-agent/nodes.json", Config: "/etc/power-agent.json",
		Auth: "/etc/power-agent.auth"}
}

// quoteSystemd entrecomilla un argumento para ExecStart.
func quoteSystemd(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$")
	return `"` + r.Replace(s) + `"`
}

func unitFile(bin string, args []string) string {
	parts := []string{quoteSystemd(bin), "run"}
	for _, a := range args {
		parts = append(parts, quoteSystemd(a))
	}
	return fmt.Sprintf(`# Generado por "power-agent install". Para cambiar opciones, vuelve a ejecutarlo.
[Unit]
Description=power-agent (WoL, apagado y suspension entre nodos de la LAN)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=3
StateDirectory=power-agent
StateDirectoryMode=0700
NoNewPrivileges=yes
PrivateTmp=yes
ProtectHome=read-only
ProtectSystem=full
Nice=10

[Install]
WantedBy=multi-user.target
`, strings.Join(parts, " "))
}

func Install(o InstallOptions) error {
	if err := RequireAdmin(); err != nil {
		return err
	}
	p := DefaultPaths()
	if err := ensureToken(o); err != nil {
		return err
	}
	_ = runCmd("systemctl", "stop", Name) // liberar el binario y los puertos
	if err := copySelf(p.Bin); err != nil {
		return err
	}
	if err := os.WriteFile(unitPath, []byte(unitFile(p.Bin, []string{"--config=" + o.Config})), 0o644); err != nil {
		return err
	}
	fmt.Println("==> unidad systemd:", unitPath)
	if err := runCmd("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := runCmd("systemctl", "enable", "--now", Name); err != nil {
		return err
	}
	// El anuncio mDNS del agente Python apuntaba al dashboard en la LAN, que ya no existe.
	if err := os.Remove(oldAvahi); err == nil {
		fmt.Println("==> anuncio mDNS antiguo eliminado:", oldAvahi)
	}
	if _, err := os.Stat("/usr/local/bin/power-agent.py"); err == nil {
		fmt.Println("AVISO: queda el agente Python antiguo (/usr/local/bin/power-agent.py y")
		fmt.Println("       /usr/local/share/power-agent/web). Ya no se usa; puedes borrarlo.")
	}
	if out, err := exec.Command("ufw", "status").Output(); err == nil && strings.Contains(string(out), "Status: active") {
		fmt.Printf("AVISO: ufw activo. Abre los puertos en la LAN, p. ej.:\n"+
			"       sudo ufw allow from 192.168.0.0/16 to any port %d proto tcp\n"+
			"       sudo ufw allow from 192.168.0.0/16 to any port %d proto udp\n", o.LANPort, o.DiscPort)
	}
	printDone(o)
	return nil
}

func Uninstall(purge bool) error {
	if err := RequireAdmin(); err != nil {
		return err
	}
	p := DefaultPaths()
	_ = runCmd("systemctl", "disable", "--now", Name)
	_ = os.Remove(unitPath)
	_ = runCmd("systemctl", "daemon-reload")
	_ = os.Remove(p.Bin)
	if purge {
		_ = os.Remove(p.Token)
		_ = os.Remove(p.State)
		_ = os.Remove(p.Config)
		_ = os.Remove(p.Auth)
		_ = os.Remove("/var/lib/power-agent")
	}
	fmt.Println("==> desinstalado")
	return nil
}
