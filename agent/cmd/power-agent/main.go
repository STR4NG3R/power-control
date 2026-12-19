// Command power-agent: agente de energia para Linux, macOS y Windows.
//
//	power-agent run        [opciones]   ejecuta el agente (lo que hace el servicio)
//	power-agent install    [opciones]   instala y arranca el servicio (requiere admin/root)
//	power-agent uninstall  [--purge]    detiene y quita el servicio
//	power-agent wake MAC                envia un paquete magico desde este equipo
//	power-agent gen-token               imprime un token aleatorio nuevo
//	power-agent version
package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"power-control/agent/internal/discovery"
	"power-control/agent/internal/logfile"
	"power-control/agent/internal/metrics"
	"power-control/agent/internal/netutil"
	"power-control/agent/internal/power"
	"power-control/agent/internal/proto"
	"power-control/agent/internal/server"
	"power-control/agent/internal/service"
	"power-control/agent/internal/store"
	"power-control/agent/internal/wol"
	"power-control/agent/internal/wolcfg"
)

var version = "dev" // -ldflags "-X main.version=v1.2.3"

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "run":
		err = run(args)
	case "install":
		err = install(args)
	case "uninstall":
		err = uninstall(args)
	case "passwd":
		err = passwd(args)
	case "wol":
		err = wolCmd(args)
	case "wake":
		err = wake(args)
	case "gen-token":
		fmt.Println(newToken())
	case "version":
		fmt.Println("power-agent", version, runtime.GOOS+"/"+runtime.GOARCH)
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "comando desconocido: %s\n\n", cmd)
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `power-agent: encendido (WoL), apagado y suspension entre equipos de la LAN.

Uso:
  power-agent run [opciones]        ejecuta el agente (lo que hace el servicio)
  power-agent install [opciones]    instala y arranca el servicio (root / administrador)
  power-agent uninstall [--purge]   quita el servicio (--purge borra token, usuario y nodos)
  power-agent passwd [--user NOMBRE] crea o cambia el usuario y la contrasena del dashboard
  power-agent wol [enable]          comprueba si este equipo soporta Wake-on-LAN, o lo activa
  power-agent wake MAC              envia un paquete magico desde este equipo
  power-agent gen-token             imprime un token nuevo
  power-agent version

Opciones de run/install: power-agent run -h
`)
}

func newToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

var invalidID = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func defaultNodeID() string {
	h, _ := os.Hostname()
	h = strings.TrimSuffix(h, ".local")
	h = strings.Trim(invalidID.ReplaceAllString(h, "-"), "-.")
	if len(h) > 63 {
		h = h[:63]
	}
	if h == "" {
		h = "node"
	}
	return h
}

type runOpts struct {
	fs            *flag.FlagSet
	tokenFile     *string
	stateFile     *string
	nodeID        *string
	lanPort       *int
	localPort     *int
	discPort      *int
	discBcastPort *int
	discInterval  *time.Duration
	actions       *string
	dryRun        *bool
	metricsEvery  *time.Duration
	logLevel      *string
	logFile       *string
	config        *string
	authFile      *string
	noAuth        *bool
	wolKeep       *bool
	targets       multiFlag
	lanCIDRs      multiFlag
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func newRunFlags(name string) *runOpts {
	p := service.DefaultPaths()
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	o := &runOpts{fs: fs}
	o.tokenFile = fs.String("token-file", p.Token, "archivo con el token compartido (= agent_token del ESP32)")
	o.stateFile = fs.String("state-file", p.State, "archivo donde se guardan los nodos conocidos")
	o.nodeID = fs.String("node-id", defaultNodeID(), "nombre de este nodo (el ESP32 lo usa como 'agent')")
	o.lanPort = fs.Int("lan-port", 8765, "puerto TCP de la API entre nodos (LAN)")
	o.localPort = fs.Int("local-port", 8770, "puerto del dashboard y la API local (solo 127.0.0.1)")
	o.discPort = fs.Int("discovery-port", 8766, "puerto UDP de descubrimiento")
	o.discBcastPort = fs.Int("discovery-broadcast-port", 0, "puerto destino de las consultas (por defecto = discovery-port)")
	o.discInterval = fs.Duration("discovery-interval", 30*time.Second, "intervalo entre consultas de descubrimiento")
	o.actions = fs.String("actions", "shutdown,suspend", "acciones que otros nodos pueden pedir aqui: shutdown, suspend")
	o.dryRun = fs.Bool("dry-run", false, "no apaga ni suspende; solo lo registra")
	o.metricsEvery = fs.Duration("metrics-interval", 2*time.Second, "intervalo de muestreo del dashboard")
	o.logLevel = fs.String("log-level", "info", "debug | info | warn | error")
	o.logFile = fs.String("log-file", "", "archivo de log con rotacion a 5 MiB (vacio = solo stderr)")
	o.authFile = fs.String("auth-file", p.Auth, "usuario y contrasena del dashboard (crealo con 'power-agent passwd')")
	o.wolKeep = fs.Bool("wol-keep", false, "reactivar Wake-on-LAN al arrancar y si se desactiva (lo pone 'wol enable')")
	o.noAuth = fs.Bool("no-auth", false, "dashboard sin usuario ni contrasena (solo para pruebas)")
	o.config = fs.String("config", p.Config, "opciones guardadas por 'install' (las de la linea de comandos mandan; vacio = no leer)")
	fs.Var(&o.targets, "discovery-target", "IP a la que enviar las consultas (repetible; por defecto, el broadcast de cada LAN)")
	fs.Var(&o.lanCIDRs, "lan-cidr", "red adicional considerada LAN, p. ej. 10.8.0.0/24 (repetible)")
	return o
}

func (o *runOpts) parseActions() ([]string, error) {
	var out []string
	for _, a := range strings.Split(*o.actions, ",") {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if !power.Valid(a) {
			return nil, fmt.Errorf("--actions: accion desconocida %q (usa shutdown, suspend)", a)
		}
		if !contains(out, a) {
			out = append(out, a)
		}
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

func (o *runOpts) validate() error {
	if !proto.IDRE.MatchString(*o.nodeID) {
		return fmt.Errorf("--node-id invalido: %q (letras, numeros, '.', '_' y '-'; max. 63)", *o.nodeID)
	}
	for _, p := range []int{*o.lanPort, *o.localPort, *o.discPort} {
		if p < 1 || p > 65535 {
			return fmt.Errorf("puerto invalido: %d", p)
		}
	}
	if _, err := o.parseActions(); err != nil {
		return err
	}
	for _, c := range o.lanCIDRs {
		if _, _, err := net.ParseCIDR(c); err != nil {
			return fmt.Errorf("--lan-cidr %q: %w", c, err)
		}
	}
	return nil
}

func run(args []string) error {
	o := newRunFlags("run")
	if err := o.fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *o.config != "" {
		cfg, err := loadConfig(*o.config)
		// La ruta por defecto puede no ser legible sin root (pruebas a mano): se ignora.
		if errors.Is(err, os.ErrPermission) && !visited(o.fs)["config"] {
			cfg, err = Config{}, nil
		}
		if err != nil {
			return err
		}
		if err := applyConfig(o.fs, cfg, visited(o.fs)); err != nil {
			return fmt.Errorf("%s: %w", *o.config, err)
		}
	}
	if err := o.validate(); err != nil {
		return err
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*o.logLevel)); err != nil {
		return fmt.Errorf("--log-level: %w", err)
	}
	var out io.Writer = os.Stderr
	if *o.logFile != "" {
		lf, err := logfile.Open(*o.logFile, logfile.DefaultMax)
		if err != nil {
			return fmt.Errorf("--log-file: %w", err)
		}
		defer lf.Close()
		out = lf
		// En una consola, ademas a la pantalla. Como servicio, stderr no va a ningun
		// sitio util (Windows) o duplicaria el log sin rotar (launchd).
		if term.IsTerminal(int(os.Stderr.Fd())) {
			out = io.MultiWriter(lf, os.Stderr)
		}
	}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: lvl}))
	slog.SetDefault(log)

	token, err := service.LoadToken(*o.tokenFile)
	if err != nil {
		return err
	}
	for _, c := range o.lanCIDRs {
		_, n, _ := net.ParseCIDR(c)
		netutil.ExtraLANs = append(netutil.ExtraLANs, netutil.LAN{Iface: "extra", IP: n.IP, Net: n,
			Broadcast: lastAddr(n)})
	}
	st, err := store.Open(*o.stateFile)
	if err != nil {
		log.Warn("no se pudo leer la lista de nodos; empiezo vacia", "file", *o.stateFile, "err", err)
		st, _ = store.Open("")
	}
	actions, _ := o.parseActions()
	col := metrics.New(*o.metricsEvery, 12)
	col.Log = log
	col.Start()
	static := col.StaticInfo()
	keys := proto.DeriveKeys(token)
	wolMon := &wolcfg.Monitor{Keep: *o.wolKeep, Log: log.Info}
	go wolMon.Start()
	self := discovery.Self{ID: *o.nodeID, HTTPPort: *o.lanPort, Model: firstNonEmpty(static.Model, static.Hostname),
		OS: runtime.GOOS, Actions: actions, WoL: wolMon.State}

	disc := &discovery.Discovery{Key: keys.Discovery, Self: self, Port: *o.discPort,
		BroadcastPort: *o.discBcastPort, Interval: max(5*time.Second, *o.discInterval), Store: st, Log: log}
	if len(o.targets) > 0 {
		t := append([]string(nil), o.targets...)
		disc.Targets = func() []string { return t }
	}
	if err := disc.Start(); err != nil {
		return fmt.Errorf("descubrimiento UDP :%d: %w", *o.discPort, err)
	}

	srv := &server.Server{Self: self, Token: token, Keys: keys, Store: st, Disc: disc, Metrics: col,
		Power: &power.Executor{DryRun: *o.dryRun, Delay: 2 * time.Second, Log: log}, LocalPort: *o.localPort, Log: log,
		NoAuth: *o.noAuth, WoL: wolMon}
	if cfgPath := *o.config; cfgPath != "" {
		srv.OnWoLEnabled = func() {
			if err := setConfigKey(cfgPath, "wol-keep", "true"); err != nil {
				log.Warn("no se pudo guardar wol-keep", "err", err)
			}
		}
	}
	if *o.noAuth {
		log.Warn("dashboard SIN usuario ni contrasena (--no-auth)")
	} else {
		srv.Sessions = &server.Sessions{Path: *o.authFile}
		if ok, err := srv.Sessions.Configured(); err != nil {
			log.Error("credenciales del dashboard invalidas", "file", *o.authFile, "err", err)
		} else if !ok {
			log.Warn("aun no hay usuario del dashboard: ejecuta 'power-agent passwd' como administrador")
		}
	}
	log.Info("power-agent", "version", version, "node", self.ID, "actions", strings.Join(actions, ","),
		"dry_run", *o.dryRun, "lans", lanSummary())

	srv.StartLiveness()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe(":"+strconv.Itoa(*o.lanPort), server.LocalAddrs(*o.localPort)) }()
	err = service.Wait(errc)
	_ = st.Flush()
	log.Info("detenido", "err", err)
	return err
}

func lastAddr(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	if ip == nil {
		return nil
	}
	out := make(net.IP, 4)
	for i := range out {
		out[i] = ip[i] | ^n.Mask[len(n.Mask)-4+i]
	}
	return out
}

func lanSummary() string {
	var parts []string
	for _, l := range netutil.LANs() {
		parts = append(parts, l.Iface+"="+l.Net.String())
	}
	if parts == nil {
		return "(ninguna: ¿sin red local?)"
	}
	return strings.Join(parts, " ")
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func wake(args []string) error {
	if len(args) != 1 {
		return errors.New("uso: power-agent wake AA:BB:CC:DD:EE:FF")
	}
	hw, err := wol.ParseMAC(args[0])
	if err != nil {
		return err
	}
	bc := netutil.Broadcasts()
	if err := wol.Send(hw, bc); err != nil {
		return err
	}
	fmt.Printf("paquete magico enviado a %s via %s\n", hw, strings.Join(bc, ", "))
	return nil
}

func install(args []string) error {
	o := newRunFlags("install")
	tokenSrc := o.fs.String("token-from", "", "copia el token desde este archivo (si no, lo pide por stdin si falta)")
	rotate := o.fs.Bool("rotate-token", false, "reemplaza el token existente")
	reset := o.fs.Bool("reset-options", false, "olvida las opciones guardadas y empieza de los valores por defecto")
	if err := o.fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if o.fs.NArg() > 0 {
		return fmt.Errorf("argumento inesperado: %q", o.fs.Arg(0))
	}
	if err := service.RequireAdmin(); err != nil {
		return err
	}
	cfgPath := service.DefaultPaths().Config
	old := Config{}
	if !*reset {
		var err error
		if old, err = loadConfig(cfgPath); err != nil {
			return fmt.Errorf("%w (usa --reset-options para empezar de cero)", err)
		}
	}
	// Se guardan las opciones anteriores con las de esta ejecucion encima.
	cfg := mergeConfig(old, o.fs)
	// Windows y macOS: log propio con rotacion (el servicio no guarda stderr util).
	if p := service.DefaultPaths().Log; p != "" {
		if _, ok := cfg["log-file"]; !ok {
			cfg["log-file"] = p
		}
	}

	// Comprobar la configuracion final tal como la leera "run".
	eff := newRunFlags("run")
	if err := applyConfig(eff.fs, cfg, nil); err != nil {
		return err
	}
	if err := eff.validate(); err != nil {
		return err
	}
	// Primer arranque: crear el usuario del dashboard.
	if !*eff.noAuth {
		if _, err := os.Stat(*eff.authFile); errors.Is(err, os.ErrNotExist) {
			if term.IsTerminal(int(os.Stdin.Fd())) {
				fmt.Println("==> crea el usuario del dashboard (http://127.0.0.1:" + strconv.Itoa(*eff.localPort) + "/)")
				if err := setPassword(*eff.authFile, ""); err != nil {
					return err
				}
				fmt.Println("==> usuario del dashboard creado:", *eff.authFile)
			} else {
				fmt.Println("AVISO: sin terminal, no se creo el usuario del dashboard.")
				fmt.Println("       Crealo despues con: power-agent passwd")
			}
		}
	}
	// Wake-on-LAN: comprobar, ofrecer activarlo o avisar si no hay soporte.
	st := wolcfg.Check()
	fmt.Println()
	printWoL(os.Stdout, st)
	switch st.State {
	case wolcfg.Off:
		if askYes("¿Activar Wake-on-LAN en este equipo?") {
			if _, done, err := wolcfg.Enable(); err != nil {
				fmt.Println("AVISO: no se pudo activar del todo:", err)
			} else {
				for _, d := range done {
					fmt.Println("==>", d)
				}
				cfg["wol-keep"] = "true"
			}
		} else {
			fmt.Println("    Puedes activarlo despues con: power-agent wol enable")
		}
	case wolcfg.Unsupported:
		fmt.Println("AVISO: este equipo no se podra encender por red. Puede apagarse o suspenderse,")
		fmt.Println("       pero para volver a encenderlo hara falta el boton (o el rele del ESP32).")
	}
	fmt.Println()
	if err := saveConfig(cfgPath, cfg); err != nil {
		return err
	}
	fmt.Println("==> opciones guardadas en", cfgPath+":", describe(cfg))
	return service.Install(service.InstallOptions{Config: cfgPath, TokenFile: *eff.tokenFile,
		TokenFrom: *tokenSrc, Rotate: *rotate, LANPort: *eff.lanPort, DiscPort: *eff.discPort, LocalPort: *eff.localPort})
}

func uninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	purge := fs.Bool("purge", false, "borra tambien el token y la lista de nodos")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	return service.Uninstall(*purge)
}
