"""The lighter welcome sheet, under Claude Code's truncation.

Beyond ~10,000 characters, Claude Code replaces the hook's output with a 2 KB preview: rules
and commands went behind the cut. The sheet only keeps the rules marked `[fiche]` in
`rules.md` (those that nothing reminds at the moment of the gesture), and the main commands
with the pointer to `agora aide`. No more relaunch question (its candidates were its longest
list) nor empty line.

Neither server, nor database, nor network: `fiche.text` on simulated data, real rules and
grammar.

    python3 -m unittest discover -s tests/python -p test_fiche_legere.py
"""

import json
import re
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: F401,E402  (import cycle)
from sentinel_agora.v2 import selfdoc  # noqa: E402
from sentinel_agora.v2.domain import conduct  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2.services.welcome import SHOWN, SHOWN_MARKS  # noqa: E402
from test_welcome import _fresh, _other, _threads, fiche_data  # noqa: E402

# 12 main commands instead of 8 (documents, document, lancer, terminer: +362 characters,
# `lancer` and its three required options weighing 153); summaries shortened in the grammar,
# the typical spawned sheet goes from 3,981 to 4,173 characters. CIBLE is a reading objective
# (thread decision), PLAFOND does not move, the real limit is Claude Code's truncation.
# Tenth `[fiche]` rule (delegate with `agora lancer`, the user's choice (a)): +74 characters,
# the measured typical one 4,247; CIBLE follows (4,400), PLAFOND too (6,100: the spawned
# maximal one goes to 6,027, with outdated files 6,066); Claude Code's truncation does not
# move.
# The sign-of-life rule invites to quote one's share of context (`agora moi` shows it), and the
# summary of `moi` says so (+82: measured typical 4,487, maximal 6,153); CIBLE follows (4,500),
# PLAFOND too (6,200); Claude Code's truncation does not move.
# The rule "what is useful goes into the thread" and the Claude Code line become more precise
# (+156: measured typical 4,643, maximal 6,309); CIBLE follows (4,650), PLAFOND too (6,350):
# for ~40 tokens per session, against ~300 tokens of chat avoided at each end of turn.
# The delegation rule cites `--niveau` and references to durable media without copying (+46
# characters: measured typical 4,689, maximal 6,355); CIBLE follows (4,710), PLAFOND too
# (6,410).
# The sheet is written in English (canonical English commands, English rules): the typical
# spawned one goes to 4,749, the maximal one with outdated files to 6,451 (+41); CIBLE follows
# (4,750), CAP too (6,460). The `api` sheet measures 5,226 typical and 7,322 maximal, under
# Claude Code's truncation, which does not move.
# Project directory pointer (`agora projects [q] / who-handles <topic>`, +86 characters):
# CIBLE follows (4,850); Claude Code's truncation does not move.
# Unified `doc` and `file` main commands (+76-82 characters over `documents`/`document`):
# CIBLE follows (4,950), CAP follows (6,560); Claude Code's truncation does not move.
CIBLE = 4950      # a typical sheet
CAP = 6560    # the safety net: maximal plausible data
# the `api` sheet (without the spec) carries its fixed `curl` blocks, ~1,000 characters more
# than the "command" sheet: typical, it fits in PLAFOND, not in CIBLE (4,859 measured);
# maximal, even tightened, it exceeds PLAFOND (6,799 measured) but fits under Claude Code's
# truncation, the real constraint.
TRONCATURE_CLAUDE = 10000

# The bounds observed on the production database: a thread subject is at most 109 characters
# (48 on average; the schema allows 200), an Ariane line 200 (its bound).
SUBJECT_MAX = "s" * 110
ARIANE_MAX = 200
NOTE_MAX = "n" * 120           # presence_note: 120 at most


def _demande(i: int) -> dict:
    return {"id": 5000 + i, "thread": {"id": 100 + i, "subject": SUBJECT_MAX},
            "from": "source-matrix-claude@sentinel#Contrôleur de gestion", "ago": "3 h ago",
            "state": "en_cours", "eta_minutes": 30, "received_at": None,
            "received_mode": None, "created_at": clock.now()}


def _ariane(i: int) -> dict:
    return {"id": i, "kind": "invitation", "thread_id": 100 + i, "created_at": clock.now(),
            "line": "a" * ARIANE_MAX}


def donnees_typiques() -> dict:
    """The sheet of a real startup (session 141 of the database): without a role, nothing waiting.
    Its six relaunch candidate sessions left with the question.
    """
    d = fiche_data()
    d["session"]["presence"] = None
    d["question_humain"] = {"handle": "clara@sentinel", "nom": "Clara"}
    d["rules"] = list(conduct.rules_welcome_sheet())
    d["socle"] = list(conduct.base_rules())
    d["commandes"] = selfdoc.main_commands()
    return d


def donnees_maximales() -> dict:
    """Everything a sheet can carry at once, at the service's bounds (`SHOWN` threads,
    `SHOWN_MARQUES` requests and Ariane entries, 5 unread lines), subjects and Ariane lines at
    their maximal observed length; one fresh thread out of two under mandate (no more muting).
    """
    d = donnees_typiques()
    d["session"].update({"presence": "occupee", "presence_note": NOTE_MAX,
                         "presence_at": clock.now(), "push_paused_at": clock.now()})
    d["invitations"] = [{"thread_id": 300 + i, "subject": SUBJECT_MAX, "depuis": clock.now(),
                         "invite_par": "clara@sentinel"} for i in range(3)]
    unread = [{"id": 200 + i, "subject": SUBJECT_MAX, "unreceived": 12} for i in range(9)]
    d["threads"] = _threads(
        [_fresh(200 + i, SUBJECT_MAX, 12,
                mandate=({"holder": "source-matrix-claude@sentinel#Product Owner",
                          "mode": "fin_de_tour"} if i % 2 else None)) for i in range(SHOWN)],
        [], total=20, hidden=12, unread=unread)
    d["waiting"] = {"requests": 14, "inbox": 30, "unread_messages": 108,
                    "unread_threads": 9}
    d["requests"] = {"items": [_demande(i) for i in range(SHOWN_MARKS)], "total": 14,
                     "more": True}
    d["ariane"] = {"items": [_ariane(i) for i in range(SHOWN_MARKS)], "total": 20,
                   "more": True}
    return d


class Taille(unittest.TestCase):
    def test_fiche_typique_sous_la_cible(self):
        texte = welcome_sheet.text(donnees_typiques(), acces="commande")
        self.assertLessEqual(len(texte), CIBLE, f"fiche typique : {len(texte)} caractères")

    def test_fiche_maximale_sous_le_plafond(self):
        texte = welcome_sheet.text(donnees_maximales(), acces="commande")
        self.assertLessEqual(len(texte), CAP, f"fiche maximale : {len(texte)} caractères")

    def test_fiche_lancee_sous_la_cible_et_le_plafond(self):
        """the « Finir » line of a spawned session (the longest) fits in the budget, typical as well as
        maximal.
        """
        lancee = {"genre": "lancee", "action": 1065,
                  "signataire": "source-matrix-claude@sentinel#Contrôleur de gestion",
                  "fil": {"id": 479, "subject": SUBJECT_MAX, "participant": True},
                  # the model and its source in the birth.
                  "modele": "claude-opus-5-5", "modele_source": "agora"}
        for donnees, borne in ((donnees_typiques, CIBLE), (donnees_maximales, CAP)):
            d = donnees()
            d["session"]["role"] = "Accueil lot 3"
            d["naissance"] = lancee
            texte = welcome_sheet.text(d, acces="commande")
            self.assertIn("Finishing: ", texte)
            self.assertLessEqual(len(texte), borne, f"{donnees.__name__} : {len(texte)}")

    def test_fiche_courte_maximale_sous_le_plafond(self):
        texte = welcome_sheet.text(donnees_maximales(), court=True, acces="commande")
        self.assertLessEqual(len(texte), CAP, f"fiche courte : {len(texte)} caractères")

    def test_fiche_api_typique_sous_le_plafond(self):
        """The complete `api` sheet, without the spec (55,000 characters with it)."""
        texte = welcome_sheet.text(donnees_typiques())
        self.assertLessEqual(len(texte), CAP, f"fiche api typique : {len(texte)} caractères")

    def test_fiche_api_maximale_sous_la_troncature(self):
        for court in (False, True):
            texte = welcome_sheet.text(donnees_maximales(), court=court)
            self.assertLessEqual(len(texte), TRONCATURE_CLAUDE,
                                 f"fiche api maximale (court={court}) : {len(texte)} caractères")


class Budget(unittest.TestCase):
    """Beyond `fiche.FICHE_MAX`, the lists that mark nothing are tightened; requests and Ariane,
    marked received as soon as listed, are never cut at rendering (the service bounds them).
    """

    def test_sous_le_budget_rien_ne_bouge(self):
        d = donnees_typiques()
        d["threads"] = _threads([_fresh(i, f"sujet {i}") for i in range(1, 9)], [])
        texte = welcome_sheet.text(d, acces="commande")
        self.assertLessEqual(len(texte), welcome_sheet.WELCOME_SHEET_MAX)
        self.assertEqual(8, texte.count(f"\"sujet "))

    def test_au_dela_les_listes_se_resserrent(self):
        """« Qui commande » is never tightened; it is the lists that give way, down to zero items shown
        (their number and command remain).
        """
        d = donnees_maximales()
        texte = welcome_sheet.text(d, acces="commande")
        self.assertNotIn("Fresh threads", texte, "no thread shown")
        self.assertIn("Open threads: +20 more: agora threads", texte)
        self.assertIn("+3 other threads waiting for you the same way: agora threads", texte)
        self.assertIn(conduct.base_line(d["socle"]), texte)
        # Is a wider bound enough, it is taken: one thread shown.
        self.assertGreater(len(welcome_sheet._render(d, False, "commande", 1)), welcome_sheet.WELCOME_SHEET_MAX)
        # Proof by the negative: without tightening, the same sheet overflows.
        self.assertGreater(len(welcome_sheet._render(donnees_maximales(), False, "commande", None)),
                           CAP)

    def test_demandes_et_ariane_jamais_coupees(self):
        d = donnees_maximales()
        texte = welcome_sheet.text(d, acces="commande")
        for r in d["requests"]["items"]:
            self.assertIn(f"request #{r['id']} ", texte)
        self.assertEqual(SHOWN_MARKS, texte.count("a" * ARIANE_MAX))

    def test_la_fiche_api_se_resserre_aussi(self):
        """the `api` sheet no longer embeds the spec; it has the same budget as the "command" sheet."""
        texte = welcome_sheet.text(donnees_maximales())
        self.assertNotIn("Fresh threads", texte, "no thread shown")
        self.assertIn("Open threads: +20 more: GET /v2/threads", texte)
        self.assertGreater(len(welcome_sheet._render(donnees_maximales(), False, "api", None)),
                           len(texte))


def perimes_maximaux() -> list:
    """three outdated files whose line is 160 characters (`fiche.PERIME_LIGNE_MAX`), and others
    behind (« +N »).
    """
    out = []
    for i in range(7):
        p = {"genre": "guide", "chemin": f"/home/l/projects/{i}/AGENT_GUIDES/regles.md",
             "depot": f"/home/l/projects/{i}", "lignes": [849, 865],
             "motifs": ["agora-watch", "/presence?agent=", "AGORA_AUTHOR"]}
        # the path lengthened up to the bound
        p["chemin"] = p["chemin"].replace("AGENT_GUIDES", "AGENT_GUIDES" + "_" * (
            welcome_sheet.STALE_LINE_MAX - len(welcome_sheet.stale_line(p))))
        out.append(p)
    return out


class Perimes(unittest.TestCase):
    """the « Ce qu'il ne faut pas croire ici » block."""

    def test_maximale_avec_perimes_sous_le_plafond(self):
        d = donnees_maximales()
        d["perimes"] = perimes_maximaux()
        for p in d["perimes"][:3]:
            self.assertEqual(len(welcome_sheet.stale_line(p)), welcome_sheet.STALE_LINE_MAX)
        for court in (False, True):
            texte = welcome_sheet.text(d, court=court, acces="commande")
            # Beyond the budget, the block is tightened with the other lists (down to its header and its
            # number, if nothing else fits).
            self.assertIn(welcome_sheet.STALE_HEADER, texte)
            self.assertRegex(texte, r"\+[67] others?: agora etat")
            self.assertLessEqual(texte.count("; the sheet is authoritative."), 1)
            self.assertLessEqual(len(texte), CAP, f"fiche maximale : {len(texte)} caractères")
            texte = welcome_sheet.text(d, court=court)
            self.assertLessEqual(len(texte), TRONCATURE_CLAUDE,
                                 f"fiche api maximale : {len(texte)} caractères")

    def test_sous_le_budget_trois_lignes(self):
        d = donnees_typiques()
        d["perimes"] = perimes_maximaux()
        texte = welcome_sheet.text(d, acces="commande")
        for p in d["perimes"][:3]:
            self.assertIn(welcome_sheet.stale_line(p), texte)
        self.assertIn("+4 others: agora etat", texte)

    def test_sans_perime_rien_ne_change(self):
        for donnees in (donnees_typiques, donnees_maximales):
            for acces in ("commande", "api"):
                d = donnees()
                avant = welcome_sheet.text(d, acces=acces)
                d["perimes"] = []
                self.assertEqual(avant, welcome_sheet.text(d, acces=acces))
                self.assertNotIn("What not to believe", avant)


class Regles(unittest.TestCase):
    """`rules.md` remains the source of all rules; the sheet only serves those marked `[fiche]`."""

    def test_toutes_dans_le_fichier_quelques_unes_servies(self):
        toutes = [r for r, _ in conduct._puces()]
        servies = conduct.rules_welcome_sheet()
        self.assertTrue(set(servies) < set(toutes))
        # ten [fiche] rules at most (delegation by agora lancer).
        self.assertLessEqual(len(servies), 10)
        self.assertGreaterEqual(len(toutes) - len(servies), 7,
                                "les règles rappelées au geste restent dans rules.md")
        for r in toutes:
            self.assertFalse(r.startswith(("[fiche]", "[socle]")), "le marqueur ne se sert pas")

    def test_la_fiche_sert_les_marquees_et_seulement_elles(self):
        d = donnees_typiques()
        toutes = {r for r, _ in conduct._puces()}
        for court in (False, True):
            texte = welcome_sheet.text(d, court=court, acces="commande")
            for r in conduct.rules_welcome_sheet():
                self.assertIn(r, texte, (court, r))
            for r in toutes - set(conduct.rules_welcome_sheet()) - set(conduct.base_rules()):
                self.assertNotIn(r, texte, (court, r))

    def test_une_regle_sortie_dit_ou_elle_est_rappelee(self):
        """A rule that is not in the sheet must be reminded elsewhere: rules.md says so for each
        (« rappel : … »), otherwise nobody reads it. A `[socle]` bullet is served (« Qui commande »).
        """
        toutes = {r for r, _ in conduct._puces()}
        for r in toutes - set(conduct.rules_welcome_sheet()) - set(conduct.base_rules()):
            self.assertRegex(r, r"\(reminder: [^)]+\)$", r)

    def test_les_rappels_cites_existent(self):
        """Proof that the quoted reminder is emitted: each reminder code named in rules.md is a code the
        server returns.
        """
        emis = set(conduct.PRIORITY) | {"sans_but"}
        cites = set()
        for r, _ in conduct._puces():
            # "the `code` reminder on writing" as "reminder: `code`"
            cites |= {a or b for a, b in re.findall(r"`([a-z_]+)` reminder|reminder `([a-z_]+)`", r)}
        self.assertTrue(cites, "au moins un rappel cité")
        self.assertLessEqual(cites, emis)

    def test_l_ordre_de_l_interface_de_l_humain(self):
        texte = welcome_sheet.text(donnees_typiques(), acces="commande")
        ligne = next(l for l in texte.splitlines() if "shows the most recent at the bottom" in l)
        self.assertIn("number", ligne)

    def test_appeler_louis_passe_par_question(self):
        """a question, a choice or a validation for the human always goes through `agora question`, a
        clear ban, with no "even without a decision"; the « Poser une question » block carries the
        gesture.
        """
        for acces in ("commande", "api"):
            texte = welcome_sheet.text(donnees_typiques(), acces=acces)
            ligne = next(l for l in texte.splitlines() if "always `agora ask`" in l)
            self.assertIn("never in a message nor in your chat", ligne)
            self.assertNotIn("even without a decision", texte)
            self.assertIn("Ask Clara —", texte)

    def test_fin_de_tour_talkie_walkie(self):
        """the sheet gives the closing word « Terminé. » instead of asking for emptiness or a one-line
        summary in the chat.
        """
        texte = welcome_sheet.text(donnees_typiques(), acces="commande")
        self.assertIn(f"\"Done.\"", texte)
        self.assertNotIn("nothing in your chat", texte)


class Socle(unittest.TestCase):
    """who is in charge, in order: the `[socle]` bullets of rules.md, one line right after the birth,
    complete and short.
    """

    def test_l_ordre_et_le_hors_rang(self):
        socle = conduct.base_rules()
        self.assertEqual(6, len(socle))
        ligne = conduct.base_line(socle)
        self.assertTrue(ligne.startswith("Who commands, in order: (1) the human"), ligne)
        positions = [ligne.index(f"({i}) ") for i in range(1, 6)]
        self.assertEqual(positions, sorted(positions))
        self.assertNotIn("(6)", ligne)
        self.assertIn("(2) your brief", ligne)
        self.assertIn("(3) this welcome sheet", ligne)
        self.assertIn("(4) the repository's guides", ligne)
        self.assertIn("(5) your tool's general instructions", ligne)
        self.assertTrue(ligne.endswith(". Out of rank: your tool's limits (permissions, sandbox) are "
                                       "not negotiated; Agora never lifts them."), ligne)

    def test_une_ligne_courte_par_puce(self):
        for s in conduct.base_rules():
            self.assertLessEqual(len(s), 110, s)

    def test_apres_la_naissance_complete_et_courte(self):
        lancee = {"genre": "lancee", "action": 1065, "signataire": "agora-claude@sentinel",
                  "fil": {"id": 482, "subject": "lot 4", "participant": True}}
        for naissance, role in (({}, None), ({"genre": "main"}, "scribe"), (lancee, "lot 4")):
            for court in (False, True):
                d = donnees_typiques()
                d["naissance"], d["session"]["role"] = naissance, role
                lignes = welcome_sheet.text(d, court=court, acces="commande").splitlines()
                i = next(i for i, l in enumerate(lignes) if l.startswith("Who commands"))
                if naissance:
                    self.assertTrue(lignes[i - 1].startswith("Origin: "), lignes[i - 1])
                else:
                    # Without a stated birth, after the block that asks for the role.
                    self.assertIn("AGORA_ROLE", lignes[i - 1])
                self.assertEqual(1, sum(l.startswith("Who commands") for l in lignes))

    def test_sans_socle_pas_de_ligne(self):
        d = donnees_typiques()
        d["socle"] = []
        self.assertNotIn("Who commands", welcome_sheet.text(d, acces="commande"))


class Commandes(unittest.TestCase):
    def test_commandes_citees_dans_les_regles_existent(self):
        """every `agora <name>` command quoted by rules.md exists, visible, in the machine's grammar
        (`connector/grammaire.json`), or is a command of the machine itself (`on`, `off`:
        connector/cmd/agora). The case: `agora supprimer-depot`, which became the old name of
        `archiver-depot`.
        """
        racine = Path(__file__).resolve().parents[2]
        grammaire = json.loads((racine / "connector" / "grammaire.json").read_text(encoding="utf-8"))
        # The English rules (served) cite the canonical English names, the French original the
        # French ones.
        for path, nom_serve in ((conduct.RULES_IN_PATH, True), (conduct.RULES_PATH, False)):
            visibles = {(c.get("en") or c["nom"]) if nom_serve else c["nom"]
                        for c in grammaire["commandes"] if not c.get("cachee")}
            main_go = (racine / "connector" / "cmd" / "agora" / "main.go").read_text(encoding="utf-8")
            du_poste = {n for n in ("on", "off") if f'case "{n}":' in main_go}
            cites = set(re.findall(r"agora ([a-z][a-z-]*)", path.read_text(encoding="utf-8")))
            self.assertIn("doc", cites)
            self.assertIn("file" if nom_serve else "fichier", cites)
            self.assertEqual(set(), cites - visibles - du_poste, path.name)

    def test_les_principales_et_le_renvoi(self):
        K = selfdoc.gram
        primary_ones = K.primary_ones()
        self.assertLessEqual(len(primary_ones), 12)
        texte = welcome_sheet.text(donnees_typiques(), acces="commande")
        for ligne in selfdoc.main_commands().splitlines():
            self.assertIn(ligne, texte.splitlines())
        for c in primary_ones:
            self.assertIn(K.synopsis_court(c, c.principale.garder), texte, c.nom)
        self.assertIn("agora help <command>", texte)
        # Proof by the negative: the rest of the list is no longer copied, nor the optional options not
        # retained.
        for nom in ("delete", "mandate", "decide", "capabilities", "deposit", "machines"):
            self.assertNotIn(f"agora {nom} ", texte, nom)
        self.assertNotIn("--team", texte)
        self.assertNotIn("--model", texte)
        self.assertNotIn(K.GRAMMAR["textes"]["entree_standard"], texte)

    def test_les_principales_dans_l_ordre_de_la_grammaire(self):
        """the sheet's list is that of the grammar (`principale` field), by rank; ranks go from 1 to 12,
        without gap or duplicate.
        """
        K = selfdoc.gram
        rangs = sorted(c.principale.rang for c in K.COMMANDS if c.principale)
        self.assertEqual(list(range(1, 13)), rangs)
        noms = [ligne.split()[1] for ligne in selfdoc.main_commands().splitlines()]
        self.assertEqual(["threads", "read", "doc", "file", "open", "invite",
                          "request", "status", "close", "spawn", "terminate", "pulse"], noms)
        self.assertEqual([c.nom for c in K.primary_ones()], noms)
        lignes = welcome_sheet.text(donnees_typiques(), acces="commande").splitlines()
        debut = lignes.index(welcome_sheet.COMMANDS_HEADER) + 1
        self.assertEqual(selfdoc.main_commands().splitlines(), lignes[debut:debut + 12])

    def test_les_gestes_qu_on_cherchait(self):
        """the trial: documents (the current deliverable), spawn and terminate (a spawner terminates
        what it spawns) are in the sheet, in short form: lancer with its required options, terminer
        with --action.
        """
        texte = welcome_sheet.text(donnees_typiques(), acces="commande")
        for debut in ("  agora doc <target> [<args>…] [+ text] — ", "  agora file <target> [<args>…] — ",
                      "  agora spawn [<thread>] --machine <machine> --role <role> [+ brief] — ",
                      "  agora terminate [<session>] [--action <n>] — "):
            self.assertIn(debut, texte)
        # Writing, asking a question and naming oneself have their ready-to-copy block.
        for nom in ("write", "ask", "role"):
            self.assertIsNone(next(c for c in selfdoc.gram.COMMANDS if c.nom == nom).principale, nom)

    def test_forme_courte(self):
        K = selfdoc.gram
        demander = K.command_named("request")
        self.assertEqual("agora request <thread> + text", K.synopsis_court(demander))
        self.assertEqual("agora request <thread> [--to <address>…] + text",
                         K.synopsis_court(demander, ("to",)))
        mandat = K.command_named("mandate")
        self.assertIn("--human <HH:MM>", K.synopsis_court(mandat), "a required option stays")

    def test_les_principales_existent(self):
        """Each main one is a visible command; its kept options exist."""
        for c in selfdoc.gram.primary_ones():
            self.assertFalse(c.cachee, c.nom)
            self.assertLessEqual(set(c.principale.garder), {o.nom for o in c.opts}, c.nom)

    def test_la_fiche_courte_sans_liste(self):
        texte = welcome_sheet.text(donnees_typiques(), court=True, acces="commande")
        self.assertNotIn("agora threads [--all]", texte)
        self.assertIn("agora help", texte)

    def test_ligne_de_veille_hors_fiche_commande(self):
        """The ZCode watch has no business in the sheet of a session delivered by the connector; the
        `api` sheet keeps it.
        """
        d = donnees_typiques()
        self.assertNotIn("~10-15 s", welcome_sheet.text(d, acces="commande"))
        self.assertIn("~10-15 s", welcome_sheet.text(d))


class SansRelance(unittest.TestCase):
    """the relaunch question has disappeared (the user's decision): neither question, nor
    candidates, nor `agora relance` command.
    """

    def test_ni_question_ni_commande(self):
        for d in (donnees_typiques(), donnees_maximales()):
            for acces in ("commande", "api"):
                texte = welcome_sheet.text(d, acces=acces)
                for absent in ("relance", "Question :", "Pour choisir", "/relaunch"):
                    self.assertNotIn(absent, texte, (acces, absent))


if __name__ == "__main__":
    unittest.main()
