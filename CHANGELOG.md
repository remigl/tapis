# v0.10.0 — Tailscale Edition

Version candidate **v0.10.0-rc.1** pour Windows 10/11 et Linux, amd64 et arm64.

- Accès privé par Tailscale Serve, HTTPS et MagicDNS. Suppression du mode LAN et des ouvertures automatiques de pare-feu.
- Appairage à usage unique avec accord obligatoire du PC et association de la clé au nœud Tailscale.
- Suspension, déconnexion et révocation depuis le PC. Reconnexion progressive sur le téléphone. Les commandes en attente sont abandonnées.
- Maintien du pavé tactile, du clavier automatique Windows, des contrôles multimédias, du démarrage automatique et de l’interface web installable.

**Avant la mise à jour**, quitter la version LAN. Utiliser Tailscale 1.106.6 ou ultérieur sur le PC, vérifier les droits Serve, MagicDNS, les certificats HTTPS et les autorisations du réseau. Le nom DNS du PC figure dans les registres publics de certificats. Un nouvel appairage est nécessaire lors de la migration.

Consulter [le guide](README.md), [la migration](DEPANNAGE.md), [la sécurité](SECURITY.md) et [les essais restant à faire](docs/validation.md). Les exécutables de PR sont des versions de test non signées.
