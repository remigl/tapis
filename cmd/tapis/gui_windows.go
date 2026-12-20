//go:build windows

package main

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"time"

	"github.com/remigl/tapis/internal/lockscreen"
	"github.com/remigl/tapis/internal/qr"
	"github.com/remigl/tapis/internal/server"
	"github.com/remigl/tapis/internal/winui"
	"os/exec"
	"strings"
	"syscall"
)

var french = true

func tr(fr, en string) string {
	if french {
		return fr
	}
	return en
}

func guiAvailable() bool { return true }

// alreadyRunning asks a running Tapis to show its QR code, and reports
// whether one was running.
func alreadyRunning() bool { return winui.SignalRunningInstance() }

func guiError(err error) {
	winui.MessageBox("Tapis", fmt.Sprintf("%s\n\n%v\n\n%s\n%s", tr("Tapis ne peut pas démarrer :", "Tapis cannot start:"),
		err, tr("Aide :", "Help:"), helpURL), false, true)
}

func guiConfirm(name, ip, code string) bool {
	return winui.MessageBox("Tapis", fmt.Sprintf(tr(
		"Le téléphone « %s » (%s) veut contrôler cet ordinateur.\n\nVérifie que ton téléphone affiche le code :\n\n        %s %s\n\nSi le code est différent, ou si tu n'es pas en train d'appairer ton téléphone, réponds Non.\n\nL'autoriser ?",
		"The phone \"%s\" (%s) wants to control this computer.\n\nCheck that your phone shows the code:\n\n        %s %s\n\nIf the code is different, or if you are not pairing your phone right now, answer No.\n\nAllow it?"), name, ip, code[:3], code[3:]), true, false)
}

func guiPairingUsed() { winui.CloseQR() }

func guiAddressChanged(urls []string) {
	if len(urls) == 0 {
		return
	}
	winui.Notify("Tapis", tr("Le réseau a changé. Nouvelle adresse : ", "The network changed. New address: ")+urls[0]+
		tr("\nClique sur l'icône pour afficher le QR code.", "\nClick the icon to show the QR code."))
}

func lockscreenEnabled() bool { return lockscreen.Installed() }

func setLockscreen(on bool) error {
	if !on {
		if err := lockscreen.Uninstall(); err != nil {
			return err
		}
		winui.MessageBox("Tapis", tr("L'assistant de l'écran de verrouillage a été retiré.", "The lock-screen helper was removed."), false, false)
		return nil
	}
	if !winui.MessageBox("Tapis", tr(
		"Pour taper ton code PIN ou ton mot de passe sur l'écran de verrouillage depuis le téléphone, Tapis doit installer un petit assistant système.\n\n"+
			"• Il n'agit que lorsque la session est verrouillée (jamais sur les demandes d'administrateur).\n"+
			"• Seul ton compte peut lui parler, et il n'accède pas au réseau.\n"+
			"• Il est installé dans Program Files et se retire depuis ce même menu.\n\n"+
			"Windows va demander l'autorisation administrateur. Continuer ?",
		"To type your PIN or password on the lock screen from the phone, Tapis needs to install a small system helper.\n\n"+
			"• It only acts while the session is locked (never on administrator prompts).\n"+
			"• Only your account can talk to it, and it has no network access.\n"+
			"• It is installed in Program Files and can be removed from this same menu.\n\n"+
			"Windows will ask for administrator permission. Continue?"), true, false) {
		return nil
	}
	if err := lockscreen.Install(); err != nil {
		return err
	}
	winui.MessageBox("Tapis", tr("C'est prêt : tu peux maintenant taper ton code sur l'écran de verrouillage depuis le téléphone.",
		"Done: you can now type your code on the lock screen from the phone."), false, false)
	return nil
}

func runGUI(srv *server.Server, logger *log.Logger, port int, dir string, pair, noFW bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	winui.RefreshAutostart()

	newPairing := func() winui.Pairing {
		urls := srv.NewPairing()
		if len(urls) == 0 {
			return winui.Pairing{URL: srv.Status()}
		}
		code, _ := qr.Encode(urls[0])
		logger.Printf("new pairing code shown")
		return winui.Pairing{URL: strings.Split(urls[0], "#")[0], Code: code}
	}
	devs, _ := srv.Store.List()
	srv.SetAddressCallback(func() {
		winui.CloseQR()
		winui.Notify("Tapis", srv.Status())
		if len(srv.URLs()) > 0 && (pair || len(devs) == 0) {
			devs, _ = srv.Store.List()
			if pair || len(devs) == 0 {
				winui.ShowQR(newPairing())
			}
		}
	})

	go func() {
		if err := srv.Run(ctx); err != nil {
			logger.Printf("server error: %v", err)
			guiError(err)
			winui.Quit()
		}
	}()
	logger.Printf("Tapis %s", version)

	err := winui.Run(winui.Options{
		French: french,
		Extras: func() []winui.Action {
			toggle := "Suspendre le contrôle"
			if srv.Paused() {
				toggle = "Réactiver le contrôle"
			}
			list := []winui.Action{
				{Label: "Diagnostic · " + srv.Status(), Run: func() { winui.MessageBox("Tapis", srv.Status()+"\n"+strings.Join(srv.URLs(), " "), false, false) }},
				{Label: toggle, Run: func() { srv.Pause(!srv.Paused()) }},
				{Label: "Déconnecter toutes les sessions", Run: func() { srv.End("") }},
			}
			if len(srv.URLs()) > 0 {
				list = append(list, winui.Action{Label: "Copier l’adresse privée", Run: func() {
					if u := srv.URLs(); len(u) > 0 {
						c := exec.Command("C:\\Windows\\System32\\clip.exe")
						c.Stdin = strings.NewReader(u[0])
						c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
						if c.Run() != nil {
							winui.Notify("Tapis", "Copie impossible")
						}
					}
				}})
			}
			devices, _ := srv.Store.List()
			for _, d := range devices {
				if d.Node == "" {
					continue
				}
				name := strings.ReplaceAll(d.Name, "&", "&&") + " · " + d.ID
				list = append(list, winui.Action{Label: "Déconnecter " + name, Run: func() { srv.End(d.ID) }}, winui.Action{Label: "Révoquer " + name, Run: func() {
					if winui.MessageBox("Tapis", "Retirer l’autorisation de "+d.Name+" ?", true, false) {
						if _, e := srv.Store.Revoke(d.ID); e != nil {
							guiError(e)
						}
						srv.Disconnect(d.ID)
					}
				}})
			}
			return list
		},
		NewPairing: newPairing,
		Tooltip: func() string {
			n := len(srv.Connected())
			if n == 0 {
				return srv.Status()
			}
			return fmt.Sprintf(tr("🟢 Tapis · %d téléphone(s) connecté(s)", "Tapis – %d phone(s) connected"), n)
		},
		Connected:        srv.Connected,
		AutostartEnabled: func() bool { return winui.AutostartPath() != "" },
		SetAutostart:     winui.SetAutostart,
		LockscreenOn:     lockscreenEnabled,
		SetLockscreen:    setLockscreen,
		OpenLog:          func() { winui.OpenPath(filepath.Join(dir, "tapis.log")) },
		OpenHelp:         func() { winui.OpenPath(tr(helpURLFR, helpURL)) },
		Quit: func() {
			cancel()
			time.Sleep(200 * time.Millisecond)
			winui.Quit()
		},
		Ready: func() { winui.Notify("Tapis", srv.Status()) },
	})
	if err != nil {
		guiError(err)
	}
}

func notifyConnected() { winui.Notify("Tapis", "🟢 Téléphone connecté") }
