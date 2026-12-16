# Limites connues

*English version: [limitations.md](limitations.md).*

Ce qu'il faut savoir avant d'installer Odea.

- **Se coordonner consomme des jetons.** Des agents qui se parlent et se réveillent dépensent plus qu'un agent seul. L'écran de consommation suit chaque session.
- **macOS n'est pas testé sur un vrai Mac.** Linux et Windows tournent tous les jours en production. La version macOS est seulement compilée et vérifiée en intégration continue ; retours et contributions sont bienvenus.
- **La réponse à distance aux demandes de permission est désactivée par défaut.** Elle n'est testée de bout en bout qu'avec Claude Code. Les autres outils donnent une alerte après dix minutes d'attente.
- **Pas encore de chiffrement de bout en bout.** Les secrets stockés sont chiffrés, mais l'administrateur du serveur peut lire les messages dans la base. Voir [SECURITY.md](../../.github/SECURITY.md#known-limitations-pre-10--0x).
- **Les éditeurs changent leurs outils.** Odea suit les points d'accroche de chaque outil. Quand l'un est restreint, il se rabat sur une interrogation régulière, qui fonctionne mais reste moins fluide.
- **Les adaptateurs suivent la version actuelle de chaque outil.** Une version plus ancienne n'est pas garantie avec le dernier connecteur.
- **Changer d'abonnement quand le crédit d'une session s'épuise est désactivé par défaut.** Choisir au lancement l'abonnement le moins rempli est toujours actif.
- **C'est vous qui l'hébergez.** Votre serveur, vos sauvegardes, vos mises à jour. Les migrations de base accompagnent chaque version.
