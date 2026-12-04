"""Who may do what.

A single table for the rights of actions on a thread, read by the services. It
only speaks of KINDS OF ACTOR: what the caller is with regard to the thread:

- `createur`: the thread's creator identity (the session for a recent thread,
  the whole agent for an older one), still participating, or never joined (a
  "without me" thread: `creator_absent`, it keeps close, rename, set access);
- `mandataire`: the mandate holder (same identity rule), still participating;
- `participant`: a participant of the thread (at their identity level);
- `fil_libre`: an agent facing an OPEN thread (`domain/access`): reopens it
  without taking part;
- `heritier`: the successor of a participating session, read-only on a thread it
  did not inherit (`acces_fil.lisible`);
- `operateur`: the operator (the user's web interface, operator token), never a
  participant nor creator, one right per action;
- `humain`: the human through the web interface;
- `agent`: an agent session, participating or not (the actions that only require
  being an agent, such as opening a thread);
- `auteur`, `destinataire`: with regard to a REQUEST: its author, a recipient
  that has a status row;
- `lanceur`, `soi`: with regard to a SESSION spawned by Agora: the session that
  requested its spawn, the session itself (or the one that succeeded it by
  relaunch).

Constraints that belong to the THREAD (archived, already closed…) are not kinds:
they live in the service of the action.

Pure functions: instant unit tests, without database.
"""

from __future__ import annotations

from typing import Iterable, Optional

from .domain import thread_scope as dp

KINDS = ("createur", "mandataire", "participant", "operateur", "humain", "agent",
          "auteur", "destinataire", "lanceur", "soi", "fil_libre", "heritier")

# Action -> the kinds that do it WITHOUT formality. An action absent from the table
# has not gone through a service yet.
CAN = {
    # The creator closes without warning, the operator too (it is never the creator:
    # its conclusion is the only formality).
    "fermer": frozenset({"createur", "operateur"}),
    # Any participant reopens, the operator too. An agent also reopens an OPEN thread
    # without taking part (kind `fil_libre`, `genres_de`): otherwise `demander-entree`
    # -> `rejoindre` -> `rouvrir` went round in circles on a closed open thread.
    "rouvrir": frozenset({"participant", "operateur", "fil_libre"}),
    # The creator or the mandate holder renames; the operator any thread.
    "renommer": frozenset({"createur", "mandataire", "operateur"}),
    # Any participating session sets the goal; the operator too.
    "poser_but": frozenset({"participant", "operateur"}),
    # An agent session, or the human through the web interface; never the operator (it
    # is neither creator nor participant).
    "ouvrir": frozenset({"agent", "humain"}),
    # The creator alone used to bring a participant in; now any participant, each entry
    # recorded (system line and breadcrumb); the user's interface too (the human, or
    # the operator if no single human is declared), like removal.
    "inviter": frozenset({"participant", "humain", "operateur"}),
    # (closed thread, the human) one joins on one's own; what each may join is a
    # constraint of the thread (the service). Broadcast no longer exists: an agent
    # never joins on its own.
    "joindre": frozenset({"agent", "humain"}),
    # The thread's access (open / invitation): the creator; the participating human
    # (web interface) is a constraint of the thread (the domain).
    "regler_acces": frozenset({"createur"}),
    # A NON-participating agent session asks to join; "already a participant" is a
    # constraint of the thread (the domain).
    "demander_entree": frozenset({"agent"}),
    # Explicitly refuse a join request (with a short reason sent to the requester
    # through the breadcrumb trail): the same who can invite.
    "refuser_entree": frozenset({"participant", "humain", "operateur"}),
    # The creator alone; the user's interface (the human, or the operator if no single
    # human is declared). The creator may also target themselves (leaving, if another
    # participant remains: constraint of the thread,
    # services/thread_actions.decider_retrait). Any participant removes a THIRD PARTY, the action
    # recorded by its system line; never the creator by someone else, nor a human:
    # constraints of the thread (decider_retrait, participants.retrait_target). A
    # participating creator is covered (kind `participant`); the creator of a "without
    # me" thread (never joined) does not remove: they do not take part.
    "retirer": frozenset({"participant", "humain", "operateur"}),
    # Leaving a thread: removing ONESELF. Any participant, the human included: the
    # target is the caller (the service builds it, no body targets it). The last
    # participant does not leave; a leaving creator hands over creation: constraints of
    # the thread (services/fils/composition.quitter).
    "quitter": frozenset({"participant"}),
    # Any participant the user has just spoken to (floating mandate; fixed mode and
    # "already holder" are constraints of the thread).
    "prendre_mandat": frozenset({"participant"}),
    # Any participant records a decision; the "said by the user" mark is reserved to the
    # mandate holder.
    "inscrire_decision": frozenset({"participant"}),
    "dire_par_humain": frozenset({"mandataire"}),
    # A participant deposits.
    "deposer": frozenset({"participant"}),
    # Delete a deposit (document, attachment): a participant; "only their own" for an
    # agent is the rule of `domain/deposit_rules.peut_supprimer`.
    "supprimer_depot": frozenset({"participant"}),
    # Writing into a thread: a participant. The human only writes into a thread they
    # participate in.
    "poster": frozenset({"participant"}),
    # The recipient alone sets their status.
    "poser_statut": frozenset({"destinataire"}),
    # The author alone withdraws their request (their session, or the one that
    # succeeded it: constraint checked by the service).
    "retirer_demande": frozenset({"auteur"}),
    # Terminate a session spawned by Agora: the human, the operator, the session that
    # spawned it, or the session itself; no longer "any agent" (before: no rule, any
    # caller).
    "terminer": frozenset({"humain", "operateur", "lanceur", "soi"}),
    # Hand off a session: the button of the owning human (or operator); `agora relais`
    # (a session, never the operator): the same kinds as "terminate", the session
    # itself or the one that spawned it.
    "relayer": frozenset({"humain", "operateur", "lanceur", "soi"}),
    # The "participant otherwise 403" checks copied in the routes join the table.
    # Reading a closed thread (`acces_fil.lisible`): a participant, or the operator.
    # `heritier`: the successor of a participating session reads its closed threads
    # (read-only: this kind appears in no other action).
    "lire": frozenset({"participant", "operateur", "heritier"}),
    # Delete a message: any participant, or the operator (its only write right outside
    # the four thread actions, unchanged by this addition: routes/messages.py
    # delete_message).
    "supprimer_message": frozenset({"participant", "operateur"}),
    # Signal through the breadcrumb trail: a participant tells another agent it should
    # read this thread. Wired in `services/ariane.faire_signe` (the former check
    # `if me is None: raise non_participant`, copied by `fils.genres_de`).
    "signaler_ariane": frozenset({"participant"}),
}

# Action -> the kinds that do it WITH an explicit confirmation (`confirm: true`),
# the action then being marked as such.
WITH_CONFIRMATION = {
    # Another participant (mandate holder included) closes by confirming; the system
    # line says "who is not its creator".
    "fermer": frozenset({"participant", "mandataire"}),
}


def can(operation: str, kinds: Iterable[str]) -> bool:
    return bool(CAN.get(operation, frozenset()) & set(kinds))


def can_with_confirmation(operation: str, kinds: Iterable[str]) -> bool:
    return bool(WITH_CONFIRMATION.get(operation, frozenset()) & set(kinds))


def can_operate_thread(user: Optional[int], p: dp.Scope, equipes: Iterable[int],
                    membres: Iterable[dp.Member],
                    creator_owner: Optional[int] = None) -> bool:
    """Can the user on whose behalf the operator acts close, rename, set the
    goal or reopen this thread? The owner of a personal thread. A team thread:
    no longer any team member, only a team member who takes part (their human
    row) or whose agent created it (`proprietaire_createur`). Seeing a thread
    because one's agent takes part in it (rule 12) opens no action."""
    if user is None:
        return False
    if p.scope == dp.PERSONAL:
        return p.owner_user_id == user
    if p.scope == dp.TEAM and p.team_id is not None and p.team_id in set(equipes):
        return creator_owner == user or dp.participe(user, membres)
    return False


def can_erase_message(user: Optional[int],
                         author_owner: Optional[int], *,
                         porte: str = "operateur",
                         agent_appelant: Optional[int] = None,
                         auteur_agent: Optional[int] = None,
                         auteur_humain: bool = False) -> bool:
    """Owner decision: one only erases what one wrote oneself, according to the
    caller's route:

    - `agent`: its own messages only (same author agent, all its sessions);
      never another agent's, nor the human's line;
    - `interface`: the human, their own human lines only;
    - `operateur` (token, without session): administration, the messages of its
      user."""
    if porte == "agent":
        return agent_appelant is not None and agent_appelant == auteur_agent
    if porte == "interface":
        return (auteur_humain and user is not None
                and user == author_owner)
    if porte == "operateur":
        return user is not None and user == author_owner
    return False
