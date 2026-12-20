# Sécurité de Tapis

Signaler une faille en privé dans **Security → Report a vulnerability** sur GitHub. Ne joindre aucun journal brut, QR, nom réel, identifiant, certificat, clé ou adresse personnelle.

## Qui peut atteindre le PC ?

Tapis lance le client officiel installé avec Serve au premier plan, sur TCP 47800 par défaut. Serve termine TLS pour le nom MagicDNS et relaie le flux vers un port éphémère sur 127.0.0.1. Le serveur ne crée aucune écoute IPv6, LAN ou publique. Le tunnel accepte les adresses Tailscale IPv4 et IPv6. Le flux local entre le démon et Tapis est en clair sur la boucle locale. Il faut donc faire confiance au PC et à ses administrateurs.

Contrairement à une écoute sur une IP VPN, ce montage ne dépend pas du routage physique du système. La commande locale utilise l’identité déjà connectée. Aucun second nœud ni SDK à embarquer. Le serveur interroge WhoIs sur le véritable couple IP et port de la connexion TCP locale, enregistré par [le démon Tailscale](https://github.com/tailscale/tailscale/blob/v1.106.6/ipn/ipnlocal/serve.go). Les en-têtes transférés ne servent jamais de preuve. Une réponse manquante bloque l’accès.

Un appareil autorisé par le tailnet peut atteindre les fichiers statiques de la page d’appairage. Une commande exige également une clé et le nœud stable associé. Le QR transporte un secret dans le fragment de l’URL. Un essai valide le consomme. Le PC doit confirmer sous 60 secondes. Après cinq échecs le nœud est bloqué une minute. Vingt erreurs sur un même QR l’invalident. Le stockage sur PC conserve une empreinte de la clé, le nœud et les métadonnées de l’appareil. Le navigateur conserve la clé. Révoquer un téléphone perdu immédiatement.

## Exemple de restriction réseau

Dans [Access controls](https://login.tailscale.com/admin/acls), adapter cet extrait **avec les adresses Tailscale des deux machines**, jamais les adresses Wi-Fi. Les valeurs sont fictives. Les deux familles d’adresses sont indiquées. Adapter aussi les tests avec un troisième nœud réel qui doit être exclu.

```json
{
  "grants": [
    {
      "src": ["100.90.10.20", "fd7a:115c:a1e0::20"],
      "dst": ["100.90.10.30", "fd7a:115c:a1e0::30"],
      "ip": ["tcp:47800"]
    }
  ],
  "tests": [
    {"src": "100.90.10.20", "accept": ["100.90.10.30:47800"]},
    {"src": "100.90.10.40", "deny": ["100.90.10.30:47800"]}
  ]
}
```

Les autorisations se cumulent. Inspecter **grants et acls** pour les jokers, groupes, utilisateurs, ressources partagées et plages couvrant le PC. Une règle générale autorisant tous les ports rend cette restriction insuffisante. Un test deny exprime une attente, il ne bloque aucun paquet. Prévisualiser les tests avant tout changement. Ne pas remplacer toute la politique avec cet extrait. Revoir les sélecteurs après suppression ou réinscription d’une machine. Aucune politique personnelle n’a été lue ni modifiée pour cette PR.

## Limites

- Le contrôle de l’état et de la configuration de Serve est périodique (650 ms entre ticks, expiration de la dernière validation après 2,5 s). WhoIs est aussi revérifié en session. Une coupure silencieuse du téléphone peut prendre 6 s à détecter avec une touche maintenue, 16 s au repos. Une opération déjà transmise au système ne peut pas être annulée rétroactivement.
- Tapis vérifie Host et Origin pour le WebSocket et refuse les autres origines. Serve gère la version de TLS et les certificats. Ne jamais ignorer une alerte TLS. Les certificats publics révèlent le nom DNS complet dans les journaux de transparence.
- La clé seule ou une adresse 100.x ne suffit pas. Un téléphone autorisé et déverrouillé reste un moyen de contrôle du PC. Ne jamais autoriser une demande inattendue. Les contrôles de verrouillage et de veille restent sensibles.
- Les audits historiques du mode LAN ne certifient pas cette version. Voir le [rapport d’essais](docs/validation.md).

[Serve](https://tailscale.com/kb/1312/serve) · [Certificats](https://tailscale.com/kb/1153/enabling-https) · [Grants](https://tailscale.com/docs/reference/syntax/grants)

### Verifying a download

```sh
gh attestation verify tapis-v0.2.0-windows-amd64.exe --repo remigl/tapis
```

This proves the file was built by this repository's workflow from a public commit, and was not modified afterwards.

## Lock-screen helper (Windows)

Optional, off by default. Windows isolates the lock screen on a secure desktop; only a SYSTEM process on that desktop can type there.

- Enabling it (menu → *Type on the lock screen*) copies Tapis to `C:\Program Files\Tapis\` — writable by administrators only, so a user-level program cannot swap the file — and registers the scheduled task *Tapis lock screen helper*, running as SYSTEM. The elevated installer verifies the SHA-256 of the file before and after copying, so it cannot be replaced while the administrator prompt is open.
- That task starts an agent in the logged-on session, on the secure desktop. The agent **injects input only while the session is locked** (it checks the session state before every event), so it cannot be used to approve a UAC prompt or a Ctrl+Alt+Del screen of an unlocked session.
- The agent listens on a local named pipe whose access list allows only SYSTEM and the user logged on in that session; remote clients are rejected, and low-integrity (sandboxed) processes cannot write to it.
- Before sending anything, Tapis checks that the pipe belongs to a SYSTEM process, so another program cannot pose as the agent to capture what you type; it connects anonymously, so the pipe server cannot impersonate it.
- The agent never opens a network connection; all values are bounded as on the network side.
- Residual risk: a program already running under your account could, while your session is locked, send keystrokes to the lock screen through the pipe. It would still need your PIN (and Windows limits PIN attempts). Disable the helper if you do not need it.
- Removing it (same menu entry) deletes the task and the files.
