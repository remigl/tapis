// Command tapis turns a phone into a trackpad and keyboard for this computer,
// via Tailscale only.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"image/png"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/remigl/tapis/internal/focus"
	"github.com/remigl/tapis/internal/input"
	"github.com/remigl/tapis/internal/lockscreen"
	"github.com/remigl/tapis/internal/media"
	"github.com/remigl/tapis/internal/qr"
	"github.com/remigl/tapis/internal/server"
	"github.com/remigl/tapis/internal/store"
	"github.com/remigl/tapis/internal/system"
	_ "github.com/remigl/tapis/internal/winsec" // Windows: load DLLs from System32 only
	"github.com/remigl/tapis/web"
)

var version = "dev"

const (
	helpURL   = "https://github.com/remigl/tapis/blob/main/TROUBLESHOOTING.md"
	helpURLFR = "https://github.com/remigl/tapis/blob/main/DEPANNAGE.md"
)

func defaultDir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "tapis")
}

func usage() {
	fmt.Fprintf(os.Stderr, `Tapis %s - use your phone as a trackpad and keyboard (Tailscale uniquement)

Usage:
  tapis [flags]          start the server
  tapis devices          list paired phones
  tapis revoke <id|all>  unpair a phone (or all of them)
  tapis version          print the version

Flags:
`, version)
	flag.PrintDefaults()
}

func main() {
	// Internal modes of the Windows lock-screen helper (see internal/lockscreen).
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--lockscreen-service":
			lockscreen.RunService()
			return
		case "--lockscreen-agent":
			lockscreen.RunAgent()
			return
		}
	}
	port := flag.Int("port", 47800, "TCP port to listen on")
	dir := flag.String("config", defaultDir(), "configuration directory")
	layout := flag.String("layout", "auto", "keyboard layout of this computer, Linux only ("+strings.Join(input.LayoutNames(), ", ")+")")
	pair := flag.Bool("pair", false, "show a pairing QR code at startup even if phones are already paired")
	dry := flag.Bool("dry-run", false, "test without injection or recording")
	noSmooth := flag.Bool("no-smooth", false, "disable pointer motion smoothing")
	noFW := flag.Bool("no-firewall", false, "do not configure Windows Firewall automatically")
	forceConsole := flag.Bool("console", false, "Windows: run in this console instead of the notification area")
	flag.Usage = usage
	if len(os.Args) > 1 {
		attachConsole() // Windows GUI build started from a terminal: print there
	}
	flag.Parse()

	switch flag.Arg(0) {
	case "":
	case "version":
		fmt.Println("tapis", version, runtime.GOOS+"/"+runtime.GOARCH)
		return
	case "devices":
		listDevices(*dir)
		return
	case "revoke":
		revoke(*dir, flag.Arg(1))
		return
	default:
		usage()
		os.Exit(2)
	}

	// On Windows, Tapis normally lives in the notification area; it uses
	// this console only when started from a terminal (or with --console).
	gui := guiAvailable() && !interactive() && !*forceConsole
	if gui && alreadyRunning() {
		return
	}
	var out io.Writer = os.Stdout
	if gui || stdoutDiscarded() { // e.g. started from the desktop: nothing would see the output
		out = openLog(*dir)
	}
	logger := log.New(out, "", log.Ldate|log.Ltime)
	fail := func(err error) {
		if gui {
			guiError(err)
		} else {
			fmt.Fprintln(os.Stderr, "error:", err)
			fmt.Fprintln(os.Stderr, "Help:", helpURL)
			pauseIfDoubleClicked()
		}
		os.Exit(1)
	}
	var inj input.Injector
	if *dry {
		inj = &input.Logger{W: io.Discard}
	} else {
		var err error
		if inj, err = input.New(input.Options{Layout: *layout}); err != nil {
			fail(err)
		}
	}
	if !*dry {
		inj = lockscreen.Wrap(inj, logger)
	} // type on the Windows lock screen when the helper is installed
	defer inj.Close()

	cfg := server.Config{Port: *port, Dir: *dir, Injector: inj, Web: web.FS(), Log: logger,
		Smooth: !*noSmooth, OnPairingUsed: func() { removeQR(*dir) }}
	if p := focus.New(); p != nil {
		cfg.Focus = p
	}
	if *dry {
		cfg.SystemAction = func(a system.Action) error { fmt.Println("[system]", a); return nil }
		if os.Getenv("TAPIS_DRYRUN_FOCUS") != "" { // test hook: pretend a text field is focused
			cfg.Focus = fakeFocus{}
		}
		cfg.MediaWatch = func(ctx context.Context, fn func(media.Info)) {
			fn(media.Info{Title: "Big Buck Bunny (demo)", Artist: "Blender Foundation", App: "Chrome", Playing: true})
		}
	}
	// New phones must be approved on this computer when someone is there
	// to answer (a console, or a dialog box in the Windows tray mode).
	switch {
	case gui:
		cfg.ConfirmPairing = guiConfirm
	case interactive():
		cfg.ConfirmPairing = approvals.ask
	default:
		cfg.ConfirmPairing = desktopConfirm // Linux without a terminal: a dialog box
	}

	var srvRef *server.Server
	cfg.OnAddressChanged = func() {
		if srvRef == nil {
			return
		}
		removeQR(*dir)
		if gui {
			guiAddressChanged(srvRef.URLs())
		} else {
			fmt.Println(srvRef.Status(), strings.Join(srvRef.URLs(), " "))
			if len(srvRef.URLs()) != 0 && interactive() {
				devices, _ := srvRef.Store.List()
				if !hasBound(devices) || *pair {
					showPairing(srvRef, *dir)
				}
			}
		}
		trayRefresh()
	}
	cfg.OnSessionsChanged = func() {
		trayRefresh()
		if len(srvRef.Connected()) > 0 {
			notifyConnected()
		}
	}
	if gui {
		cfg.OnPairingUsed = guiPairingUsed
	}
	srv, err := server.New(cfg)
	if err != nil {
		fail(err)
	}
	srvRef = srv
	removeQR(*dir)
	if gui {
		runGUI(srv, logger, *port, *dir, *pair, *noFW)
		return
	}

	fmt.Println("Tapis", version, "· En attente de Tailscale")
	fmt.Println("p = QR code, d = appareils, r <id> = révoquer, pause, reprise, stop, q = quitter")
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	startTray(srv, logger, *dir, cancel) // Linux: icon in the system tray, when available
	defer removeQR(*dir)
	go console(ctx, cancel, srv, *dir)

	if err := srv.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		fmt.Fprintln(os.Stderr, "Help:", helpURL)
		pauseIfDoubleClicked()
		os.Exit(1)
	}
}

func showPairing(srv *server.Server, dir string) {
	urls := srv.NewPairing()
	if len(urls) == 0 {
		fmt.Println(srv.Status())
		return
	}
	code, err := qr.Encode(urls[0])
	if err != nil {
		fmt.Println("Adresse trop longue pour le QR code")
		return
	}
	fmt.Println("Scannez ce QR code avec votre téléphone.")
	fmt.Println()
	if interactive() {
		fmt.Print(code.Terminal())
	}
	fmt.Println()
	pngPath := filepath.Join(dir, "pairing-qr.png")
	if f, err := os.OpenFile(pngPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		png.Encode(f, code.Image(8))
		f.Close()
		fmt.Println("  QR image:", pngPath)
		// The image holds a secret: delete it once the code has expired.
		time.AfterFunc(5*time.Minute+time.Second, func() { removeQR(dir) })
	}
	fmt.Println("Code valable 5 minutes. Vérifiez les six chiffres avant de confirmer sur le PC.")
}

func console(ctx context.Context, cancel func(), srv *server.Server, dir string) {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		if approvals.answer(sc.Text()) {
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "pause":
			srv.Pause(true)
		case "reprise":
			srv.Pause(false)
		case "stop":
			srv.Disconnect("")
		case "p", "pair":
			showPairing(srv, dir)
		case "d", "devices":
			listDevices(dir)
			if s := srv.Sessions(); len(s) > 0 {
				fmt.Println("Connectés", strings.Join(s, ", "))
			}
		case "r", "revoke":
			if len(f) < 2 {
				fmt.Println("usage: r <id|all>")
				continue
			}
			devs, _ := srv.Store.List()
			revoke(dir, f[1])
			for _, d := range devs {
				if f[1] == "all" || d.ID == f[1] {
					srv.Disconnect(d.ID)
				}
			}
		case "q", "quit", "exit":
			cancel()
			return
		default:
			fmt.Println("p = QR, d = appareils, r <id> = révoquer, q = quitter")
		}
	}
}

func listDevices(dir string) {
	st, err := store.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return
	}
	devs, err := st.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return
	}
	if len(devs) == 0 {
		fmt.Println("Aucun téléphone appairé.")
		return
	}
	fmt.Printf("%-10s %-28s %-17s %s\n", "ID", "NAME", "PAIRED", "LAST SEEN")
	for _, d := range devs {
		seen := "never"
		if !d.LastSeen.IsZero() {
			seen = d.LastSeen.Local().Format(time.DateTime)
		}
		fmt.Printf("%-10s %-28s %-17s %s\n", d.ID, d.Name, d.Created.Local().Format("2006-01-02 15:04"), seen)
	}
}

func revoke(dir, id string) {
	st, err := store.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return
	}
	if id == "" {
		fmt.Println("usage: tapis revoke <id|all>")
		return
	}
	if id == "all" {
		if err := st.RevokeAll(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return
		}
		fmt.Println("Tous les téléphones ont été révoqués.")
		return
	}
	ok, err := st.Revoke(id)
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "error:", err)
	case !ok:
		fmt.Println("Identifiant inconnu", id)
	default:
		fmt.Println("Téléphone", id, "révoqué.")
	}
}

func removeQR(dir string) { os.Remove(filepath.Join(dir, "pairing-qr.png")) }

// approvals lets the console answer pairing requests.
var approvals approver

type approver struct {
	mu      sync.Mutex
	pending chan bool
}

func (a *approver) ask(name, ip, code string) bool {
	ch := make(chan bool, 1)
	a.mu.Lock()
	if a.pending != nil { // one request at a time
		a.mu.Unlock()
		return false
	}
	a.pending = ch
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.pending = nil; a.mu.Unlock() }()
	fmt.Printf("\n>>> Demande d’appairage de %q (%s).\n>>> Vérifiez sur le téléphone le code %s %s.\n>>> Autoriser ? Tapez o (oui) ou n (non), puis Entrée. ", name, ip, code[:3], code[3:])
	select {
	case ok := <-ch:
		return ok
	case <-time.After(60 * time.Second):
		fmt.Println("\n>>> Délai dépassé, appairage refusé.")
		return false
	}
}

// answer consumes a console line if a pairing request is waiting.
func (a *approver) answer(line string) bool {
	a.mu.Lock()
	ch := a.pending
	a.mu.Unlock()
	if ch == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "o", "oui":
		ch <- true
		fmt.Println(">>> Téléphone autorisé.")
	case "n", "no", "non":
		ch <- false
		fmt.Println(">>> Téléphone refusé.")
	default:
		fmt.Print(">>> Tapez o (oui) ou n (non), puis Entrée. ")
		return true
	}
	a.mu.Lock()
	a.pending = nil
	a.mu.Unlock()
	return true
}

type fakeFocus struct{}

// Editable (test hook): TAPIS_DRYRUN_FOCUS names a file containing "1"
// when a text field has the focus; any other value means "always".
func (fakeFocus) Editable(bool) bool {
	if b, err := os.ReadFile(os.Getenv("TAPIS_DRYRUN_FOCUS")); err == nil {
		return strings.TrimSpace(string(b)) == "1"
	}
	return true
}
func (fakeFocus) Close() {}

func hasBound(ds []store.Device) bool {
	for _, d := range ds {
		if d.Node != "" {
			return true
		}
	}
	return false
}
