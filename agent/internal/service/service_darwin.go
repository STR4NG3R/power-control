package service

import (
	"encoding/xml"
	"fmt"
	"os"
	"strings"
)

const (
	label      = "com.power-control.agent"
	plistPath  = "/Library/LaunchDaemons/" + label + ".plist"
	supportDir = "/Library/Application Support/power-agent"
	fwTool     = "/usr/libexec/ApplicationFirewall/socketfilterfw"
)

func DefaultPaths() Paths {
	return Paths{Bin: "/usr/local/bin/power-agent", Token: supportDir + "/token", State: supportDir + "/nodes.json",
		Config: supportDir + "/config.json", Auth: supportDir + "/auth", Log: "/var/log/power-agent.log"}
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func plist(bin string, args []string) string {
	var pa strings.Builder
	for _, a := range append([]string{bin, "run"}, args...) {
		pa.WriteString("    <string>" + xmlEscape(a) + "</string>\n")
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Generado por "power-agent install". Para cambiar opciones, vuelve a ejecutarlo. -->
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/var/log/power-agent.stderr.log</string>
  <key>StandardOutPath</key><string>/var/log/power-agent.stderr.log</string>
</dict>
</plist>
`, label, pa.String())
}

func Install(o InstallOptions) error {
	if err := RequireAdmin(); err != nil {
		return err
	}
	p := DefaultPaths()
	if err := os.MkdirAll(supportDir, 0o700); err != nil {
		return err
	}
	if err := ensureToken(o); err != nil {
		return err
	}
	_ = runCmd("launchctl", "bootout", "system/"+label)
	if err := copySelf(p.Bin); err != nil {
		return err
	}
	if err := os.WriteFile(plistPath, []byte(plist(p.Bin, []string{"--config=" + o.Config})), 0o644); err != nil {
		return err
	}
	fmt.Println("==> LaunchDaemon:", plistPath)
	// El firewall de macOS bloquea por aplicacion: permitir este binario.
	if _, err := os.Stat(fwTool); err == nil {
		_ = runCmd(fwTool, "--add", p.Bin)
		_ = runCmd(fwTool, "--unblockapp", p.Bin)
	}
	if err := runCmd("launchctl", "bootstrap", "system", plistPath); err != nil {
		return err
	}
	fmt.Println("    Para despertar por red: sudo pmset -a womp 1  (solo Ethernet, desde reposo)")
	printDone(o)
	return nil
}

func Uninstall(purge bool) error {
	if err := RequireAdmin(); err != nil {
		return err
	}
	p := DefaultPaths()
	_ = runCmd("launchctl", "bootout", "system/"+label)
	_ = os.Remove(plistPath)
	if _, err := os.Stat(fwTool); err == nil {
		_ = runCmd(fwTool, "--remove", p.Bin)
	}
	_ = os.Remove(p.Bin)
	if purge {
		_ = os.RemoveAll(supportDir)
		_ = os.Remove(p.Log)
		_ = os.Remove(p.Log + ".1")
		_ = os.Remove("/var/log/power-agent.stderr.log")
	}
	fmt.Println("==> desinstalado")
	return nil
}
