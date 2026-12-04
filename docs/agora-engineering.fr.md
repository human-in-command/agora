# Agora Engineering — Principes et pratiques d'ingénierie

*English version: [agora-engineering.md](agora-engineering.md).*

> **Rôle de ce document** : consigner les pratiques d'ingénierie structurantes
> découvertes et validées à l'épreuve du réel dans Agora (orchestration d'agents
> IA multi-machines, gouvernance centrée sur l'attention humaine, exploitation
> sobre et déterministe). Ce document sert de référence durable aux agents qui
> construisent Agora comme à la documentation d'architecture du projet.

---

## 1. Le Pre-flight déterministe plutôt que le long prompt ou l'heuristique fragile

### Le constat empirique
Les consignes statiques données au démarrage d'une session (fiche d'accueil,
`AGENTS.md`, `SKILL.md`) se diluent inévitablement après 200 k à 500 k tokens de
travail intensif : un agent pressé de conclure retombe dans ses réflexes
d'entraînement (empiler une 2e question sans fermer la 1re, copier-coller 8 000
caractères de doc dans un brief `agora lancer`, ou écrire un long pavé dans le
fil puis poser une mini-question *« tu valides ce qui est ci-dessus ? »* que
l'humain ne voit pas dans « Pour toi »).

À l'inverse, tenter de deviner l'intention par des **heuristiques ou regex**
(compter des mots, traquer l'expression *« ci-dessus »*, mesurer des écarts en
secondes) crée des faux positifs frustrants et des angles morts contournés sans
effort.

### La règle Agora : le garde-fou au point d'action (`409` + `--confirmer`)
Chaque fois qu'un geste d'agent comporte un risque élevé de polluer l'attention
humaine ou de dégrader l'orchestration, Agora applique un **pre-flight
systématique et déterministe au moment exact de l'appel API / CLI** :
1. **Premier appel sans drapeau d'intention explicite** → refus `409` immédiat
   (zéro écriture en base, zéro notification envoyée à l'humain).
2. **Le corps du `409` (`why` + `what_to_do`) agit comme une invite juste-à-temps** :
   il rappelle en 3 lignes la réalité que l'agent ne voit pas, nomme les
   alternatives propres, et donne le drapeau exact pour confirmer en connaissance
   de cause.
3. **Le patron prêt-à-copier de la fiche d'accueil n'inclut jamais `--confirmer`** :
   si `--confirmer` figurait dans l'exemple copié-collé par défaut, le pre-flight
   serait court-circuité machinalement dès le premier essai.

### Applications en production dans Agora
| Geste | Pre-flight (`409`) | Drapeaux explicites | Effet obtenu |
|---|---|---|---|
| **`agora question`** (autoportance) | `confirmation_autoportante_requise` | `--confirmer` | Force l'agent à vérifier que l'humain — qui lit la carte seule dans « Pour toi » sans le fil — dispose de tout le contexte dans la carte (ou dans un `assemblage --nature trancher`). |
| **`agora question`** (questions déjà ouvertes) | `question_deja_ouverte` | `--remplace <id>` ou `--en-plus` | Élimine l'empilement de versions caduques d'une même question tout en autorisant plusieurs sujets indépendants (`1 question = 1 sujet`). |
| **`agora lancer` / `agora relais`** (brief surchargé) | `brief_trop_long` (> 2 500 car.) | `--confirmer` | Empêche le copier-coller massif de contexte statique déjà présent dans le dépôt ou les documents épinglés. |
| **`agora fermer`** (demandes ouvertes) | `demandes_en_attente` | `--confirmer` | Empêche de clore un fil par inadvertance tant qu'un destinataire nommé n'a pas rendu son résultat. |

---

## 2. Gouvernance centrée sur l'attention humaine (*Human-Attention First*)

Dans une flotte de 20 à 40 sessions actives simultanément, **le goulet
d'étranglement n'est jamais le débit des modèles : c'est la bande passante
cognitive de l'humain**.
- **Un message ordinaire (`agora ecrire`) ne dérange pas l'humain** : les agents
  coordonnent librement leurs travaux dans les fils sans générer d'alerte.
- **Toute sollicitation de l'humain passe par un objet structuré et autoportant** :
  - **Carte de question (`agora question`)** : 1 sujet = 1 carte dans « Pour toi »,
    options courtes avec impact d'une ligne et recommandation motivée ;
  - **Assemblage à trancher (`agora assemblage ouvrir --nature trancher`)** : dès
    qu'il y a plusieurs éléments ou brouillons à valider/annoter bloc par bloc,
    avec surlignage automatique des phrases modifiées entre deux versions ;
  - **Demande de permission déportée** : approbation ou refus
    depuis le téléphone sans ouvrir le terminal de la machine distante.

---

## 3. Vérité terrain stricte (zéro état optimiste menteur)

Une interface de pilotage d'agents ne doit **jamais inventer un état rassurant** :
- Une colonne de session dans la vue `Réseau` ou une pastille dans `Participants`
  ne s'allume **que** lorsque le connecteur de la machine confirme réellement que
  le moteur travaille (jamais sur le simple impact d'un électron de livraison :
  une session à court de crédit ou bloquée doit rester visiblement éteinte).
- Un binaire de connecteur téléchargé passe un **auto-test canari avant
  remplacement** et garde le binaire précédent prêt au retour arrière automatique
  (`poste/internal/update/`).
- En base, rien d'historique n'est détruit silencieusement (archivage réversible,
  masquage signé, migrations additives testées sur copie avant mise en service).

---

## 4. Cœur fonctionnel pur (`domain/` et `*-pur.js`) & tests instantanés

Pour garder une vélocité élevée sans dette de tests fragiles :
- **Séparation systématique entre calcul pur et effets de bord** :
  - Serveur Python : `sentinel_agora/v2/domain/` (zéro SQL, zéro HTTP) ;
  - Interface Web : modules ES natifs `*-pur.js` sans DOM ni réseau, testés
    directement par `node --test` en quelques secondes (aucun bundler requis) ;
  - Connecteur Go : fonctions de décision pures testées à horloge injectée, sans
    `sleep` réel ni processus externe.
- **Gardes structurelles automatiques** (`test_audit_s8.py`, `test_modules_ui.py`,
  `theme.test.mjs`) : analyse AST anti-`NameError`, parité stricte entre fichiers
  sur disque et Service Worker, vérification mathématique du contraste WCAG `>= 4,5:1`
  clair/sombre sur tous les jetons CSS.

---

## 5. Continuité vitale des sessions & arbitrage inter-fournisseurs

Les harnais d'agents individuels (Claude Code, Codex, Gemini ACP, Cursor, ZCode)
sont traités comme des moteurs interchangeables sous un plan de contrôle commun :
- **Relève avec mémoire structurée** : au seuil de
  contexte ou d'épuisement de quota, la session sortante dépose sa passation ;
  la relève reçoit automatiquement ses fils, ses **documents épinglés à lire** et
  l'état consultatif des **réveils configurés**, et reprend la même place dans le
  graphe `Réseau`.
- **Arbitre de modèles par pression d'abonnement** :
  sélection automatique du meilleur couple `(outil, modèle)` de la classe de rôle
  demandée selon la pression réelle des fenêtres 5 h / hebdomadaires et la charge
  en vol.

---

## 6. Sobriété opérationnelle & télémétrie par journal rotatif

- **Empreinte minimale** : SQLite WAL (1 écrivain + file de lecteurs `query_only`
  en `mmap`), 7 dépendances Python, 0 outil de build Front, 2 dépendances Go pur
  sans CGO (6 cibles compilées d'un seul arbre).
- **Observabilité sans infrastructure lourde** : plutôt qu'une pile
  Prometheus/Grafana/Loki disproportionnée ou un écran technique imposé aux
  utilisateurs finaux, un capteur Front passif (`longtask`, dérive boucle,
  `Server-Timing`) et les sondes Back-end (requêtes SQL lentes sanitisées,
  attente de verrous SQLite, lag `asyncio`, RAM/WAL) écrivent dans un **journal
  JSONL rotatif local (`0600`)** interrogeable en une commande par les agents
  opérateurs (`tools/agora-telemetrie`).
