"""Interface reads: « Réseau » view (overview), Ariane thread, "For You", recent messages,
silent sessions and account quotas (header; their history). See `routes/ui/__init__.py` for
the module's overview.
"""

import asyncio
from typing import Optional

from fastapi import APIRouter, Depends, Query, Request

from ... import actor, clock, context, responses
from ...compat import routes as v3
from ...auth import MachineAuth, require_operator
from ...db.people import is_platform_admin
from ...db.threads import thread_scope as pdb
from ...errors import AgoraError
from ...services import activity as activity_svc, model_selection as arbitration_svc, capabilities, usage, machines as machines_svc, silent_sessions, ui as ui_svc, network_view
from . import access, passkeys

router = APIRouter()


def _served(method: str, path: str, result):
    return v3.contract(method, "/api/v3/ui" + path, result)



# -- « Réseau » view (it replaces the old watch view and map) --
#
# The logic lives in `services/vue_reseau.py`, the periods and Paris days in
# `domain/periodes.py`.

@router.get("/api/v3/ui/overview", tags=["interface"])
async def ui_overview(request: Request,
                      window_h: int = Query(3),
                      op: MachineAuth = Depends(require_operator)):
    """Tout ce que lit la vue Reseau, en requetes sobres (la vue
    se rafraichit toutes les 20 s) :

    - `window` : la periode unique de l'ecran d'ensemble —
      `window_h` vaut 3 (defaut), 24, 168, 720 ou 0 (depuis toujours), toute
      autre valeur est refusee (422). Compteurs, seuils, sessions et fils de la
      periode, series par tranche et trois derniers messages (voir
      `services/vue_reseau.fenetre`). Chaque session de la periode porte son
      `modele` servi, mesure par son connecteur (le dict
      `mesures` le dit deja avec son age). `window.humains`
      liste TOUS les agents humains (memes muets : ils n'ont ni session ni
      presence a filtrer), avec leurs messages et fils de la periode, et
      chaque fil porte ses `humains` qui y ont parle ; `counts.humains` les
      compte. Une chaine de relais est une seule session
      (`relayee`, `chaine`, `relais_codes`). `recents`, les
      messages des `thresholds.recents_min` dernieres minutes, par session,
      par fil et par participant d'un fil. Chaque session et
      chaque humain d'un fil (`threads[].sessions[]`, `threads[].humains[]`)
      porte sa `series`, ses messages dans ce fil, sur les memes tranches que
      la `series` du fil. Champs en plus : `window.series`, les
      messages de TOUS les fils de la periode par tranche (la frise) ;
      `threads[].series_recente`, les messages du fil des 2 dernieres heures
      sur la grille `window.recente` (5 min, celle du 3 h : la chaleur du
      direct) ; le 30 j commence au premier message s'il est plus recent.
    - `now` et `window_s` : l'heure du serveur et la fenetre du pouls, pour
      que l'interface calcule les ages sans dependre de son horloge.
      `now` ne part plus (il changeait a chaque lecture, le 304 des lectures
      etait mort) — l'interface lit l'heure du serveur dans l'en-tete `Date`
      de chaque reponse, et recalcule `window.since` de `h` quand la periode
      est a tranches (3 h, 24 h, 7 j ; les periodes en jours gardent leur
      `since`, ancre a minuit de Paris).

    Plus de `items`, `links`, `agents`, `activity` ni
    `top_threads` (ni `froids`, `links_h`) — aucun ecran ne les lisait.

    « mes machines » — les sessions et lignes humaines de
    l'utilisateur connecte, les fils qu'il voit. Un fil
    d'equipe seulement si une de ses liaisons y est admise ; chaque fil porte
    `partage` (equipe, visibilite ; null : personnel) et ses `externes`
    (auteurs d'autrui : nom, proprietaire, messages), chaque session
    `liaison` (ses equipes). Un agent d'autrui n'y montre ni handle, ni
    machine, ni depot.
    """
    return responses.direct(_served("GET", "/overview", await network_view.vue(
        request.app.state.db, context.current(), window_h, user_id=op.user_id)))


# -- "For You": the user's questions and threads ----------------------------------------
#
# The operator half of the merge of the former secretary app into Agora. The user has no
# session: they write through the interface, on behalf of their human agent, and only in the
# threads a human takes part in. Answers close the request (the first result is the
# authoritative one) and enter the thread as messages signed by the human: `author_session`
# NULL, which the schema admits (only system messages require a NULL author). No secret guard
# any more; `?allow_secret_like=true` is still accepted, without effect.

@router.get("/api/v3/ui/recent", tags=["interface"])
async def ui_recent(request: Request, after: Optional[int] = Query(None, ge=0),
                     delivered_after: Optional[str] = Query(None, max_length=40),
                     since_s: Optional[int] = Query(None, ge=1, le=ui_svc.RESUME_MAX_S),
                     op: MachineAuth = Depends(require_operator)):
    """Les messages depuis `after`, sans contenu : de quoi faire partir une
    boule de l'auteur vers le fil dans la vue Reseau (
    « le plus proche du temps reel possible »). Ceux des fils
    que voit l'utilisateur connecte. Ceux des fils de Reseau ;
    le message d'un agent d'autrui part sans handle ni code de session,
    marque `externe` (le navigateur anime le trait de la liaison).

    Avec `livre_apres` (un `livre_le` deja rendu), les
    `livraisons` — un fil a livre a une session (`thread_receipts` : le
    message est entre dans son contexte, poussee ou sondage) — posees depuis,
    avec une marge (`messages.LIVRAISONS_MARGE_S`) : le navigateur deduit les
    doublons par `upto`. Chacune : `session_code`, `thread_id`, `upto` (dernier
    message recu), `at`. Sans `livre_apres` : seulement `livre_le`, point de
    depart. Une heure illisible : 422.

    `depuis_s` (1 a 60, sans `after`) — la reprise de la vue
    (entree sur Reseau, retour d'une page cachee) : les messages et les
    livraisons des `depuis_s` dernieres secondes seulement, l'arriere plus
    ancien n'est pas rendu. Sans effet avec `after`."""
    db = request.app.state.db
    # Deliveries BEFORE messages: a receipt only covers messages already written, which the
    # message read that follows therefore also sees.
    liv = {"livre_le": clock.format_dt(clock.now_dt())}
    since_messages = None
    if since_s is not None and after is None:
        since_messages, since_delivery = ui_svc.bounds_resume(clock.now_dt(), since_s)
        liv = await ui_svc.deliveries(db, since_delivery)
    elif delivered_after is not None:
        try:
            depuis = clock.parse(delivered_after)
        except ValueError:
            raise AgoraError(422, "livre_apres_invalide",
                             why=f"livre_apres={delivered_after!r} is not a readable timestamp.",
                             what_to_do="Return the `livre_le` from the previous response.")
        liv = await ui_svc.deliveries(db, depuis)
    thread_set = await pdb.network_threads(db, op.user_id)
    r = {**await ui_svc.recents(db, after, thread_set, since_messages), **liv}
    out = network_view.visible_recent(r, thread_set, op.user_id)
    out["activite_rev"] = await activity_svc.fingerprint(db, user_id=op.user_id)
    return _served("GET", "/recent", out)


@router.get("/api/v3/ui/for-you", tags=["interface"])
async def ui_for_you(request: Request,
                      op: MachineAuth = Depends(require_operator)):
    """Ce qui attend l'utilisateur connecte (
    dans les fils qu'il voit), en trois morceaux legers :

    - `questions` : les demandes ouvertes adressees a ses lignes humaines
      (sa ligne n'est pas finie, la demande ni supprimee ni retiree, le fil
      encore ouvert), avec le corps de la question (`options`,
      `recommandee`), son horodatage (`created_at`, l'age se lit cote
      client) et `late` (la meme regle que les demandes de
      l'operateur) ;
    - `fils` : ceux ou une de ses lignes humaines participe, non archives, du plus recemment
      actif au plus ancien, avec jusqu'a 3 extraits (resume ou debut du
      contenu, 200 caracteres au plus, auteur et age). Chaque
      fil porte aussi `last_message_author` (handle, `nom@agora` pour un
      humain, null pour une ligne systeme), `last_message_kind`
      (`message`, `demande`, `systeme`, ou null), `last_message_muet`
      (`events.sans_livraison`) et `last_visible_message_id` ;
    - `badge` : le nombre de questions ouvertes, ce que l'onglet affiche
      (plus les demandes de compactage ouvertes) ;
    - `compactages` : les demandes « tape /compact » ouvertes
      de ses sessions ;
    - `sessions_contexte` : ses sessions ouvertes qui mesurent
      leur contexte, la plus remplie d'abord, avec leur jauge ;
    - `demandes_entree` : les demandes d'entree des sessions
      d'agent dans les fils qu'il a crees (la derniere par session, tant
      qu'elle n'y est pas entree, fil non archive, moins de
      `invitations.attente_h` heures) ; l'inviter : POST
      /v2/ui/threads/<id>/participants `{"participant": ref}`. Comptees
      dans `badge`.
    - `connexions_nouvelles` : ses connexions reussies depuis
      une IP jamais vue, pas encore marquees vues (POST
      /v2/ui/connexions/<id>/vu) ; comptees dans `badge`.
    - `enrolements` : administrateur de plateforme seulement,
      les demandes d'enrolement en attente (`user_code`, `machine`, `kind`,
      `requested_ip`, `requested_at`, `age_min`, `expires_in_s`), a approuver
      a l'ecran #enrolements ; comptees dans `badge`.
    - `facteurs_changes` : ses passkeys ajoutees ou retirees,
      pas encore marquees vues (POST /v2/ui/facteurs/alertes/<id>/vu ;
      `id`, `at`, `action`, `kind`, `label`, `ip`, `origine`, `navigateur`,
      `texte`) ; comptees dans `badge`.
    - `code_court` : sa session a ete ouverte avec un code
      d'avant la regle des 8 caracteres ; `code_a_definir` : la commande
      qui en pose un nouveau, sur Sentinel.
    - `documents` : les documents de travail modifies depuis
      sa derniere visite, meme forme et meme ordre que `GET /v2/ui/documents`
      (`nouveautes` : `ajoutes`, `modifies`, `remarques`, `reponses`). Pas
      comptes dans `badge`.
    """
    db = request.app.state.db
    # What is waiting for the signed-in user, within their scope.
    out = await ui_svc.pour_toi(db, context.current(), clock.now_dt(),
                                user_id=op.user_id,
                                human_ids=[h["id"] for h in await actor.humans_of(db, op)])
    connexion = await access.pour_toi(db, op, request)
    # Sign-in methods added or removed, not seen yet.
    factors = await passkeys.pour_toi(db, op)
    # Pending enrollment requests, for the platform administrator alone (they are the one who
    # approves, `require_admin_plateforme`); and those that name their account.
    enrol = (await machines_svc.enrollments_for_you(db, clock.now_dt(), op.user_login)
             if op.kind == "interface" and await is_platform_admin(db, op.user_id) else [])
    out.update(connexion, enrolements=enrol, facteurs_changes=factors,
               badge=out["badge"] + len(connexion["connexions_nouvelles"]) + len(enrol)
               + len(factors))
    return responses.direct(_served("GET", "/for-you", out))


# -- silent sessions ---------------------------------------------------------------
#
# The "where does it stand?" group mode: in one click the user nudges the sessions that have
# said nothing for a long time in their threads. NO automatic wake-up: this route only READS;
# the sending comes from the client through POST /v2/ui/message, one message per thread, the
# user's gesture. Query, rule and view under db/, domain/ and services/.

@router.get("/api/v3/ui/silent-sessions", tags=["interface"])
async def ui_silent_sessions(request: Request,
                              threshold_min: int = Query(silent_sessions.THRESHOLD_MIN, ge=5,
                                                     le=24 * 60),
                              op: MachineAuth = Depends(require_operator)):
    """Les sessions muettes des fils de l'utilisateur, pour le bouton
    groupe « Où ça en est ? » de « Pour toi » : lecture seule, rien n'est
    envoye ni reveille ici. Un fil = `{thread_id, subject, sessions}` ; une
    session porte son `adresse` (`handle#code`, le `pour` de POST
    /v2/ui/message) et `muette_min`. Regle : `domain/silent_sessions.py`."""
    return _served("GET", "/silent-sessions", await silent_sessions.read(request.app.state.db, clock.now_dt(), threshold_min,
                                                                          user_id=op.user_id))


# -- account quotas -----------------------------------------------------------------
#
# The compact indicator of the header: for each account, the last real measurement of its
# windows (5 h, week). The same view as « Postes » (`vue_compte`), but without the
# directory: the header reloads at its own pace without redoing machines, sessions and
# inventories. Operator only.

@router.get("/api/v3/ui/quotas", tags=["interface"])
async def ui_quotas(request: Request,
                    op: MachineAuth = Depends(require_operator)):
    """Les comptes et leurs fenetres de quota, pour
    l'indicateur de l'en-tete : `now` (l'heure du serveur) et `comptes`, la
    meme vue que les comptes de `GET /v2/postes` — fenetres avec
    `utilisation`, `remise_le`, `mesure_le`, `fiabilite` —, sans les postes
    ni les sessions. Rien n'est estimé : une fenetre jamais mesurée ne sort
    pas. Les comptes d'outil de l'utilisateur
    connecte seulement."""
    return _served("GET", "/quotas", await capabilities.quotas_of(request.app.state.db, op.user_id))


# -- the model arbiter -----------------------------------------------------------------
#
# The pressures of the subscriptions and, per intelligence level of the catalog (10 light →
# 40 summit), the (model, account) pair the arbiter recommends, with its explanation in plain
# words, for display and traces.

@router.get("/api/v3/ui/model-selection", tags=["interface"])
async def ui_arbitration(request: Request,
                       op: MachineAuth = Depends(require_operator)):
    """`comptes` (la pression de chacun, de ses fenêtres mesurées)
    et `niveaux` (le rang du catalogue -> modèle recommandé, compte porteur,
    pression, `explication` du choix — équivalents écartés compris). Les
    comptes de l'utilisateur connecté seulement ; vide sans mesure."""
    return _served("GET", "/model-selection", await arbitration_svc.vue(request.app.state.db, op.user_id))


# The history: the log of the measurements received, for the header's mini-curve and delta.
# `depuis` in minutes, two hours by default (the curve's window); seven days at most, which
# is the database's own retention.
SINCE_MIN_DEFAULT = 120
SINCE_MIN_MAX = 7 * 24 * 60


@router.get("/api/v3/ui/quotas/history", tags=["interface"])
async def ui_quota_history(request: Request,
                               since: int = Query(SINCE_MIN_DEFAULT, ge=1,
                                                   le=SINCE_MIN_MAX),
                               op: MachineAuth = Depends(require_operator)):
    """Les mesures de quota recues depuis `depuis` minutes,
    pour la tendance de l'en-tete : `now`, `depuis_min` et `mesures`, une
    liste plate du plus ancien au plus recent — chaque point `{compte_id,
    fenetre, utilisation, remise_le, mesure_le}` est une mesure REELLEMENT
    recue du connecteur (une par fenetre a chaque poussee, purgee au-dela de
    7 jours) ; rien d'estime, une API muette rend une liste
    vide. Les comptes de l'utilisateur connecte seulement."""
    return responses.direct(_served("GET", "/quotas/history", await capabilities.history_of(
        request.app.state.db, op.user_id, since)))


# -- session consumption -------------------------------------------------------------------
#
# The « Consommation » toggle of the Sessions view (the user wants to see, without asking
# again, who consumes: open sessions first, charts, links to the threads). Read only: tokens
# counted during the window (per-minute measurement), sessions of the signed-in user; the
# logic lives in `services/consommation.py`.

@router.get("/api/v3/ui/usage", tags=["interface"])
async def ui_usage(request: Request,
                          window: str = Query("24h", pattern="^(24h|7d)$"),
                          op: MachineAuth = Depends(require_operator)):
    """La consommation des sessions de l'utilisateur sur la fenêtre
    : `totaux` (sessions, ouvertes, jetons, requêtes, la part par moteur), la
    table `sessions` (ouvertes en tête, puis jetons décroissants ; chaque ligne
    porte dépôt, modèle, moteur, lanceur, fil et sujet du fil), et les
    regroupements `depots` / `fils` / `modeles` / `lanceurs` (12 au plus, par
    jetons décroissants). Jetons = entrée + sortie + cache comptés pendant la
    fenêtre : le cache lu domine, c'est une mesure d'activité, pas une facture ;
    les sessions hors connecteurs ne comptent pas. La couleur d'un dépôt est sa
    case du palet Réseau (`couleur`), absente sans ligne posée."""
    return _served("GET", "/usage", await usage.usage_of(request.app.state.db, op.user_id,
                                                         v3.stored_value("usage.window", window)))
