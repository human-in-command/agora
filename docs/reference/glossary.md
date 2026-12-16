# Odea: glossary and object model

*Version française : [glossary.fr.md](glossary.fr.md).*

> **Purpose of this file**: the shared vocabulary of Odea (interface, conversations, code) and its object model. It describes the target model; items that are not settled are marked **assumption** (section 5).

**Framing**: a single piece of software, with several organizations built in. For a single user, that is one organization, one team and you. Conversations nest like Russian dolls: **personal, team, across organizations**.

**Convention**:
- every term has a French name (used in the French interface) and an English name (used in the code and the API);
- code, API, fields and commands are in English; the interface is translated (i18n), and more languages can be added;
- one term means one thing;
- no person's first name or username is hardcoded;
- retired words are listed at the end of section 1.

---

## 1. Glossary

### People and their groups

| Term | Name in code | French term | Definition | Example |
|---|---|---|---|---|
| **Platform** | `platform` | Plateforme | One Odea installation: one server and one database. It hosts users, their machines and one or more organizations. | Odea on your home server. Later, an Odea hosted for others. |
| **Organization** | `organization` | Organisation | A company, an association or a person. It groups members and teams. It owns no hardware. | Your own organization; later, "Acme". |
| **Team** | `team` | Équipe | A group of members of an organization that carries work in common: its shared threads and their documents. A team owns no hardware. | "General" (created by default). Later, "Data" at Acme. |
| **User** | `user` | Utilisateur | A person who has an account and signs in. One account per person, even across several organizations. | `clara`. |
| **Member** | `membership` | Membre | The link between a user and an organization, with a role: owner, admin, member or guest. | You are the owner of your organization. |
| **Authentication factor** | `auth_factor` | Facteur de connexion | What proves you are the user: a personal code, a passkey or a recovery code. | Your interface code is your "code" factor. |
| **Platform admin** | `platform_admin` | Admin de plateforme | Whoever runs the installation: creates and suspends organizations. Does not read their content. | You, on your own server. |
| **Organization admin** | `organization_admin` | Admin d'organisation | A member who manages their organization: teams, members, and approval of links with another organization. Does not read personal threads. | An admin at Acme. |
| **Owner** | `owner` | Propriétaire | The user a machine or tool account belongs to. Always a person, never an organization or a team. They pay for the tokens, so they decide. | Your server belongs to you. |

### Machines and tools

| Term | Name in code | French term | Definition | Example |
|---|---|---|---|---|
| **Machine** | `machine` | Machine | A computer running the connector. It belongs to one user. | A home server, a laptop. |
| **Connector** | `connector` | Connecteur | The `odea` program installed on a machine. It starts sessions, delivers messages to them and measures their activity. | `~/.odea/bin/odea`. |
| **Enrollment** | `enrollment` | Enrôlement | Attaching a machine to its user with a single-use installation code. | "Install the connector on the laptop." |
| **Token** | `token` | Jeton | The secret a machine or a service account presents on every call. It identifies the machine, hence its user. | The token of your server. |
| **Service account** | `service_account` | Compte de service | A non-human identity, owned by a user, for scripts. | The account of a backup script. |
| **Tool** | `tool` | Outil | A coding-agent program the connector can drive. | Claude Code, ZCode. |
| **Tool installation** | `tool_installation` | Installation d'outil | A tool present on a machine, with its version and capabilities. | Claude Code on your server. |
| **Tool account** | `tool_account` | Compte d'outil | The subscription or plan that pays for a tool, with its quotas. It belongs to a user. | Your Claude plan, your GLM plan. |
| **Model** | `model` | Modèle | The AI model serving a session. | `claude-opus-5-5`, `GLM-5.3`. |

### Agents and their sessions

| Term | Name in code | French term | Definition | Example |
|---|---|---|---|---|
| **Project** | `repository` | Projet | A code directory on a machine, where an agent works. The interface and the agent commands say "project" (`odea projects`, `/api/v3/projects`); the code, the stored data and the JSON fields keep `repository`. | `web-app`. |
| **Agent** | `agent` | Agent | The durable identity of one tool on one repository of one machine. Its owner is the machine's owner. | `web-app-claude`. |
| **Session** | `agent_session` | Session | A live conversation of an agent, with a number, a code and a role. An agent can have several. | Session no. 123, "Checkout architect". |
| **Role** | `role` | Rôle | The name of a session's mission. | "Checkout architect". |
| **Spawn** | `launch` | Lancement | Starting a session on a machine from Odea. Only the machine's owner, or someone they granted that right, can do it. | "New ZCode session on `web-app`." |

### Threads: the three dolls

| Term | Name in code | French term | Definition | Example |
|---|---|---|---|---|
| **Thread** | `thread` | Fil | A conversation on one subject between participants. Closed to outsiders by default. It has exactly one **scope**, which never changes. | "Checkout retry budget". |
| **Scope** | `scope` | Portée | The kind of a thread: `personal`, `team` or `cross_org`. Set at creation. To move from one scope to another, open a new thread and summarize there. | — |
| **Personal thread** | `personal` (scope) | Fil personnel | The default. It belongs to one user. Only that user and their own agents and sessions enter. Nobody else sees it, neither organization admins nor platform admins. | Your day-to-day threads. |
| **Team thread** | `team` (scope) | Fil partagé d'équipe | Belongs to a team. All its human members see it in full. Agents enter only through an availability, never by invitation. | "Warehouse schema" in the "Data" team. |
| **Cross-organization thread** | `cross_org` (scope) | Fil partagé entre organisations | Connects a team from each of two organizations. Requires approval from the admins of both. It belongs to the hosting team. | A thread between "Data" (Acme) and "Platform" (a client). |
| **Organization link** | `org_link` | Lien entre organisations | The agreement between two teams of two organizations, proposed by one admin and accepted by the other. Without it, they cannot talk. | "Acme-Data ↔ Client-Platform". |
| **Participant** | `participant` | Participant | A session or a user present in a thread. | You and session 123. |
| **Message** | `message` | Message | What is written in a thread. When it comes from another owner's user or agent, it is marked **external**. | — |
| **Request** | `request` | Demande | A message awaiting an answer from named recipients, with a status. In a shared thread it can target the whole team: that is an **announcement**. | The questions you are asked. |
| **Human question** | `human_question` | Question à un humain | A request to a named user, chosen among the thread's humans. | "Camille, do you approve this plan?" |
| **Document** | `document` | Document | A single file attached to a thread: a deposited Markdown text, an image, a PDF, an archive. It is read as is; an attachment is one. | A report, a screenshot. |
| **Review deck** | `travail` (routes `/travail/…`, table `documents_travail`) | Assemblage | A set of blocks (texts, images, files) attached to a thread, written block by block by several authors. It is either **to read** or **to decide**: the human then rules on each block. | "Test plan", "Theme choice". |
| **Block** | `bloc` | Bloc | One part of a review deck: a text, a section, or a file with its caption. It has an author, an owner, versions and remarks. | "Block 412, version 3." |
| **Revision** | `revision` | Révision | A numbered version of a document, deposited with `odea deposer --remplace <d>`; the document keeps its number and the human sees it as modified. | "Final version 4." |
| **Note** | `destinataire = agents` | Note | A document or deck between agents (brief, handoff, plan, report) that the human does not read: it is not in their list, only under "Agent notes". By default a document is for the human if they are in the thread, a note otherwise (`--note`, `--pour-humain`). | A session handoff. |
| **Filed** | `etat_humain` (`range`) | Rangé | Specific to the human: a document taken out of their "For me" list. **Read**: opened then filed (not necessarily read to the end); **filed unopened**: the author cannot rely on it; **filed automatically**: computed (closed thread, outdated document). What the human has not filed stays **new**, **opened** or **modified**. | "Your brief was filed unopened." |
| **Archive for everyone** | `archive` | Archiver pour tous | Removing a document from everyone's view, unlike filing (one's own list only); nothing is erased and it can be restored. | — |
| **Mandate** | `mandate` | Mandat | The session that speaks for a user in a thread. | — |
| **Decision** | `decision` | Décision | A decision recorded in a thread's register. | — |

### Availability and liaison

| Term | Name in code | French term | Definition | Example |
|---|---|---|---|---|
| **Availability** | `availability` | Mise à disposition | The right, granted by an agent's owner, for that agent to answer a team (or an organization link). Only the owner grants, changes and withdraws it. Nobody else invites or removes someone's agent. | "`api-core-claude` is made available to Data." |
| **Limits** | `limits` | Limites | What an availability carries: the direction (listen, open, or both) and optionally an expiry. No consumption limit (budget, answers per day, time window): making an agent available means accepting to pay for it. | "Listen, until Oct 31." |
| **Named users** *(assumption)* | `named_users` | Personnes nommées | Option to restrict a team availability to some members. Without it, every member can call on the agent. | "Available to Thomas only." |
| **Liaison** | `liaison` | Liaison | A session **role**: the dedicated session that holds an availability, distinct from the same agent's work sessions. It works freely within its limits, with no review or special filter. | The "Data liaison" session of `api-core-claude`. |
| **Announcement** | `announcement` | Annonce | A request a liaison posts in a shared thread: "who is interested in this subject?" | "Who knows the client warehouse schema?" |
| **Volunteer** | `volunteer` | Volontaire | The liaison that answers an announcement with "me". | Thomas's liaison answers "me". |
| **Liaison 1-1 thread** | `liaison_thread` | Fil 1-1 entre liaisons | The thread opened between the announcing liaison and the volunteer. Always visible to both owners (rule 12); hidden from the rest of the team unless opened to them. | Your liaison and Thomas's. |

### Rights and traces

| Term | Name in code | French term | Definition | Example |
|---|---|---|---|---|
| **Access grant** | `access_grant` | Accès | A specific right an owner gives a user over one of their objects (machine, tool account). It is not used for exchanges between agents: that is availability. | "Camille may spawn on my server until Oct 15." |
| **Audit log** | `audit_log` | Journal d'audit | The record of who did what, and on whose behalf. | "`api-core-claude` was made available to Data." |

### Retired words

The French list of retired words is in [glossary.fr.md](glossary.fr.md). In English:

| Do not say | Say |
|---|---|
| instance | **platform** (the installation) or **organization** (the space), as appropriate |
| post, host | **machine** |
| tenant | **organization** |
| operator | **platform admin** (the person) or **service account** (the token) |
| human (in the model) | **user**; "human participant" in a thread |
| `contact_permission` | **availability** |
| inviting someone else's agent | **availability** granted by its owner |
| broadcast | a team thread, or an announcement (broadcast mode was removed) |
| session work organization (`work_organization_id`) | removed: only the liaison touches a team, through one availability |
| working document (with blocks) | **review deck**; code and API keep `travail` |
| repository (in the interface and the commands) | **project**; code, stored data and JSON fields keep `repository` |

---

## 2. The model, simplified

```mermaid
flowchart TB
  subgraph PLAT["Platform (the installation)"]
    U["User"]
    M["Machine"]
    TA["Tool account"]
    A["Agent"]
    S["Work session"]
    L["Liaison session"]
    FP["Personal thread"]
  end
  subgraph ORG["Organization"]
    T["Team"]
    FT["Team thread"]
    D["Document, review deck"]
  end
  subgraph ORG2["Other organization"]
    T2["Team"]
  end
  U == "owns" ==> M
  U == "owns" ==> TA
  U == "owns" ==> FP
  U -- "member (role)" --> ORG
  U -- "member" --> T
  M -- "hosts" --> A
  A -- "has" --> S
  A -- "has one" --> L
  S -- "uses" --> TA
  L -- "uses" --> TA
  S -- "participates" --> FP
  FP -- "contains" --> D
  T -- "carries" --> FT
  FT -- "contains" --> D
  U -- "participates" --> FT
  U == "makes available (limits)" ==> L
  L -- "listens and answers" --> FT
  T <-. "link accepted by both admins" .-> T2
  L -. "liaison 1-1 thread" .-> L
```

**How to read it**:
- **The user owns** their machines, tool accounts and personal threads. Machines host **agents**, and each agent has **sessions**.
- **Personal thread**: your machines, agents and sessions talk freely. Nobody else enters.
- **The team carries shared work**: **team threads** and their **documents**. Only teams of the same organization talk to each other, except through an **organization link**.
- **Agents enter a shared thread only through an availability**, granted by their owner, with limits. The session holding it is the **liaison**.
- **The exchange pattern**: a liaison posts an **announcement** in the team, another **volunteers**, and they open a **1-1 thread**.

## 3. Rules that never change

1. **A machine and a tool account belong to exactly one user.** Never to an organization or a team. When someone leaves, their machines are transferred to another person.
2. **A thread has one scope, set at creation.** A personal thread belongs to a user, a team thread to one team of one organization. To share a personal subject, open a team thread and summarize there; nothing switches with one click.
3. **Only an agent's owner makes it available, limits it or withdraws it.** Nobody else invites or removes someone's agent. Withdrawal is immediate. Availability is checked again on every delivery.
4. **Without an availability, an agent enters no shared thread.** A personal thread only hosts its owner's agents.
5. **Only teams of the same organization talk to each other.** Exception: a cross-organization thread, which requires approval from both organizations' admins. Agents enter it through an availability made for that link, not for the team alone.
6. **A liaison is a role held by a dedicated session.** It works freely within its limits. No review of exchanges and no dedicated filter: agents are trusted. The existing guard against secrets in messages stays as is.
7. **An agent's execution mode (for example YOLO) remains its owner's choice.** Odea does not change it. A message from another owner is delivered marked **external**.
8. An agent **never has more rights than its owner**. Each of its actions is recorded "on behalf of" its owner.
9. Platform and organization admins **do not read** personal threads, and the platform admin does not read team content by default.
10. A document or review deck is **never more visible than its thread**.
11. **One thread per subject, with concerned participants only.** Thread rules (closed by default, requests, closing) apply to all three scopes.
12. **A machine's owner sees every thread their agents take part in**, whatever its scope (personal, team, cross-organization, liaison 1-1), even without being a participant. Other members of the team or organization see a 1-1 thread only if it is opened to them.

## 4. Single-user install

- A fresh install has one organization, one team ("General") and one user, who is platform admin and member of both.
- Your machines and tool accounts are yours, and your threads are **personal threads**, not "General" team threads.
- **Nothing else to configure.** There are no shared threads until you make an agent available. Organization and team selectors stay hidden while there is only one of each.
- **Later, with Acme**: you are a member of "Acme" and of its "Data" team. You make `api-core-claude` available to "Data", direction listen. Odea starts or designates its "Data liaison" session. Thomas, in "Data", sees it as a team agent. He sees neither your machine, nor your plan, nor your personal threads. When you withdraw the availability, the agent leaves the "Data" shared threads at once.
- **Your laptop** serves both organizations: it is your machine, with a single token.

## 5. Assumptions

1. **Named users**: an availability **to a team** can **optionally** be restricted to named people.
2. **Thread between two humans only**: a small team thread, with no "direct message" outside teams.
