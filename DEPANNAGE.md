# Migration et dépannage

## Depuis v0.9.0 ou antérieur

1. Quitte l’ancien Tapis depuis la zone de notification. Vérifie que son raccourci de démarrage ne relance plus l’ancien exécutable. Ne fais jamais tourner les deux versions ensemble.
2. Conserve le dossier de configuration privé. Les anciennes clés ne prouvent pas l’identité du nœud et restent inactives. L’adresse HTTPS change, donc le navigateur ne transfère pas ses données. Scanne une fois le nouveau QR puis remplace l’ancien favori. Si tu avais installé une autorité de certification Tapis, retire uniquement celle dont tu as confirmé l’origine.
3. Vérifie la somme du fichier extrait avec `Get-FileHash .\nom-du-fichier.exe` ou `sha256sum -c SHA256SUMS` sous Linux. Pour comparer tout le dossier sous Linux, garde les quatre fichiers d’origine. Un condensat vérifie l’intégrité relative au manifeste, pas l’identité de l’éditeur.
4. Lance la nouvelle version et suis le [guide](README.md). Coche le démarrage automatique si nécessaire. Les options de contournement de la validation ou du réseau sont supprimées. L’ancienne option --no-firewall est inerte.

## Anciennes règles du pare-feu

La version privée ne demande aucune ouverture. L’ancien installateur Windows créait une règle nommée **Tapis (TCP 47800, local network)**. Le [script fourni](packaging/windows/Retirer-RegleTapis.ps1) examine le magasin local. Il vérifie nom, description, chemin complet, sens, action, protocole, port et portée LocalSubnet. Par défaut, il affiche seulement la correspondance. Ne change pas la politique d’exécution pour lancer ce script.

```powershell
.\packaging\windows\Retirer-RegleTapis.ps1 -AncienExe 'C:\Exemple\tapis.exe'
```

Après vérification, ajouter `-Desactiver` dans une console administrateur pour désactiver cette seule règle, avec confirmation. Un ancien port personnalisé se précise avec `-Port`. En cas de doute ou de doublon, laisser les règles intactes. Sous Linux, l’ancienne documentation préconisait une ouverture manuelle. Vérifier les règles ufw ou firewalld et ne retirer que l’autorisation créée spécifiquement pour l’ancien Tapis. Aucune suppression automatique sur la seule base du port.

## Si la connexion échoue

- **Tailscale non installé** — installer la version officielle à l’emplacement habituel, puis vérifier `tailscale version`. Mettre à jour le démon et le client.
- **Accès bloqué** — vérifier la connexion au même tailnet et la présence du PC dans l’application Tailscale. Vérifier localement `tailscale status`. Un refus d’accès au service local bloque également Tapis. Ne pas publier la sortie.
- **Serve indisponible** — vérifier `tailscale serve status`, les droits Serve, MagicDNS et HTTPS. Ne pas réinitialiser les services existants. Si un autre service occupe le port, sélectionner un port privé libre avec `--port`, adapter la politique et refaire l’appairage pour cette nouvelle origine.
- **Alerte HTTPS** — fermer la page. Contrôler l’heure des appareils et le nom complet du PC. L’émission initiale du certificat peut prendre du temps. N’installer aucun certificat proposé par une page.
- **Code expiré ou refusé** — demander un nouveau QR depuis l’icône et comparer les six chiffres. Après plusieurs erreurs, attendre une minute.
- **Connexion interrompue** — réactiver Tailscale sur les deux appareils puis toucher Réessayer. Réveiller le PC si nécessaire. Une frappe perdue pendant la coupure ne sera pas rejouée.
- **Téléphone perdu** — révoquer l’appareil depuis le menu et le retirer du tailnet. Pour suspendre tout contrôle, utiliser Suspendre ou quitter.

## Le titre du média ne s'affiche pas

Tapis affiche ce que le système lui-même sait être en lecture (comme l'encart du volume de Windows ou le widget média de Linux). Si rien n'apparaît :

- **Les navigateurs** (YouTube, Netflix, etc. dans Chrome, Edge, Firefox) fonctionnent. Dans Firefox, `media.hardwaremediakeys.enabled` doit rester activé (par défaut).
- **VLC 3 sous Windows** ne signale pas ce qu'il lit à Windows. VLC 4, les applis Films et TV / Lecteur multimédia, Spotify et les navigateurs le font. Sous Linux, VLC fonctionne.
- **Les diaporamas** (PowerPoint, visionneuses de photos) ne sont pas des lecteurs média pour le système : rien ne s'affiche, c'est normal.
- Sous Linux, le titre est lu via `busctl` (fourni avec systemd).

## L'icône de Tapis n'est pas visible (Windows)

Tapis tourne dans la zone de notification : clique sur la flèche `^` à côté de l'horloge pour voir les icônes cachées. Glisse l'icône de Tapis sur la barre des tâches pour la garder visible. Relancer `tapis.exe` affiche la fenêtre du QR code.

## Je peux bouger le pointeur sur l'écran de verrouillage mais pas taper (Windows)

C'est Windows qui protège l'écran de verrouillage. Clic droit sur l'icône de Tapis → **Taper sur l'écran de verrouillage**, et accepte la demande administrateur. Si c'était déjà activé et que ça ne marche plus après une mise à jour, décoche puis recoche pour mettre l'assistant à jour.

## Le clavier du téléphone ne s'ouvre pas (ou ne se ferme pas) tout seul

Principe : **touche un champ de texte** sur l'ordinateur et le clavier s'ouvre ; **bouge le doigt sur le trackpad**, ou touche autre chose qu'un champ de texte, et il disparaît. Le bouton clavier l'ouvre toujours à la main quand tu veux.

- L'option est dans les réglages de l'appli : *Clavier automatique*.
- Ça fonctionne sous **Windows**. Tapis reconnaît les champs de texte grâce aux informations que les applications donnent aux outils d'accessibilité (comme le clavier tactile de Windows) et au curseur de texte clignotant. Ça couvre les navigateurs (y compris les zones de discussion et les éditeurs en ligne), Office, le Bloc-notes, l'invite de commandes et la plupart des applications. Quelques-unes ne fournissent pas ces informations (certains jeux, des applis entièrement dessinées par elles-mêmes, des applis lancées en administrateur alors que Tapis ne l'est pas) : utilise alors le bouton clavier.
- Le clavier ne s'ouvre que si **l'endroit touché est un champ de texte**. Toucher un bouton, un message ou une barre d'outils ne l'ouvre pas, même si une zone de saisie ailleurs dans la fenêtre garde le curseur de texte.
- Le clavier ne s'ouvre que juste après un toucher depuis le téléphone : les navigateurs interdisent à une page de l'ouvrir d'elle-même à un autre moment.
- Sous Linux, utilise le bouton clavier (bouger sur le trackpad le fait quand même disparaître).

## Pas d'icône dans la barre système sous Linux

GNOME a besoin de l'extension *AppIndicator and KStatusNotifierItem Support*. Les autres bureaux l'affichent directement. Sans barre système, Tapis continue de fonctionner dans le terminal.

## Le pointeur bouge mais certaines fenêtres ne réagissent pas (Windows)

Windows empêche les programmes normaux de contrôler ceux lancés **en administrateur** (Gestionnaire des tâches, installateurs, certains jeux), ainsi que Ctrl+Alt+Suppr et les demandes UAC. Lance Tapis en administrateur si tu dois contrôler ces fenêtres. Pour l'écran de verrouillage, voir plus haut.

## De mauvais caractères sont tapés (Linux)

Tapis doit connaître ta disposition clavier. Il la lit dans le système ; s'il se trompe, lance-le avec `--layout be` (AZERTY belge), `--layout fr` (AZERTY français) ou `--layout us`.
Les caractères absents de ta disposition sont tapés avec Ctrl+Maj+U : ça marche dans la plupart des applications GTK/Qt, mais pas partout.

## « cannot open /dev/uinput: permission denied » (Linux)

Installe la règle udev une fois, puis déconnecte-toi et reconnecte-toi :
```sh
sudo cp packaging/linux/60-tapis-uinput.rules /etc/udev/rules.d/
echo uinput | sudo tee /etc/modules-load.d/uinput.conf
sudo modprobe uinput && sudo udevadm control --reload && sudo udevadm trigger
```
