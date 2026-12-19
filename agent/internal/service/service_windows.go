package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const ruleName = "power-agent"

func programData() string {
	if v := os.Getenv("ProgramData"); v != "" {
		return v
	}
	return `C:\ProgramData`
}

func programFiles() string {
	if v := os.Getenv("ProgramFiles"); v != "" {
		return v
	}
	return `C:\Program Files`
}

func DefaultPaths() Paths {
	d := filepath.Join(programData(), "power-agent")
	return Paths{Bin: filepath.Join(programFiles(), "power-agent", "power-agent.exe"),
		Token: filepath.Join(d, "token"), State: filepath.Join(d, "nodes.json"),
		Config: filepath.Join(d, "config.json"), Auth: filepath.Join(d, "auth"), Log: filepath.Join(d, "power-agent.log")}
}

// En Windows los permisos los da la ACL que pone WritePrivate (icacls).
func checkPrivate(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no puedo leer el token (%s): %w; instala con 'power-agent install'", path, err)
	}
	return nil
}

// WritePrivate escribe el archivo y deja su ACL solo para SYSTEM y Administradores.
func WritePrivate(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return runCmd("icacls", path, "/inheritance:r", "/grant:r", "*S-1-5-18:F", "*S-1-5-32-544:F")
}

func RequireAdmin() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("ejecuta desde una consola de administrador")
	}
	return nil
}

func runCmd(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v: %w: %s", name, args, err, out)
	}
	return nil
}

// Wait bloquea hasta que el servicio reciba Stop (o Ctrl+C en consola) o errc devuelva algo.
func Wait(errc <-chan error) error {
	isSvc, err := svc.IsWindowsService()
	if err != nil || !isSvc {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		select {
		case err := <-errc:
			return err
		case <-sig:
			return nil
		}
	}
	h := &handler{errc: errc}
	if err := svc.Run(Name, h); err != nil {
		return err
	}
	return h.err
}

type handler struct {
	errc <-chan error
	err  error
}

func (h *handler) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-h.errc:
			h.err = err
			st <- svc.Status{State: svc.StopPending}
			return false, 1
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				st <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending}
				return false, 0
			}
		}
	}
}

func stopService(s *mgr.Service) {
	status, err := s.Control(svc.Stop)
	if err != nil {
		return
	}
	for i := 0; i < 20 && status.State != svc.Stopped; i++ {
		time.Sleep(500 * time.Millisecond)
		if status, err = s.Query(); err != nil {
			return
		}
	}
}

func Install(o InstallOptions) error {
	if err := RequireAdmin(); err != nil {
		return err
	}
	p := DefaultPaths()
	if err := os.MkdirAll(filepath.Dir(p.Token), 0o755); err != nil {
		return err
	}
	if err := ensureToken(o); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	args := []string{"run", "--config=" + o.Config}

	if s, err := m.OpenService(Name); err == nil {
		stopService(s)
		if err := s.Delete(); err != nil {
			s.Close()
			return fmt.Errorf("no se pudo reemplazar el servicio existente: %w", err)
		}
		s.Close()
		time.Sleep(time.Second) // el SCM tarda en soltar el servicio borrado
	}
	if err := copySelf(p.Bin); err != nil {
		return err
	}
	s, err := m.CreateService(Name, p.Bin, mgr.Config{
		DisplayName: "power-agent",
		Description: "WoL, apagado y suspension entre nodos de la LAN",
		StartType:   mgr.StartAutomatic,
	}, args...)
	if err != nil {
		return err
	}
	defer s.Close()
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 86400)
	fmt.Println("==> servicio de Windows creado:", Name)

	_ = runCmd("netsh", "advfirewall", "firewall", "delete", "rule", "name="+ruleName)
	if err := runCmd("netsh", "advfirewall", "firewall", "add", "rule", "name="+ruleName, "dir=in",
		"action=allow", "program="+p.Bin, "enable=yes", "profile=private,domain"); err != nil {
		fmt.Println("AVISO: no se pudo crear la regla de firewall:", err)
	} else {
		fmt.Println("==> regla de firewall (redes privadas/dominio):", ruleName)
	}
	if err := s.Start(); err != nil {
		return err
	}
	fmt.Println("    Si tu red Wi-Fi/Ethernet esta marcada como 'Publica', cambiala a 'Privada'.")
	printDone(o)
	return nil
}

func Uninstall(purge bool) error {
	if err := RequireAdmin(); err != nil {
		return err
	}
	p := DefaultPaths()
	if m, err := mgr.Connect(); err == nil {
		if s, err := m.OpenService(Name); err == nil {
			stopService(s)
			_ = s.Delete()
			s.Close()
		}
		m.Disconnect()
	}
	_ = runCmd("netsh", "advfirewall", "firewall", "delete", "rule", "name="+ruleName)
	_ = os.Remove(p.Bin)
	_ = os.Remove(filepath.Dir(p.Bin))
	if purge {
		_ = os.RemoveAll(filepath.Dir(p.Token))
	}
	fmt.Println("==> desinstalado")
	return nil
}
