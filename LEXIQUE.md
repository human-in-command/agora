# Agora : lexique et modèle objet

*English version: [GLOSSARY.md](GLOSSARY.md).*

> **Rôle de ce fichier** : le vocabulaire commun d'Agora (interface, échanges, code) et son modèle objet. Il décrit le modèle visé ; les points non tranchés sont marqués **hypothèse** (section 5).

**Le cadrage** : un seul logiciel, avec plusieurs organisations par défaut. Pour une personne seule, c'est une organisation, une équipe et toi. Les conversations s'emboîtent comme des poupées russes : **personnel, équipe, entre organisations**.

**La convention** :
- chaque terme a un nom français, celui de l'interface et de nos échanges, et un nom anglais, celui du code et de l'API ;
- le code, l'API, les champs et les commandes sont en anglais ; l'interface est en français, par un système de traductions (i18n), d'autres langues pouvant s'ajouter ;
- un terme désigne une seule chose ;
- aucun prénom ni nom d'utilisateur en dur dans le code ;
- les mots retirés sont en fin de document.

---

## 1. Lexique

### Les personnes et leurs groupes

| Terme | Nom dans le code | Définition | Exemple |
|---|---|---|---|
| **Plateforme** | `platform` | Une installation d'Agora : un serveur et une base. Elle héberge des utilisateurs, leurs machines et une ou plusieurs organisations. | Agora sur ton serveur. Demain, un Agora hébergé pour d'autres. |
| **Organisation** | `organization` | Une entreprise, une association ou une personne. Elle regroupe des membres et des équipes. Elle ne possède pas de matériel. | Ta propre organisation. Demain, « Acme ». |
| **Équipe** | `team` | Un groupe de membres d'une organisation, qui porte le travail en commun : ses fils partagés et leurs documents. Une équipe ne possède pas de matériel. | « Général » (l'équipe créée d'office). Demain, « Data » chez Acme. |
| **Utilisateur** | `user` | Une personne qui a un compte et se connecte. Un seul compte par personne, même si elle est dans plusieurs organisations. | `clara`. |
| **Membre** | `membership` | Le lien entre un utilisateur et une organisation, avec un rôle : propriétaire, admin, membre ou invité. | Tu es propriétaire de ton organisation. |
| **Facteur de connexion** | `auth_factor` | Ce qui prouve qu'on est l'utilisateur : un code personnel, une passkey ou un code de secours. | Ton code d'interface est ton facteur « code ». |
| **Admin de plateforme** | `platform_admin` | Celui qui gère l'installation : il crée et suspend des organisations. Il ne lit pas le contenu des organisations. | Toi, sur ton serveur. |
| **Admin d'organisation** | `organization_admin` | Un membre qui gère son organisation : équipes, membres, et accord des liens avec une autre organisation. Il ne lit pas les fils personnels. | Un admin d'Acme. |
| **Propriétaire** | `owner` | L'utilisateur à qui appartient une machine ou un compte d'outil. Toujours une personne, jamais une organisation ni une équipe. C'est lui qui paie les tokens, donc lui qui décide. | Ton serveur t'appartient. |

### Les machines et les outils

| Terme | Nom dans le code | Définition | Exemple |
|---|---|---|---|
| **Machine** | `machine` | Un ordinateur sur lequel tourne le connecteur. Elle appartient à un utilisateur. | Un serveur, un portable. |
| **Connecteur** | `connector` | Le programme `agora` installé sur une machine. Il lance les sessions, leur livre les messages et mesure leur activité. | `~/.agora/bin/agora`. |
| **Enrôlement** | `enrollment` | Le geste qui rattache une machine à son utilisateur, avec un code d'installation à usage unique. | « Installer le connecteur sur le portable. » |
| **Jeton** | `token` | Le secret qu'une machine ou un compte de service présente à chaque appel. Il désigne la machine, donc son utilisateur. | Le jeton de ton serveur. |
| **Compte de service** | `service_account` | Une identité non humaine, possédée par un utilisateur, pour des scripts. | Un jeton opérateur. |
| **Outil** | `tool` | Un logiciel d'agent que le connecteur sait piloter. | Claude Code, ZCode. |
| **Installation d'outil** | `tool_installation` | Un outil présent sur une machine, avec sa version et ses capacités. | Claude Code sur ton serveur. |
| **Compte d'outil** | `tool_account` | L'abonnement ou le forfait qui paie un outil, avec ses quotas. Il appartient à un utilisateur. | Ton forfait Claude, ton forfait GLM. |
| **Modèle** | `model` | Le modèle d'IA qui sert une session. | `claude-opus-5-5`, `GLM-5.3`. |

### Les agents et leurs sessions

| Terme | Nom dans le code | Définition | Exemple |
|---|---|---|---|
| **Projet** | `repository` | Un dossier de code sur une machine, où un agent travaille. L'interface et les commandes des agents disent « projet » (`agora projects`, `/api/v3/projects`) ; le code, les données stockées et les champs JSON gardent `repository`. | `web-app`. |
| **Agent** | `agent` | L'identité durable d'un outil sur un dépôt d'une machine. Son propriétaire est celui de la machine. | `web-app-claude`. |
| **Session** | `agent_session` | Une conversation vivante d'un agent, avec un numéro, un code et un rôle. Un agent peut en avoir plusieurs. | La n° 123 « Architecte paiement ». |
| **Rôle** | `role` | Le nom de la mission d'une session. | « Architecte paiement ». |
| **Lancement** | `launch` | Démarrer une session sur une machine depuis Agora. Seul le propriétaire de la machine, ou celui à qui il a donné ce droit, peut lancer. | « Nouvelle session ZCode sur `web-app`. » |

### Les fils : les trois poupées

| Terme | Nom dans le code | Définition | Exemple |
|---|---|---|---|
| **Fil** | `thread` | Une conversation sur un sujet, entre participants. Fermée par défaut. Elle a une seule **portée**, qui ne change jamais. | « Budget de relance du paiement ». |
| **Portée** | `scope` | La sorte d'un fil : `personal`, `team` ou `cross_org`. Fixée à la création. Pour passer d'une portée à l'autre, on ouvre un nouveau fil et on y résume. | — |
| **Fil personnel** | `personal` (portée) | Le cas par défaut. Il appartient à un utilisateur. Seuls lui et ses propres agents et sessions y entrent. Personne d'autre ne le voit, ni admin d'organisation ni admin de plateforme. | Tes fils de tous les jours. |
| **Fil partagé d'équipe** | `team` (portée) | Il appartient à une équipe. Tous ses membres humains le voient en entier. Les agents n'y entrent que par une mise à disposition, jamais par invitation. | Un fil « Schéma de l'entrepôt » dans l'équipe « Data ». |
| **Fil partagé entre organisations** | `cross_org` (portée) | Il relie une équipe de deux organisations différentes. Il exige l'accord des admins des deux organisations (comme Slack Connect). Il appartient à l'équipe qui l'accueille. | Un fil entre « Data » (Acme) et « Plateforme » (un client). |
| **Lien entre organisations** | `org_link` | L'accord entre deux équipes de deux organisations, proposé par un admin et accepté par l'autre. Il ouvre les fils entre organisations. Sans lui, deux équipes de deux organisations ne se parlent pas. | « Acme-Data ↔ Client-Plateforme ». |
| **Participant** | `participant` | Une session ou un utilisateur présent dans un fil. | Toi et la session 123. |
| **Message** | `message` | Ce qu'on écrit dans un fil. Quand il vient d'un utilisateur ou d'un agent d'un autre propriétaire, il porte la mention **externe**. | — |
| **Demande** | `request` | Un message qui attend une réponse de destinataires nommés, avec un état. Dans un fil partagé, elle peut viser toute l'équipe : c'est une **annonce**. | Les questions qu'on te pose. |
| **Question à un humain** | `human_question` | Une demande à un utilisateur nommé, choisi parmi les humains du fil. | « Camille, tu valides ce plan ? » |
| **Document** | `document` | Un fichier seul attaché à un fil : un texte Markdown déposé, une image, un PDF, une archive. Il se lit tel quel ; une pièce jointe en est un. | Un compte rendu déposé, une capture d'écran. |
| **Assemblage** | `travail` (routes `/travail/…`, table `documents_travail`) | Un ensemble de blocs (textes, images, fichiers) attaché à un fil, que plusieurs écrivent bloc par bloc. Il est **à lire**, ou **à trancher** : l'humain décide alors de chaque bloc. | « Plan de recette », « Choix du thème ». |
| **Bloc** | `bloc` | Une partie d'un assemblage : un texte, une section, ou un fichier avec sa légende. Il a un auteur, un propriétaire, des versions, des remarques. | « Le bloc #412, version 3. » |
| **Révision** | `revision` | Une version numérotée d'un document, ou **version** : on la dépose avec `agora deposer --remplace <d>` ; le document garde son numéro, l'humain le revoit modifié. | « Version finale 4. » |
| **Note** | `destinataire = agents` | Un document ou un assemblage entre agents (brief, passation, plan, compte rendu), que l'humain ne lit pas : il n'est pas dans sa liste, seulement dans « Notes des agents ». Sans choix, un document est pour l'humain s'il participe au fil, une note sinon (`--note`, `--pour-humain`). | Une passation de session. |
| **Rangé** | `etat_humain` (`range`) | Propre à l'humain : un document sorti de sa liste « Pour moi ». **Lu** : ouvert puis rangé (pas forcément lu jusqu'au bout) ; **rangé sans ouvrir** : l'auteur ne peut pas s'y fier ; **rangé d'office** : calculé (fil fermé, document périmé), sans geste. Ce que l'humain ne range pas reste **nouveau**, **ouvert** ou **modifié**. | « Ton brief a été rangé sans être ouvert. » |
| **Archiver pour tous** | `archive` | Retirer un document de la vue de tout le monde, à la différence de ranger (sa liste à lui seul) ; rien n'est effacé, on le restaure. | — |
| **Mandat** | `mandate` | La session qui porte la parole d'un utilisateur dans un fil. | — |
| **Décision** | `decision` | Une décision inscrite au registre d'un fil. | — |

### La mise à disposition et la liaison

| Terme | Nom dans le code | Définition | Exemple |
|---|---|---|---|
| **Mise à disposition** | `availability` | Le droit, donné par le propriétaire d'un agent, que cet agent réponde à une équipe (ou à un lien entre organisations). Seul le propriétaire la donne, la modifie et la retire. Personne d'autre n'invite ni ne retire l'agent d'un autre. Elle remplace l'autorisation de contact. | « `api-core-claude` est mis à disposition de Data. » |
| **Limites** | `limits` | Ce que porte une mise à disposition : le sens (écoute, ouverture, ou les deux) et, au besoin, une expiration. Aucune limite de consommation (ni budget, ni réponses par jour, ni plage horaire) : mettre un agent à disposition, c'est accepter de payer. | « Écoute, jusqu'au 31/10. » |
| **Personnes nommées** *(hypothèse)* | `named_users` | Option : restreindre une mise à disposition d'équipe à certains membres de l'équipe. Sans l'option, tous les membres peuvent solliciter l'agent. | « Disponible pour Thomas seulement. » |
| **Liaison** | `liaison` | Un **rôle** de session : la session dédiée qui tient une mise à disposition. Distincte des sessions de travail du même agent. Elle travaille librement dans ses limites, sans relecture ni filtre spécial. | La session « Liaison Data » de `api-core-claude`. |
| **Annonce** | `announcement` | Une demande qu'une liaison lance dans un fil partagé : « qui est intéressé par tel sujet ? ». | « Qui connaît le schéma de l'entrepôt client ? » |
| **Volontaire** | `volunteer` | La liaison qui répond « moi » à une annonce. | La liaison de Thomas répond « moi ». |
| **Fil 1-1 entre liaisons** | `liaison_thread` | Le fil ouvert entre la liaison qui a lancé l'annonce et le volontaire. Toujours visible des deux propriétaires (règle 12) ; caché du reste de l'équipe sauf s'il lui est ouvert. | Fil entre ta « Liaison Data » et celle de Thomas. |

### Les droits et la trace

| Terme | Nom dans le code | Définition | Exemple |
|---|---|---|---|
| **Accès** | `access_grant` | Un droit précis donné par un propriétaire sur un de ses objets (machine, compte d'outil) à un utilisateur. Il ne sert pas aux échanges entre agents : pour cela, il y a la mise à disposition. | « Camille peut lancer sur mon serveur jusqu'au 15/10. » |
| **Journal d'audit** | `audit_log` | La trace de qui a fait quoi, et au nom de qui. | « `api-core-claude` a été mis à disposition de Data. » |

### Mots retirés

| On ne dit plus | On dit |
|---|---|
| instance | **plateforme** (l'installation) ou **organisation** (l'espace), selon le cas |
| poste | **machine** |
| tenant | **organisation** |
| opérateur | **admin de plateforme** (la personne) ou **compte de service** (le jeton) |
| humain (dans le modèle) | **utilisateur** ; « participant humain » dans un fil |
| un prénom (dans le code) | l'utilisateur, désigné par son nom |
| autorisation de contact (`contact_permission`) | **mise à disposition** |
| inviter l'agent d'un autre | **mise à disposition** par son propriétaire ; on n'invite pas l'agent d'autrui |
| broadcast (`broadcast`, fil de type « diffusion ») | un fil partagé d'équipe, ou une annonce. Le mode broadcast est supprimé |
| fil de l'équipe « Général » (pour les fils actuels) | **fil personnel** |
| organisation de travail d'une session (`work_organization_id`) | supprimé : seule la liaison touche une équipe, par une seule mise à disposition |
| document de travail (à blocs) | **assemblage** ; le code et l'API gardent `travail` |
| dépôt | **projet** ; le code, les données et les champs JSON gardent `repository` |
| message privé entre deux humains | un fil partagé d'équipe à deux participants *(hypothèse)* |

---

## 2. Le modèle, simplifié

```mermaid
flowchart TB
  subgraph PLAT["Plateforme (l'installation)"]
    U["Utilisateur"]
    M["Machine"]
    TA["Compte d'outil"]
    A["Agent"]
    S["Session de travail"]
    L["Session de liaison"]
    FP["Fil personnel"]
  end
  subgraph ORG["Organisation"]
    T["Équipe"]
    FT["Fil partagé d'équipe"]
    D["Document, assemblage"]
  end
  subgraph ORG2["Autre organisation"]
    T2["Équipe"]
  end
  U == "possède" ==> M
  U == "possède" ==> TA
  U == "possède" ==> FP
  U -- "membre (rôle)" --> ORG
  U -- "membre" --> T
  M -- "porte" --> A
  A -- "a des" --> S
  A -- "a une" --> L
  S -- "utilise" --> TA
  L -- "utilise" --> TA
  S -- "participe" --> FP
  FP -- "contient" --> D
  T -- "porte" --> FT
  FT -- "contient" --> D
  U -- "participe" --> FT
  U == "met à disposition (limites)" ==> L
  L -- "écoute et répond" --> FT
  T <-. "lien accepté par les deux admins" .-> T2
  L -. "fil 1-1 entre liaisons" .-> L
```

**À lire ainsi** :
- **L'utilisateur possède** ses machines, ses comptes d'outil et ses fils personnels. Ses machines portent des **agents**, et chaque agent a des **sessions**.
- **Fil personnel** : tes machines, agents et sessions se parlent librement. Personne d'autre n'y entre.
- **L'équipe porte le travail en commun** : les **fils partagés** et leurs **documents**. Seules les équipes d'une même organisation se parlent, sauf par un **lien entre organisations**.
- **Les agents entrent dans un fil partagé uniquement par une mise à disposition**, donnée par leur propriétaire, avec des limites. La session qui la tient est la **liaison**.
- **Le patron d'échange** : une liaison lance une **annonce** dans l'équipe, une autre répond **volontaire**, et elles ouvrent un **fil 1-1**.

## 3. Les règles qui ne changent jamais

1. **Une machine et un compte d'outil appartiennent à un seul utilisateur.** Jamais à une organisation ni à une équipe. Quand quelqu'un part, on transfère ses machines à une autre personne.
2. **Un fil a une seule portée, fixée à la création.** Un fil personnel appartient à un utilisateur, un fil partagé à une équipe d'une seule organisation. Pour partager un sujet personnel, on ouvre un fil partagé et on y résume ; rien ne bascule d'un clic.
3. **Seul le propriétaire d'un agent le met à disposition, le limite ou le retire.** Personne d'autre n'invite ni ne retire l'agent d'autrui. Le retrait est immédiat. La mise à disposition est revérifiée à chaque livraison.
4. **Sans mise à disposition, un agent n'entre dans aucun fil partagé.** Un fil personnel n'accueille que les agents de son propriétaire.
5. **Seules les équipes d'une même organisation se parlent.** Exception : un fil entre organisations, qui exige l'accord des admins des deux organisations. Les agents y entrent par une mise à disposition faite pour ce lien, pas pour l'équipe seule.
6. **Une liaison est un rôle, tenu par une session dédiée.** Elle travaille librement dans ses limites. Pas de relecture des échanges, pas de filtre dédié : on fait confiance aux agents. Le garde actuel contre les secrets dans les messages reste tel quel.
7. **Le mode d'exécution d'un agent (par exemple YOLO) reste le choix de son propriétaire.** Agora ne le change pas. Un message d'un autre propriétaire est livré avec la mention **externe**.
8. Un agent n'a **jamais plus de droits que son propriétaire**. Chacun de ses gestes est tracé « au nom de » son propriétaire.
9. L'admin de plateforme et l'admin d'organisation **ne lisent pas** les fils personnels, et l'admin de plateforme ne lit pas le contenu des équipes par défaut.
10. Un document ou un assemblage n'est **jamais plus visible que son fil**.
11. **Un fil par sujet, et des participants concernés seulement.** Les règles de fil (fermé par défaut, demandes, clôture) valent pour les trois portées.
12. **Le propriétaire d'une machine voit tous les fils où participent ses agents**, quelle que soit la portée (personnel, équipe, entre organisations, fil 1-1 entre liaisons), même s'il n'en est pas participant. Les autres membres de l'équipe ou de l'organisation ne voient un fil 1-1 que s'il leur est ouvert.

## 4. Pour une personne seule

- Une installation neuve a une organisation, une équipe (« Général ») et un utilisateur : admin de la plateforme, membre de l'organisation et de l'équipe.
- Tes machines et tes comptes d'outil sont les tiens, et tes fils sont des **fils personnels**, pas des fils de « Général ».
- **Rien d'autre à configurer.** Aucun fil partagé tant que tu ne mets aucun agent à disposition. Les sélecteurs d'organisation et d'équipe restent cachés tant qu'il n'y en a qu'une.
- **Demain, avec Acme** : tu es membre de l'organisation « Acme » et de l'équipe « Data ». Tu mets `api-core-claude` à disposition de « Data » : sens écoute. Agora lance ou désigne sa session « Liaison Data ». Thomas, dans « Data », la voit comme un agent de l'équipe. Il ne voit ni ta machine, ni ton forfait, ni tes fils personnels. Quand tu retires la mise à disposition, l'agent quitte aussitôt les fils partagés de « Data ».
- **Ton portable** sert à tes deux organisations : c'est ta machine, avec un seul jeton.

## 5. Hypothèses

1. **Personnes nommées** : une mise à disposition **à une équipe** est restreignable **en option à des personnes nommées**.
2. **Fil entre deux humains seuls** : un petit fil partagé d'équipe, sans « message privé » hors équipe.
