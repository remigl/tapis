# v0.10.0 — Tailscale Edition

**Windows 10 et 11 sur processeur Intel ou AMD** — télécharger [tapis-v0.10.0-windows-amd64.exe](https://github.com/remigl/tapis/releases/download/v0.10.0/tapis-v0.10.0-windows-amd64.exe). Choisir windows-arm64.exe uniquement pour un PC Windows ARM. Deux exécutables Linux sont disponibles pour amd64 et arm64.

- Accès privé par Tailscale Serve, HTTPS et MagicDNS. Suppression du mode LAN et des ouvertures automatiques de pare-feu.
- Appairage à usage unique avec accord obligatoire du PC et association de la clé au nœud Tailscale.
- Suspension, déconnexion et révocation depuis le PC. Reconnexion progressive sur le téléphone. Les commandes en attente sont abandonnées.
- Maintien du pavé tactile, du clavier automatique Windows, des contrôles multimédias, du démarrage automatique et de l’interface web installable.

**Avant la mise à jour**, quitter la version LAN. Utiliser Tailscale 1.106.6 ou ultérieur sur le PC, vérifier les droits Serve, MagicDNS, les certificats HTTPS et les autorisations du réseau. Le nom DNS du PC figure dans les registres publics de certificats. Un nouvel appairage est nécessaire lors de la migration.

Consulter [le guide](https://github.com/remigl/tapis/blob/v0.10.0/README.md), [la migration](https://github.com/remigl/tapis/blob/v0.10.0/DEPANNAGE.md), [la sécurité](https://github.com/remigl/tapis/blob/v0.10.0/SECURITY.md) et [les essais restant à faire](https://github.com/remigl/tapis/blob/v0.10.0/docs/validation.md). Le fichier SHA256SUMS contient les quatre empreintes. Les essais physiques sur toutes les configurations mobiles restent à compléter.
