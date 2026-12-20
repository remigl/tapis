# Tapis · Tailscale Edition

Pilote ton PC avec le navigateur de ton téléphone. Tapis conserve le pavé tactile, le clavier, les raccourcis, la télécommande multimédia, le verrouillage et la veille. Le clavier automatique reste disponible sous Windows.

**Version de test v0.10.0-rc.1.** La version stable v0.9.0 fonctionne sur le réseau local. Ferme-la avant de tester cette branche. [Migration et dépannage](DEPANNAGE.md) · [Sécurité et règles du réseau](SECURITY.md) · [Tests](docs/validation.md)

![Interface tactile de Tapis](docs/screenshots.png)

## Première connexion

1. Installe ou mets à jour [Tailscale](https://tailscale.com/download) sur le PC et le téléphone. Tapis demande au moins la version 1.106.6 sur le PC. Connecte les deux appareils au même réseau privé Tailscale.
2. Dans [DNS](https://login.tailscale.com/admin/dns), vérifie MagicDNS et les certificats HTTPS. **Choisis un nom de PC neutre avant la première connexion**. Le nom complet utilisé par le certificat apparaît dans un registre public. La page reste privée. Vérifie aussi les [droits d’accès](SECURITY.md).
3. Dans les [exécutions de la PR](https://github.com/remigl/tapis/pull/6/checks), ouvre la dernière CI réussie et télécharge l’archive **tapis-preview** depuis les artefacts GitHub Actions. Décompresse-la. Les versions de test ne sont pas signées. Vérifie le SHA-256 du fichier extrait avec le fichier SHA256SUMS de la même archive.
4. Sous Windows 10 ou 11, lance le fichier finissant par **windows-amd64.exe** pour un PC Intel ou AMD, **windows-arm64.exe** pour Windows ARM. Sous Linux, suis la section ci-dessous. Laisse Tapis ouvert dans la zone de notification.
5. Attends **Tapis sécurisé via Tailscale**. Si le QR ne s’affiche pas, clique sur l’icône et choisis **Afficher le QR code**. Le code expire dans cinq minutes. Ne le partage pas.
6. Scanne avec l’appareil photo. Ouvre le lien HTTPS dans Safari ou Chrome. Refuse toute alerte de certificat. Compare les six chiffres sur les deux écrans et autorise la demande sur le PC uniquement s’ils correspondent.
7. Ajoute la page à l’écran d’accueil si tu le souhaites. Garde le même navigateur et le même profil. Certains navigateurs isolent le stockage de l’application installée et peuvent demander un nouvel appairage.
8. Laisse Tailscale actif. Le Wi-Fi, Ethernet, la 4G, la 5G ou un partage de connexion fournissent Internet. Tailscale choisit le trajet direct ou le relais DERP. Aucune modification de la box.

## Utilisation quotidienne

Un clic droit sur l’icône donne accès aux appareils, au QR, à l’adresse privée et au démarrage automatique. **Déconnecter** termine la session courante. **Révoquer** invalide la clé. **Suspendre** bloque les nouvelles connexions jusqu’à la reprise. La suspension concerne le processus en cours. Quitte Tapis et désactive le démarrage automatique si tu souhaites une coupure durable. La copie sous Linux utilise wl-copy ou xclip.

Dans un terminal, tape `p` pour appairer, `d` pour lister les appareils, `r <id>` pour révoquer, `stop` pour déconnecter tout le monde, `pause`, `reprise` ou `q`. Sous Windows, utilise `--console` pour ce mode.

### Gestes

| Geste | Action |
|---|---|
| Un doigt | Déplacer le pointeur |
| Toucher | Clic gauche (deux fois : double-clic) |
| Toucher, puis retoucher et glisser | Glisser-déposer (bouton gauche maintenu) |
| Deux doigts | Défiler (vertical et horizontal) |
| Toucher à deux doigts | Clic droit |
| Toucher à trois doigts | Clic milieu |

### Clavier

Touche l'icône clavier : tout ce que tu tapes part vers l'ordinateur.
Les touches de modification (Ctrl, Alt, ⊞, ⇧) s'appliquent à la touche suivante quand on les touche une fois, et restent **enfoncées** quand on les touche deux fois (pratique pour Alt+Tab : double-touche Alt, touche Tab autant de fois que nécessaire, puis retouche Alt). Avec Ctrl armé, un toucher sur le trackpad fait un Ctrl+clic.

### Linux

Tapis crée un périphérique d'entrée virtuel via `/dev/uinput` : il fonctionne donc pareil sous X11 et Wayland. Autorise ton utilisateur une fois pour toutes :

```sh
sudo cp packaging/linux/60-tapis-uinput.rules /etc/udev/rules.d/
echo uinput | sudo tee /etc/modules-load.d/uinput.conf
sudo modprobe uinput && sudo udevadm control --reload && sudo udevadm trigger
```

Puis déconnecte-toi et reconnecte-toi. Installe le binaire, par exemple `install -m755 tapis ~/.local/bin/`.

**Icône dans la barre système.** Sous KDE Plasma, XFCE, Cinnamon, MATE, LXQt et Budgie, Tapis affiche une icône dans la zone de notification (GNOME : installe l'extension *AppIndicator and KStatusNotifierItem Support*). Son menu liste les téléphones connectés et propose *Afficher le QR code*, *Lancer à l'ouverture de session*, l'aide et Quitter. Sans terminal, les nouveaux téléphones sont autorisés dans une boîte de dialogue (il faut `zenity` ou `kdialog` ; sans eux, l'appairage est refusé par sécurité : lance `tapis` dans un terminal pour appairer).
Pour le lancer avec ta session, voir [`packaging/linux/tapis.service`](packaging/linux/tapis.service).

**Disposition clavier.** uinput envoie des touches physiques : Tapis doit connaître ta disposition pour taper les caractères. Il la lit dans le système (`/etc/default/keyboard`, `/etc/vconsole.conf`) ou tu peux passer `--layout`. Intégrées : `us`, `fr`, `be` (AZERTY belge, accents circonflexes et trémas compris). Les caractères absents de ta disposition sont tapés avec la méthode Unicode Ctrl+Maj+U (applis GTK/Qt/IBus). Ajouter une disposition, c'est quelques lignes dans [`internal/input/layouts.go`](internal/input/layouts.go).

Renomme le fichier extrait en `tapis` avant l’installation. Tailscale doit autoriser ton compte à utiliser Serve. Si les droits manquent, consulte l’administrateur du PC. Ne lance pas Tapis en tant que root.

## Compiler

Avec Go 1.24 ou plus récent, lance `go test ./...` puis `go build -o tapis ./cmd/tapis`. L’exécution nécessite Tailscale. Les builds Windows et Linux existent pour amd64 et arm64.

## Licence

Copyright © 2026 Rémi Gladieu. Tapis est un logiciel libre : tu peux le redistribuer et/ou le modifier selon les termes de la [Licence publique générale GNU v3.0](LICENSE) ou ultérieure.
