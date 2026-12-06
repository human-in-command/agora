"""Instant unit tests of the welcome sheet: the pointer to the condensed spec (which no longer
embeds it), the orientation view of threads (fresh first, other open ones next, size bound,
contractual order of sections), the gesture "ask the user a question" at the head, and the
« À lire » line (how many, where, and the command), which replaces the earlier count
(requests, inbox, unread) and the mini-state of threads to catch up. Neither server, nor
database, nor network: `_text` is called with simulated data (the real rendering of the spec,
generated from code, is tested in test_selfdoc.py). The « Naissance » line; the relaunch
question has disappeared, its tests with it.

    python3 -m unittest discover -s tests/python -p test_welcome.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

# The package has an import cycle (messages <-> requests): import messages first, as the
# application assembler does, otherwise AttributeError.
from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: F401,E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402


def _fresh(i: int, subject: str, unreceived: int = 0, mandate: dict = None) -> dict:
    """A fresh thread, as `_threads` returns it (full detail)."""
    return {"id": i, "subject": subject, "type": "ferme",
            "last_activity_at": clock.now(), "unreceived": unreceived,
            "mandate": mandate}


def _other(i: int, subject: str, unreceived: int = 0) -> dict:
    """A non-fresh open thread, as `_threads` returns it (compact)."""
    return {"id": i, "subject": subject, "unreceived": unreceived}


def _threads(items: list, others: list, total: int = None, others_total: int = None,
             hidden: int = 0, unread: list = None) -> dict:
    unread = unread if unread is not None else [
        {"id": t["id"], "subject": t["subject"], "unreceived": t["unreceived"]}
        for t in [*items, *others] if t["unreceived"]]
    return {"items": items, "total": len(items) if total is None else total,
            "others": others, "others_total": len(others) if others_total is None
            else others_total, "hidden": hidden, "more": hidden > 0,
            "unread": unread, "unread_messages": sum(u["unreceived"] for u in unread),
            "unread_threads": len(unread)}


def fiche_data() -> dict:
    """A minimal sheet, as the route passes it to `_text`."""
    return {
        "identity": {"handle": "glou", "agent_type": "claude", "repo": "mon-repo"},
        "session": {"id": 9, "code": "nouvelle", "role": None,
                    "wake_mode": "sondage", "relaunch_of": None,
                    "relaunch_state": "sans_objet", "relaunch_of_code": None},
        "naissance": {"genre": "main"},
        "threads": _threads([], []),
        "waiting": {"requests": 0, "inbox": 0, "unread_messages": 0, "unread_threads": 0},
        "question_humain": {"handle": "clara@sentinel"},
        "inbox_pending": 0,
        "requests": {"items": [], "total": 0, "more": False},
        "ariane": {"items": [], "total": 0, "more": False},
        "rules": ["une regle de conduite"],
        "base_url": "http://127.0.0.1:8095",
    }


class SpecDansLaFiche(unittest.TestCase):
    """the `api` sheet no longer embeds the condensed spec (55,000 characters of sheet, which ZCode's
    hook cut); a one-line pointer, between the rules and the access, the watch line (not derivable
    from the routes) next to it, once.
    """

    def test_le_renvoi_une_fois_entre_regles_et_acces(self):
        toutes = welcome_sheet.text(fiche_data()).splitlines()
        self.assertEqual(1, sum(1 for l in toutes if l == welcome_sheet.API_POINTER),
                         "le renvoi doit apparaitre exactement une fois")
        self.assertLess(toutes.index("Agora rules:"), toutes.index(welcome_sheet.API_POINTER))
        i_acces = next(i for i, l in enumerate(toutes) if l.startswith("Access:"))
        self.assertLess(toutes.index(welcome_sheet.API_POINTER), i_acces)
        self.assertIn("GET /api/v3/capabilities.md", welcome_sheet.API_POINTER)
        self.assertIn("GET /api/v3/openapi.json", welcome_sheet.API_POINTER)

    def test_la_spec_n_y_est_plus(self):
        """Proof by the negative: neither the header of the former section, nor the rendering of selfdoc
        (domains as « ## », operations in bold).
        """
        texte = welcome_sheet.text(fiche_data())
        for absent in ("L'API d'Agora — spécification condensée", "## Fils", "**GET ",
                       "**POST ", "Params :", "Schémas machines"):
            self.assertNotIn(absent, texte)

    def test_plus_de_carte_manuelle(self):
        """Proof by the negative: the former hand-written section, that of the first version, no longer
        exists anywhere in the sheet.
        """
        self.assertNotIn("Capacités d'Agora (les gestes courants)",
                         welcome_sheet.text(fiche_data()))

    def test_la_ligne_veille_une_fois(self):
        """The only conduct not derivable from the routes, present once, next to the pointer."""
        texte = welcome_sheet.text(fiche_data())
        self.assertEqual(1, texte.count("~10-15 s"))


class ParagrapheQuestionLouis(unittest.TestCase):
    """the gesture named « Poser une question à clara », at the head of the sheet (after identity,
    before everything else), with the expected shape and the ready-to-copy command: same patterns
    as the « Écrire » command (token read from its file, session by its code, real address).
    """

    def test_en_tete_avant_tout_le_reste(self):
        d = fiche_data()
        d["threads"] = _threads([_fresh(4, "s")], [])
        lignes = welcome_sheet.text(d).splitlines()
        i_geste = next(i for i, l in enumerate(lignes)
                       if l.startswith("Ask clara"))
        # Identity goes first, the "no role" block (and presence) follow it; the gesture stays close to
        # the top of the sheet.
        i_ident = next(i for i, l in enumerate(lignes) if l.startswith("Agora — you are"))
        self.assertEqual(i_ident, 0, "l'identité ouvre la fiche")
        self.assertLessEqual(i_geste - i_ident, 7,
                             "le geste se pose dès l'ouverture de la fiche")
        # It precedes the first section.
        self.assertLess(i_geste, next(i for i, l in enumerate(lignes)
                                      if l.startswith("Fresh threads")))

    def test_la_forme_et_l_exemple_prets_a_copier(self):
        texte = welcome_sheet.text(fiche_data())
        # that a message does not notify the human is said by the rule (rules.md); the block keeps the
        # shape and the command.
        self.assertNotIn("never in prose", texte)
        self.assertNotIn("reads only", texte)
        for attendu in ("`options`", "`recommandee`",
                        "question_trop_pauvre",
                        # The command: headers, the human's handle, options, recommandee, the real address: only the
                        # thread and the text remain to be put in.
                        "'Content-Type: application/json'",
                        "\"recipients\": [\"clara@sentinel\"]",
                        "\"recommandee\": 0",
                        "http://127.0.0.1:8095/v2/threads/<id>/messages"):
            self.assertIn(attendu, texte)

    def test_handle_de_l_humain_de_la_base(self):
        d = fiche_data()
        d["question_humain"] = {"handle": "clara@sentinel"}
        self.assertIn('"recipients": ["clara@sentinel"]', welcome_sheet.text(d))
        d["question_humain"] = {"handle": "marie@autre"}
        self.assertIn('"recipients": ["marie@autre"]', welcome_sheet.text(d))


class QuestionAUnHumainNomme(unittest.TestCase):
    """the sheet names the session's human (their displayed name), never a hardcoded first name;
    without a known human, a template.
    """

    def test_le_nom_affiche_de_l_utilisateur(self):
        d = fiche_data()
        d["commandes"] = ""
        d["question_humain"] = {"handle": "marie@autre", "nom": "Marie"}
        for acces in ("api", "commande"):
            texte = welcome_sheet.text(d, acces=acces)
            self.assertIn("Ask Marie —", texte)
            self.assertNotIn("Louis", texte)

    def test_sans_humain_un_gabarit(self):
        d = fiche_data()
        d["commandes"] = ""
        d["question_humain"] = {"handle": None, "nom": None}
        texte = welcome_sheet.text(d, acces="commande")
        self.assertIn("agora ask <id> --to <human> --option", texte)
        self.assertNotIn("louis@", texte)


class ALire(unittest.TestCase):
    """(welcome trial no. 2) one « À lire » line: how many messages, in which thread, and the command
    to read them. It replaces the « N non reçus » of threads, the mini-state « Non-lus à
    rattraper » and the « Ce qui t'attend » line (requests · inbox · unread): four agents out of
    five did not tell the three numbers apart, and « livreur » is an internal word.
    """

    def _d(self, unread: list, **waiting) -> dict:
        d = fiche_data()
        d["commandes"] = ""
        d["threads"] = _threads([], [], unread=unread)
        d["waiting"].update(waiting)
        return d

    def test_rien_quand_rien(self):
        texte = welcome_sheet.text(fiche_data())
        self.assertNotIn("To read", texte)
        self.assertNotIn("Waiting on you", texte)

    def test_une_ligne_avec_la_commande(self):
        d = self._d([{"id": 495, "subject": "Essai d'accueil n° 2", "unreceived": 4}],
                    unread_messages=4, unread_threads=1)
        self.assertIn(f"To read: 4 messages in #495 \"Essai d'accueil n° 2\" "
                      "(agora read 495 --new); what precedes your arrival "
                      "does not reach you on its own.", welcome_sheet.text(d, acces="commande"))
        # The `api` sheet: the route, which resumes after the last read.
        self.assertIn(f"To read: 4 messages in #495 \"Essai d'accueil n° 2\" "
                      "(GET /v2/threads/495/messages)", welcome_sheet.text(d))

    def test_plusieurs_fils_une_ligne(self):
        d = self._d([{"id": 43, "subject": "le fil de la refacto", "unreceived": 5},
                     {"id": 59, "subject": "plan v2", "unreceived": 1}])
        lignes = [l for l in welcome_sheet.text(d, acces="commande").splitlines()
                  if l.startswith("To read")]
        self.assertEqual([f"To read: 5 messages in #43 \"le fil de la refacto\" "
                          f"(agora read 43 --new) · 1 in #59 \"plan v2\" "
                          "(agora read 59 --new); what precedes your arrival "
                          "does not reach you on its own."], lignes)

    def test_singulier(self):
        d = self._d([{"id": 7, "subject": "s", "unreceived": 1}])
        self.assertIn("To read: 1 message in #7", welcome_sheet.text(d))

    def test_borne_cinq_plus_renvoi(self):
        d = self._d([{"id": i, "subject": f"s{i}", "unreceived": 1} for i in range(1, 8)])
        ligne = next(l for l in welcome_sheet.text(d, acces="commande").splitlines()
                     if l.startswith("To read"))
        self.assertEqual(5, ligne.count("agora read "), "five threads shown, no more")
        self.assertIn(" · +2 other threads: agora threads;", ligne)

    def test_ni_boite_ni_livreur_ni_compte_double(self):
        """The inbox (what the connector still has to deliver) arrives on its own: it changes nothing to
        do, the sheet no longer says it; requests have their « T'attend » line.
        """
        d = self._d([{"id": 4, "subject": "s", "unreceived": 2}],
                    requests=2, inbox=3, unread_messages=2, unread_threads=1)
        d["threads"]["items"] = [_fresh(4, "s", 2)]
        d["threads"]["total"] = 1
        texte = welcome_sheet.text(d, acces="commande")
        for absent in ("inbox", "deliverer", "Waiting on you", "unreceived", "unread",
                       "to catch up"):
            self.assertNotIn(absent, texte, absent)

    def test_avant_le_detail_des_demandes(self):
        d = self._d([{"id": 4, "subject": "s", "unreceived": 1}], requests=1)
        d["requests"] = {"items": [{
            "id": 12, "thread": {"id": 4, "subject": "s"}, "from": "un-agent@sentinel",
            "ago": "2 min ago", "state": "en_attente", "eta_minutes": None,
            "received_at": None, "received_mode": None, "created_at": clock.now()}],
            "total": 1, "more": False}
        toutes = welcome_sheet.text(d).splitlines()
        i_lire = next(i for i, l in enumerate(toutes) if l.startswith("To read:"))
        i_detail = next(i for i, l in enumerate(toutes) if l.startswith("Waiting on you"))
        self.assertLess(i_lire, i_detail)


class VueDesFils(unittest.TestCase):
    """the threads section becomes an orientation view: fresh first (unchanged), then the other open
    threads one takes part in, compact, all bounded to 8 shown plus a pointer.
    """

    def test_frais_dabord_puis_autres(self):
        d = fiche_data()
        d["threads"] = _threads(
            [_fresh(4, "le sujet frais", 2,
                    mandate={"holder": "you", "mode": "fin_de_tour"})],
            [_other(9, "un fil tiède", 5), _other(11, "autre ancien", 0)])
        toutes = welcome_sheet.text(d).splitlines()
        i_frais = next(i for i, l in enumerate(toutes) if l.startswith("Fresh threads (1)"))
        i_autres = next(i for i, l in enumerate(toutes)
                        if l.startswith("Other open threads (2)"))
        self.assertLess(i_frais, i_autres, "les frais restent en tête")
        # no more count in these lines: it is in « À lire ».
        self.assertIn(f"#4 \"le sujet frais\" — mandate: you (fin_de_tour)", toutes[i_frais])
        self.assertEqual(f"Other open threads (2): #9 \"un fil tiède\" · #11 \"autre ancien\"",
                         toutes[i_autres])
        # Compact: neither mandate nor muting in the line of the others.
        self.assertNotIn("mandate", toutes[i_autres])
        self.assertNotIn("mute", toutes[i_autres])

    def test_borne_huit_en_tout_plus_renvoi(self):
        d = fiche_data()
        d["threads"] = _threads([_fresh(i, f"sujet {i}") for i in range(1, 9)], [],
                                total=10, hidden=2)
        texte = welcome_sheet.text(d)
        self.assertEqual(8, texte.count(f"\"sujet "), "eight threads shown, no more")
        self.assertIn(" · +2 more: GET /v2/threads", texte)

    def test_la_borne_couvre_les_deux_lignes(self):
        d = fiche_data()
        # as `_threads` returns them: 2 fresh + 6 others shown, 3 hidden
        d["threads"] = _threads([_fresh(1, "a"), _fresh(2, "b")],
                                [_other(10 + i, f"vieux {i}") for i in range(6)],
                                others_total=9, hidden=3)
        texte = welcome_sheet.text(d)
        self.assertEqual(6, texte.count(f"\"vieux "),
                         "la place restante apres les frais se donne aux autres")
        self.assertIn(" · +3 more: GET /v2/threads", texte)

    def test_aucun_fil(self):
        d = fiche_data()
        texte = welcome_sheet.text(d)
        # no more « Fils frais : aucun. ».
        self.assertNotIn("Fresh threads", texte)
        self.assertNotIn("Other open threads", texte,
                         "rien a annoncer quand il n'y a pas d'autres fils")

    def test_sujet_non_frais_raccourci(self):
        """A subject goes up to 200 characters: shortened, the bounded section holds (same guard as the
        Ariane lines, `db/delivery.py`).
        """
        d = fiche_data()
        d["threads"] = _threads([], [_other(7, "s" * 200, 1)])
        ligne = next(l for l in welcome_sheet.text(d).splitlines()
                     if l.startswith("Other open threads"))
        self.assertIn("…", ligne)
        self.assertLess(len(ligne), 120)

    def test_frais_seuls_inchanges(self):
        """Without other threads, the fresh line: the thread, without a count."""
        d = fiche_data()
        d["threads"] = _threads([_fresh(4, "sujet", 1)], [])
        self.assertIn(f"Fresh threads (1): #4 \"sujet\"\n", welcome_sheet.text(d))


class BorneDeTaille(unittest.TestCase):
    """threads + mini-state + count remain an orientation view, a few hundred characters. The limit
    follows the perimeter: the mini-state bounded to five lines (V9) took it from 1200 to 1400,
    no further.
    """

    LIMITE = 1400

    def _section(self, d: dict) -> str:
        lignes = welcome_sheet.text(d).splitlines()
        i_fils = next(i for i, l in enumerate(lignes) if l.startswith("Fresh threads"))
        i_lire = next(i for i, l in enumerate(lignes) if l.startswith("To read:"))
        return "\n".join(lignes[i_fils:i_lire + 1])

    def test_section_saturee_bornee(self):
        sujet = "un sujet de fil de longueur courante, comme sur l'instance"
        d = fiche_data()
        d["waiting"] = {"requests": 0, "inbox": 12,
                        "unread_messages": 16, "unread_threads": 6}
        d["threads"] = _threads(
            [_fresh(101, sujet, 3, mandate={"holder": "un-agent@sentinel",
                                            "mode": "fin_de_tour"}),
             _fresh(102, sujet, 1),
             _fresh(103, sujet, 7),
             _fresh(104, sujet),
             _fresh(105, sujet, 2)],
            [_other(201 + i, sujet, i) for i in range(3)], hidden=0)
        section = self._section(d)
        self.assertLessEqual(len(section), self.LIMITE,
                             f"la section fils+compte depasse {self.LIMITE} caracteres "
                             f"({len(section)})")
        # « À lire », bounded to five threads, is there.
        self.assertIn("To read: 3 messages in #101", section)
        self.assertIn("+1 other thread: GET /v2/threads", section)


class OrdreDesSections(unittest.TestCase):
    """The order of the sheet is contractual: identity, birth (`FicheEnCommandes.test_ordre_des_sections`),
    gesture "question to the user", threads (fresh, others, unread to catch up), count of all that
    waits, requests, Ariane, rules, spec, access (a test anchors it, later work extends it; the
    relaunch question is removed).
    """

    def test_ordre_complet(self):
        d = fiche_data()
        d["waiting"] = {"requests": 1, "inbox": 1,
                        "unread_messages": 2, "unread_threads": 2}
        d["threads"] = _threads([_fresh(4, "s", 1)], [_other(9, "t", 1)])
        d["requests"] = {"items": [{
            "id": 12, "thread": {"id": 4, "subject": "s"}, "from": "un-agent@sentinel",
            "ago": "2 min ago", "state": "en_attente", "eta_minutes": None,
            "received_at": None, "received_mode": None, "created_at": clock.now()}],
            "total": 1, "more": False}
        d["ariane"] = {"items": [{"id": 3, "kind": "signal", "thread_id": 4,
                                  "line": "Fil fermé : #4 « s »",
                                  "created_at": clock.now()}], "total": 1, "more": False}
        lignes = welcome_sheet.text(d).splitlines()

        def rang(pred: callable) -> int:
            return next(i for i, l in enumerate(lignes) if pred(l))

        marqueurs = [
            (lambda l: l.startswith("Agora — you are"), "identity"),
            (lambda l: l.startswith("Ask clara"), "question gesture"),
            (lambda l: l.startswith("Fresh threads"), "threads"),
            (lambda l: l.startswith("Other open threads"), "other threads"),
            (lambda l: l.startswith("To read:"), "to read"),
            (lambda l: l.startswith("Waiting on you"), "requests"),
            (lambda l: l.startswith("Ariane thread"), "Ariane"),
            (lambda l: l == "Agora rules:", "rules"),
            (lambda l: l == welcome_sheet.API_POINTER, "spec pointer"),
            (lambda l: l.startswith("Access:"), "access"),
            # after the gestures.
            (lambda l: l.startswith("Finishing:"), "finishing"),
        ]
        rangs = [rang(p) for p, _ in marqueurs]
        self.assertEqual(rangs, sorted(rangs),
                         "les sections doivent suivre l'ordre contractuel : "
                         + ", ".join(n for _, n in marqueurs))


class FicheEnCommandes(unittest.TestCase):
    """`acces=commande`: the session has the `agora` command (the hook checked it). Each gesture is
    said there as a command, the command list replaces the spec, and nothing there speaks of token
    or curl. The `api` sheet (the rest of this file) does not change.
    """

    def _d(self, **kw):
        from sentinel_agora.v2 import selfdoc
        d = fiche_data()
        # the sheet only carries the main commands.
        d["commandes"] = selfdoc.main_commands()
        d.update(kw)
        return d

    def test_ni_jeton_ni_curl_ni_spec(self):
        d = self._d()
        d["session"].update(presence="occupee", presence_note=None, presence_at=clock.now())
        d["threads"] = _threads([_fresh(4, "s", 1)], [], hidden=2)
        d["waiting"] = {"requests": 1, "inbox": 2, "unread_messages": 0, "unread_threads": 0}
        d["requests"] = {"items": [{
            "id": 12, "thread": {"id": 4, "subject": "s"}, "from": "un-agent@sentinel",
            "ago": "2 min ago", "state": "en_attente", "eta_minutes": None,
            "received_at": None, "received_mode": None, "created_at": clock.now()}],
            "total": 3, "more": True}
        d["ariane"] = {"items": [{"id": 3, "kind": "signal", "thread_id": 4, "line": "x",
                                  "created_at": clock.now()}], "total": 2, "more": True}
        d["invitations"] = [{"thread_id": 8, "subject": "invit", "depuis": clock.now(),
                             "invite_par": "clara"}]
        for court in (False, True):
            texte = welcome_sheet.text(d, court=court, acces="commande")
            for absent in ("curl", "X-Agora-Token", "$(cat", "/v2/", "## Fils", "relance",
                           "\"recommandee\"", "PATCH", "GET ", "POST "):
                self.assertNotIn(absent, texte, (court, absent))
        texte = welcome_sheet.text(d, acces="commande")
        for present in ("agora role \"<role>\"", "agora presence available|busy|away",
                        "agora ask <id> --to clara@sentinel --option", "--recommend 1 <<'EOF'",
                        "+2 more: agora threads",
                        "agora status <id> in_progress", " more: agora requests",
                        " more: agora breadcrumbs",
                        "your session joined it — agora read 8",
                        "agora write <id> <<'EOF'", "not recognized: -s nouvelle",
                        welcome_sheet.COMMANDS_HEADER):
            self.assertIn(present, texte)

    def test_la_liste_des_commandes_est_celle_de_la_grammaire(self):
        """the main commands, in short form, generated from the grammar; the others through `agora aide`
        (test_fiche_legere.py).
        """
        from sentinel_agora.v2 import selfdoc
        K = selfdoc.gram
        texte = welcome_sheet.text(self._d(), acces="commande")
        for c in K.COMMANDS:
            if c.principale:
                self.assertIn(K.synopsis_court(c, c.principale.garder), texte, c.nom)
            # a hidden alias (`question-louis`) is not there.
            if c.cachee:
                self.assertNotIn(K.synopsis_court(c), texte, c.nom)
        # The rules remain; the watch line (ZCode) is no longer there.
        self.assertIn("Agora rules:", texte)
        self.assertEqual(0, texte.count("~10-15 s"))

    def test_la_fiche_courte_renvoie(self):
        """the short sheet keeps the served rules (a few lines; after `/clear` the session no longer has
        those from startup) and points to `agora aide` for the commands.
        """
        texte = welcome_sheet.text(self._d(), court=True, acces="commande")
        self.assertIn(welcome_sheet.COMMANDS_POINTER, texte)
        self.assertIn("Agora rules:", texte)
        for absent in ("already received at startup", welcome_sheet.COMMANDS_HEADER, "agora threads"):
            self.assertNotIn(absent, texte)
        self.assertIn("agora write <id> <<'EOF'", texte, "writing stays at hand")

    def test_ordre_des_sections(self):
        d = self._d()
        # a spawned session: the « Naissance » line follows identity; threads and a wait are needed for
        # their lines.
        d["session"]["role"] = "Accueil lot 2"
        d["naissance"] = {"genre": "lancee", "action": 1050, "signataire": "clara",
                          "fil": {"id": 473, "subject": "lot 2", "participant": True}}
        d["threads"] = _threads([_fresh(473, "lot 2", 1)], [])
        d["waiting"] = {"requests": 0, "inbox": 0, "unread_messages": 1, "unread_threads": 1}
        lignes = welcome_sheet.text(d, acces="commande").splitlines()

        def rang(pred) -> int:
            return next(i for i, l in enumerate(lignes) if pred(l))

        rangs = [rang(lambda l: l.startswith("Agora — you are")),
                 rang(lambda l: l.startswith("Origin:")),
                 rang(lambda l: l.startswith("Ask clara")),
                 rang(lambda l: l.startswith("Fresh threads")),
                 rang(lambda l: l.startswith("To read:")),
                 rang(lambda l: l == "Agora rules:"),
                 rang(lambda l: l == welcome_sheet.COMMANDS_HEADER),
                 rang(lambda l: l.startswith("Write (text as is)")),
                 # the "Finishing" line, after the gestures.
                 rang(lambda l: l.startswith("Finishing:"))]
        self.assertEqual(rangs, sorted(rangs))
        self.assertEqual(len(lignes) - 1, rangs[-1], "« Finir » ferme la fiche")
        self.assertEqual(1, rangs[1], "la naissance suit l'identité, juste après")

    def test_l_humain_d_un_autre_nom(self):
        d = self._d(question_humain={"handle": "marie@autre"})
        self.assertIn("agora ask <id> --to marie@autre --option",
                      welcome_sheet.text(d, acces="commande"))
        self.assertNotIn("--to marie", welcome_sheet.text(self._d(), acces="commande"))

    def test_la_fiche_api_ne_bouge_pas(self):
        """Proof by the negative: without `acces`, the former sheet (curl and pointer to the spec)."""
        d = self._d()
        self.assertEqual(welcome_sheet.text(d), welcome_sheet.text(d, acces="api"))
        self.assertIn("curl -s", welcome_sheet.text(d))
        self.assertNotIn(welcome_sheet.COMMANDS_HEADER, welcome_sheet.text(d))


class Naissance(unittest.TestCase):
    """(part 2) the sheet says where the session is born from, right after the identity line:
    spawned, successor, resumption, opened by hand. The temporary-name block only appears for a
    session opened by hand without a role; empty lines (fresh threads, waiting, Ariane, unstated
    presence) no longer appear.
    """

    def d(self, naissance: dict, role=None, **sess) -> dict:
        d = fiche_data()
        d["commandes"] = ""
        d["session"].update({"role": role, "relaunch_state": "sans_objet", **sess})
        d["naissance"] = naissance
        return d

    def deuxieme(self, d, acces="commande") -> str:
        return welcome_sheet.text(d, acces=acces).splitlines()[1]

    def test_identite_une_ligne_avec_n_et_outil(self):
        d = self.d({"genre": "main"}, role="relecteur")
        d["identity"]["agent_type"] = "claude-code"
        lignes = welcome_sheet.text(d, acces="commande").splitlines()
        self.assertEqual("Agora — you are glou (Claude Code, repository mon-repo), "
                         f"session \"nouvelle\" · relecteur (#9).", lignes[0])
        self.assertEqual(1, sum(1 for l in lignes if l.startswith("Agora — you are")))

    def test_lancee(self):
        d = self.d({"genre": "lancee", "action": 1050, "signataire": "agora-claude@sentinel",
                    "fil": {"id": 473, "subject": "TK-69 · accueil lot 2",
                            "participant": True}}, role="Accueil lot 2")
        self.assertEqual("Origin: spawned by agora-claude@sentinel from thread 473 "
                         f"\"TK-69 · accueil lot 2\", where you already are. "
                         "Your brief follows this sheet.", self.deuxieme(d))
        texte = welcome_sheet.text(d, acces="commande")
        for absent in ("provisional name", "Set it now", "relaunch", "Fresh threads: none",
                       "Waiting on you: nothing", "nothing new", "not stated"):
            self.assertNotIn(absent, texte, absent)

    def test_lancee_avec_son_modele(self):
        """the model and its source, like the `lancement` line (`events.texte_modele`)."""
        base = {"genre": "lancee", "action": 1050, "signataire": "agora-claude@sentinel",
                "fil": {"id": 473, "subject": "lot 2", "participant": True}}
        for modele, source, dit in (
                ("GLM-5.3-Flash", "agora", "model GLM-5.3-Flash (Agora default)"),
                ("GLM-5.3-Flash", "demande", "model GLM-5.3-Flash (requested)"),
                (None, "outil", "model: tool default")):
            d = self.d({**base, "modele": modele, "modele_source": source}, role="Lot 2")
            self.assertEqual("Origin: spawned by agora-claude@sentinel from thread 473 "
                             f"\"lot 2\", where you already are, {dit}. "
                             "Your brief follows this sheet.", self.deuxieme(d))
        d = self.d({**base, "fil": None, "modele": None, "modele_source": "outil"})
        self.assertEqual("Origin: spawned by agora-claude@sentinel, model: tool default; "
                         "your role could not be set: agora role \"<role>\". "
                         "Your brief follows this sheet.", self.deuxieme(d))

    def test_lancee_sans_role_ni_fil(self):
        # The spawn's role already carried by a sister: the session knows it, without the
        # temporary-name block.
        d = self.d({"genre": "lancee", "action": 7, "signataire": "clara", "fil": None})
        ligne = self.deuxieme(d)
        self.assertEqual("Origin: spawned by clara; your role could not be set: "
                         "agora role \"<role>\". Your brief follows this sheet.", ligne)
        self.assertNotIn("provisional name", welcome_sheet.text(d, acces="commande"))
        d["naissance"]["fil"] = {"id": 5, "subject": "s", "participant": False}
        self.assertNotIn("where you already are", self.deuxieme(d))

    def test_releve(self):
        d = self.d({"genre": "releve", "action": 8, "signataire": "clara", "fil": None,
                    "ancienne": "agora-claude@sentinel « Vue réseau »"}, role="Vue réseau")
        self.assertEqual("Origin: handoff from agora-claude@sentinel « Vue réseau »; its threads "
                         "and requests are now yours. Your handoff instructions follow this sheet.",
                         self.deuxieme(d))
        self.assertNotIn("provisional name", welcome_sheet.text(self.d(d["naissance"]), acces="commande"))

    def test_reprise(self):
        d = self.d({"genre": "reprise", "relaunch_of": 600, "nom": "scribe"}, role="scribe",
                   relaunch_of=600, relaunch_state="relance", relaunch_of_code="dalor")
        self.assertEqual(f"Origin: resumption of session \"scribe\" (same conversation).",
                         self.deuxieme(d))
        # The identity line no longer carries a "resumption of..." suffix.
        self.assertNotIn("resumption", welcome_sheet.text(d).splitlines()[0])

    def test_main(self):
        self.assertEqual("Origin: started by hand.",
                         self.deuxieme(self.d({"genre": "main"}, role="relecteur")))
        # Without a role: the provisional-name block stands in for the origin.
        lignes = welcome_sheet.text(self.d({"genre": "main"}), acces="commande").splitlines()
        self.assertTrue(lignes[1].startswith(f"Your session is named \"nouvelle\" (#9): a "
                                             "provisional name"), lignes[1])
        self.assertFalse(any(l.startswith("Origin") for l in lignes))
        # Data from before this version (without `naissance`): like by hand.
        d = self.d({"genre": "main"})
        del d["naissance"]
        self.assertIn("provisional name", welcome_sheet.text(d))

    def test_presence_seulement_dite(self):
        d = self.d({"genre": "main"}, role="r")
        for acces in ("commande", "api"):
            self.assertNotIn("Your presence", welcome_sheet.text(d, acces=acces))
        d["session"].update(presence="absente", presence_note=None, presence_at=clock.now())
        self.assertIn("Your presence: away, stated at ", welcome_sheet.text(d, acces="commande"))

    def test_fils_caches_sans_fil_montre(self):
        # Bound at zero threads shown: the rest as a number, on its own line.
        d = self.d({"genre": "main"}, role="r")
        d["threads"] = _threads([], [], hidden=4)
        self.assertIn("Open threads: +4 more: agora threads", welcome_sheet.text(d, acces="commande"))


class Finir(unittest.TestCase):
    """(part 3) the « Finir » line, after the gestures, on the full sheet only: who terminates the
    session, and what it does once it has delivered; nothing for a resumption (short sheet).
    """

    d = Naissance.d

    LANCEE = {"genre": "lancee", "action": 1065, "signataire": "agora-claude@sentinel",
              "fil": {"id": 479, "subject": "lot 3", "participant": True}}

    def finir(self, d, acces="commande", court=False):
        lignes = [l for l in welcome_sheet.text(d, court, acces).splitlines() if l.startswith("Finishing")]
        self.assertLessEqual(len(lignes), 1)
        return lignes[0] if lignes else None

    def test_lancee(self):
        d = self.d(self.LANCEE, role="Accueil lot 3")
        attendu = ("Finishing: when you have delivered what your brief asks, say so in one line "
                   "in thread 479, then stay listening: it is agora-claude@sentinel who "
                   "terminates you.")
        for acces in ("commande", "api"):
            self.assertEqual(attendu, self.finir(d, acces), acces)
            # The last line: after the gestures.
            self.assertEqual(attendu, welcome_sheet.text(d, acces=acces).splitlines()[-1], acces)

    def test_releve_premier_fil_de_l_ancienne(self):
        d = self.d({"genre": "releve", "action": 8, "signataire": "clara@humain", "fil": None,
                    "ancienne": "« Vue réseau »", "premier_fil": 88}, role="Vue réseau")
        self.assertEqual("Finishing: when you have delivered what your brief asks, say so in one "
                         "line in thread 88, then stay listening: it is clara@humain who "
                         "terminates you.", self.finir(d))

    def test_sans_fil(self):
        d = self.d({**self.LANCEE, "fil": None}, role="r")
        self.assertIn("say so in one line in your threads,", self.finir(d))

    def test_main(self):
        d = self.d({"genre": "main"}, role="relecteur")
        d["question_humain"] = {"handle": "clara@sentinel", "nom": "Clara"}
        for acces in ("commande", "api"):
            self.assertEqual("Finishing: your session lives as long as Clara keeps it open.",
                             self.finir(d, acces), acces)

    def test_reprise_rien(self):
        d = self.d({"genre": "reprise", "relaunch_of": 600, "nom": "scribe"}, role="scribe")
        self.assertIsNone(self.finir(d))

    def test_jamais_dans_la_fiche_courte(self):
        for n in (self.LANCEE, {"genre": "main"}, {"genre": "releve", "signataire": "x"}):
            for acces in ("commande", "api"):
                self.assertIsNone(self.finir(self.d(n, role="r"), acces, court=True))

    def test_n_interdit_pas_de_se_terminer(self):
        # The policy also lets the session terminate itself: the line names the requester, without
        # exclusivity.
        ligne = self.finir(self.d(self.LANCEE, role="r"))
        for absent in ("only", "never", "does not terminate you", "agora terminate"):
            self.assertNotIn(absent, ligne)


class YourRepositoryBlock(unittest.TestCase):
    """The 'Your repository' block on startup: one line when healthy, at most one
    question line when actionable, omitted when absent or on short sheets."""

    def _d(self):
        d = fiche_data()
        d["commandes"] = "  agora threads — my open threads"
        return d

    def test_healthy_sheet_is_single_line(self):
        d = self._d()
        d["repository"] = {
            "repository_id": 5,
            "display_name": "perso/alpha",
            "title": "Alpha",
            "mission": "Messaging server.",
            "status": "active",
            "current_version": 2,
            "modified_date": "2026-11-20",
            "verified_date": "2026-11-26",
            "question": None,
        }
        lines = welcome_sheet.text(d, acces="commande").splitlines()
        repo_lines = [l for l in lines if l.startswith("Your repository (")]
        self.assertEqual(len(repo_lines), 1)
        self.assertEqual(
            repo_lines[0],
            "Your repository (perso/alpha): Messaging server. · modified 2026-11-20, verified 2026-11-26.",
        )
        idx = lines.index(repo_lines[0])
        self.assertFalse(lines[idx + 1].startswith("  → "))

    def test_question_adds_single_indented_line(self):
        d = self._d()
        d["repository"] = {
            "repository_id": 5,
            "display_name": "perso/alpha",
            "title": "Alpha",
            "mission": "Messaging server.",
            "status": "active",
            "current_version": 1,
            "modified_date": "2026-11-08",
            "verified_date": None,
            "question": {
                "kind": "to_review",
                "text": "Your sheet is marked to review: reformulate it.",
            },
        }
        lines = welcome_sheet.text(d, acces="commande").splitlines()
        idx = next(i for i, l in enumerate(lines) if l.startswith("Your repository (perso/alpha):"))
        self.assertEqual(lines[idx + 1], "  → Your sheet is marked to review: reformulate it.")

    def test_omitted_when_absent_or_short(self):
        d = self._d()
        self.assertNotIn("Your repository (", welcome_sheet.text(d, acces="commande"))
        d["repository"] = {
            "repository_id": 5,
            "display_name": "perso/alpha",
            "mission": "Messaging server.",
            "status": "active",
            "current_version": 0,
            "question": {"kind": "missing_sheet", "text": "What is this repository for?"},
        }
        self.assertNotIn("Your repository (", welcome_sheet.text(d, court=True, acces="commande"))


# -- the view built on a real database ----------------------------------------------------


if __name__ == "__main__":
    unittest.main()
