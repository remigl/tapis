# Validation de v0.10.0-rc.1

Le test Node `node web/reconnect.test.cjs` exécute le client avec un navigateur et un WebSocket simulés. Le serveur de test utilise une identité simulée et un injecteur factice. Ces résultats ne prouvent pas la compatibilité avec un vrai téléphone ni le bon fonctionnement de Serve sur le tailnet. La CI Linux vérifie notamment les accès concurrents et les origines. [Contrôles GitHub](https://github.com/remigl/tapis/pull/6/checks).

Sous Windows amd64 avec Go 1.27.5, tests Go et analyse go vet pour Windows et Linux réussis. Les quatre variantes compilent. Sur 1 000 déplacements simulés, environ 0,148 ms par commande autorisée, lecture du magasin comprise. La mesure exclut Internet, le VPN et les périphériques physiques. Reproduction avec `go test ./internal/server -bench BenchmarkAuthorizedMove -benchtime=1000x`.

## Fonctionnement

| N° | Cas | Attendu | Obtenu | Statut | Correction ou protection |
|---|---|---|---|---|---|
| P1 | PC et téléphone en Wi-Fi | Pavé et clavier opérationnels via Tailscale | Essai physique à réaliser | Non testé | — |
| P2 | PC Ethernet et téléphone Wi-Fi | Pavé et clavier opérationnels via Tailscale | Essai physique à réaliser | Non testé | — |
| P3 | PC Wi-Fi et téléphone 4G | Pavé et clavier opérationnels via Tailscale | Essai physique à réaliser | Non testé | — |
| P4 | PC Ethernet et téléphone 5G | Pavé et clavier opérationnels via Tailscale | Essai physique à réaliser | Non testé | — |
| P5 | Deux accès Internet distincts | Pavé et clavier opérationnels via Tailscale | Essai physique à réaliser | Non testé | — |
| P6 | Téléphone déjà appairé | Clé et nœud reconnus | Authentification et remplacement de session vérifiés | Réussi en simulation | Clé liée au nœud |
| P7 | Nouvel appareil | Accord explicite et QR unique | Accord, refus et consommation vérifiés | Réussi en simulation | Confirmation obligatoire |
| P8 | Passage du Wi-Fi à la 5G | Reprise sans frappe différée | Client simulé, seuls auth et prefs sont réémis | Non testé | — |
| P9 | Reprise de veille | Nouvelle session authentifiée | Essai physique à réaliser | Non testé | — |
| P10 | Redémarrage du PC | Démarrage et attente du VPN | Essai physique à réaliser | Non testé | — |
| P11 | Trajet direct | Contrôle fonctionnel | Essai physique à réaliser | Non testé | — |
| P12 | Relais DERP | Contrôle fonctionnel | Essai physique à réaliser | Non testé | — |

## Sécurité

| N° | Cas | Attendu | Obtenu | Statut | Correction ou protection |
|---|---|---|---|---|---|
| S1 | Même Wi-Fi sans Tailscale | Aucune page | IP privée refusée par le filtre | Réussi en simulation | Boucle locale uniquement |
| S2 | Autre ordinateur du logement | Aucun accès | Aucun second PC disponible | Non testé | — |
| S3 | Adresse LAN directe | Aucun accès | Requête simulée refusée, écoute limitée à 127.0.0.1 | Réussi en simulation | Écoute générique supprimée |
| S4 | IPv6 locale ou publique | Aucune écoute directe | IPv6 locale et publique refusées, socket tcp4 | Réussi en simulation | IPv6 uniquement via Serve |
| S5 | Nœud non autorisé | Pas de contrôle | Clé correcte présentée sous un autre nœud refusée | Réussi en simulation | Identité WhoIs et clé liées |
| S6 | Appareil révoqué | Authentification refusée | Clé révoquée refusée | Réussi en simulation | Contrôle du magasin |
| S7 | Déconnexion en session | Arrêt, touches et boutons relâchés | Ctrl et clic gauche libérés, ancienne session périmée | Réussi en simulation | Interblocage à la fermeture corrigé |
| S8 | Démarrage avant le VPN | Attente sans écoute | État Starting refusé, reprise physique à vérifier | Réussi en simulation | Contrôle préalable |
| S9 | Tailscale arrêté ou déconnecté | Accès bloqué | Stopped et NeedsLogin refusés | Réussi en simulation | Aucun repli |
| S10 | Tailscale absent | Pas de QR ni de service | Client installé sur le PC de test | Non testé | — |
| S11 | Erreur de détection | Fermeture par défaut | Accès au démon refusé sous Windows, message de blocage et aucune ligne TCP observée | Réussi | Refus en cas d’erreur |
| S12 | Ports d’écoute | Boucle locale uniquement | Création réelle d’un socket 127.0.0.1 sur port éphémère, Serve réel à vérifier | Réussi localement | tcp4 explicite |
| S13 | Anciennes règles | Seule la règle ciblée peut être désactivée | Lecture CIM et exécution du script refusées. Syntaxe PowerShell contrôlée | Non testé | Migration facultative avec aperçu |
| S14 | Absence de repli LAN | Aucune adresse en panne | QR et URL absents après perte et suspension | Réussi en simulation | Invalidation lors du changement d’état |
| S15 | Commande sans authentification | Aucun événement injecté | Fermeture du WebSocket sans injection dans TestAttacks sous Linux | Réussi en CI | Contrôle avant traitement |

## Vérification sur les appareils

1. Quitter tout ancien Tapis. Ouvrir un éditeur vide, sans donnée sensible. Vérifier la connexion Tailscale des deux appareils et les restrictions de [SECURITY.md](../SECURITY.md). Lancer la version de test. Vérifier l’adresse HTTPS privée et comparer les six chiffres.
2. Essayer un mouvement, les trois clics, le glisser-déposer, le défilement, le clavier, puis les commandes multimédias. Basculer le téléphone sur données mobiles et recommencer. Pendant la coupure, taper un mot fictif. Il ne doit pas apparaître après la reprise.
3. Refaire le test sur un autre Wi-Fi, en partage de connexion puis après mise en veille et redémarrage. Vérifier que le même favori reste utilisable. Pendant l’utilisation, noter uniquement la mention direct ou relay dans `tailscale status` sur le PC. Si aucun relais n’est observé, laisser ce test en attente.
4. Désactiver Tailscale sur le téléphone. Essayer l’adresse privée puis l’adresse Wi-Fi du PC avec le port 47800. Aucune page ne doit se charger. Tester également une IPv6 du PC entre crochets si disponible. Ne jamais ignorer une alerte de certificat.
5. Avec le téléphone reconnecté, maintenir Ctrl ou un glisser puis suspendre Tapis sur le PC. Les touches doivent être relâchées. Reprendre et répéter en arrêtant Tailscale sur le PC. Vérifier le statut bloqué et le retour automatique. Révoquer le téléphone, rouvrir le favori et vérifier que le contrôle exige un nouvel appairage.
6. Sur Windows, pendant que Tapis est actif, identifier son PID dans le Gestionnaire des tâches et remplacer 1234 dans `Get-NetTCPConnection -State Listen -OwningProcess 1234`. Sur Linux, utiliser `ss -ltnp`. Pour le processus Tapis, seule 127.0.0.1 doit apparaître. Vérifier séparément `tailscale serve status --json` en local, sans publier sa sortie. Aucun Funnel ne doit viser Tapis.
7. Si une entrée est injectée sans autorisation ou si une interface physique écoute, quitter Tapis et conserver la PR en brouillon. Ne partager que les résultats anonymisés.
