"""The adapted routes: each rule translates both ways without loss. Pure."""

import json
import unittest

from sentinel_agora.v2.compat import routes
from sentinel_agora.v2.domain import thread_code

CARD = {"id": 3, "type": "permission_demande", "session_id": 1, "outil": "Bash",
        "options": ["autoriser", "refuser"], "consigne": "x", "vue": True}


class RulesTest(unittest.TestCase):
    def test_a_response_survives_both_translations(self):
        stored = {"thread_id": 7, "items": [CARD]}
        rule = routes.rule("GET", "/api/v3/ui/threads/{thread_id}/permissions")
        served = rule.response.to_new(stored)
        self.assertEqual(served["items"][0]["type"], "permission_request")
        self.assertEqual(served["items"][0]["options"], ["allow", "deny"])
        self.assertEqual(rule.response.to_old(served), stored)

    def test_the_url_of_a_binary_follows_the_dialect(self):
        rule = routes.rule("GET", "/api/v3/onboarding/agora/versions")
        stored = {"cibles": {"linux-amd64": {"url": "http://h/v2/onboarding/agora/1/linux-amd64",
                                             "taille": 2}}}
        served = rule.response.to_new(stored)
        self.assertEqual(served["targets"]["linux-amd64"]["url"],
                         "http://h/api/v3/onboarding/agora/1/linux-amd64")
        self.assertEqual(rule.response.to_old(served), stored)

    def test_a_refusal_is_translated_for_the_new_contract_only(self):
        body = {"error": "champ_invalide", "why": "w", "what_to_do": "t",
                "fields": [{"name": "demande_id", "problem": "p"}]}
        scope = {"method": "PUT", "path": "/api/v3/connector/permissions"}
        served = routes.refusal_as_served(scope, body)
        self.assertEqual(served["error"], "invalid_field")
        self.assertEqual(served["fields"][0]["name"], "request_id")
        old = dict(scope, **{"agora.dialect": "v2"})
        self.assertIs(routes.refusal_as_served(old, body), body)

    def test_a_concrete_path_finds_its_rule(self):
        found = routes.served_by("GET", "/api/v3/connector/permissions/abc/answer")
        self.assertEqual(found.old_path, "/v2/poste/permissions/{request_id}/reponse")
        self.assertIsNone(routes.served_by("GET", "/api/v3/nowhere"))

    def test_a_block_survives_both_translations(self):
        stored = {"id": 4, "type": "texte", "contenu": "x", "statut": "a_voir",
                  "auteur": {"handle": "a@m", "agent_type": "humain"},
                  "remarques": [{"id": 1, "texte": "t", "ancre": {"citation": "c"},
                                 "ancre_etat": "modifie"}]}
        rule = routes.rule("GET", "/api/v3/threads/{thread_id}/blocks/{block_id}")
        served = rule.response.to_new(stored)
        self.assertEqual((served["type"], served["content"], served["status"]),
                         ("text", "x", "to_review"))
        self.assertEqual(served["author"]["agent_type"], "human")
        self.assertEqual(served["remarks"][0]["anchor_state"], "modified")
        self.assertEqual(rule.response.to_old(served), stored)

    def test_a_choice_key_made_by_a_user_is_left_alone(self):
        rule = routes.rule("GET", "/api/v3/threads/{thread_id}/blocks/{block_id}")
        self.assertEqual(rule.response.to_new({"statut": "oui"}), {"status": "oui"})

    def test_a_request_body_is_handed_to_the_services_under_the_stored_names(self):
        class Body:
            def model_dump(self):
                return {"content": "x", "type": "text", "attachment": None, "after": 3}

        body = routes.stored_body("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/blocks",
                                  Body())
        self.assertEqual((body.contenu, body.type, body.piece, body.apres), ("x", "texte", None, 3))


    def test_the_long_poll_body_reaches_the_services_under_the_stored_names(self):
        sent = {"wait": 2, "limit": 5, "sessions": [{"session_id": 1, "blocked": "", "after": "a",
                                                     "listening": False, "state": "alive_busy"}]}
        stored = routes.stored_request("POST", "/api/v3/connector/wait", sent)
        self.assertEqual(stored, {"attendre": 2, "limite": 5, "sessions": [
            {"session_id": 1, "bloque": "", "apres": "a", "ecoute": False, "etat": "vivant_occupe"}]})

    def test_a_deposit_returns_the_message_of_the_new_contract(self):
        rule = routes.rule("POST", "/api/v3/threads/{thread_id}/attachments")
        served = rule.response.to_new({"message": {"id": 1, "masque": False, "kind": "systeme"}})
        self.assertEqual(served["message"], {"id": 1, "hidden": False, "kind": "system"})

    def test_thread_numbers_are_hidden_under_the_english_container_too(self):
        key = b"k" * 32
        out = json.loads(thread_code.encode_json_output(b'{"threads":[{"id":7,"sujet":"x"}]}', key))
        self.assertNotEqual(out["threads"][0]["id"], 7)
        self.assertEqual(thread_code.decode(out["threads"][0]["id"], key), 7)

    def test_participant_effort_is_translated_in_thread_view(self):
        rule = routes.rule("GET", "/api/v3/threads/{thread_id}")
        stored = {
            "participants": [
                {"handle": "a@m", "modele": "gemini-4-neon-high",
                 "effort": {"niveau": "high", "source": "mesure"}},
                {"handle": "b@m", "modele": "claude-opus-5-5",
                 "effort": {"niveau": "medium", "source": "lancement"}},
            ]
        }
        served = rule.response.to_new(stored)
        self.assertEqual(served["participants"][0]["effort"],
                         {"level": "high", "source": "metric"})
        self.assertEqual(served["participants"][1]["effort"],
                         {"level": "medium", "source": "launch"})
        self.assertEqual(rule.response.to_old(served), stored)

if __name__ == "__main__":
    unittest.main()
