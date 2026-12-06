"""A cursor-ide session served by the IDE hooks does not produce the warning « aucun livreur à
l'écoute ». A claude-code session without a deliverer keeps it.

Pure: neither database nor server (the repository's vocabulary is read, like the other
capability tests).
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import capabilities as dc  # noqa: E402
from sentinel_agora.v2.domain import pulse  # noqa: E402
from sentinel_agora.v2.domain.session import Session  # noqa: E402
from sentinel_agora.v2.services import capabilities as svc  # noqa: E402

VIA_HOOKS = ("hooks de Cursor (~/.cursor/hooks.json) : stop → followup_message, "
             "beforeSubmitPrompt et postToolUse → additional_context")


class HooksIde(unittest.TestCase):
    def _ligne(self, **kw) -> Session:
        r = {"id": 209, "code": "peqis", "role": "cursor-ws", "agent_id": 4,
             "wake_mode": "poussee", "adapter": "claude-code", "ended_at": None,
             "started_at": "2026-10-09T20:32:50Z", "last_seen_at": "2026-10-09T20:33:00Z",
             "last_pulse_at": None, "waiting_until": None, "push_paused_at": None,
             "capacites": None, "installation_id": None, "compte_id": None,
             "livreur": None, "agent_type": "claude-code", "name": "lien-claude",
             "repo": "lien", "machine": "alien", "machine_id": 2}
        r.update(kw)
        return Session.depuis_row(r)

    def _avertissement(self, row: Session):
        return dc.wakeup_warning(
            dc.target_name(row.name, row.code, row.role), row.agent_type,
            dc.summary(svc.effectives(row)))

    def test_hooks_pas_aucun_livreur_claude_sans_livreur_le_garde(self):
        """Served by the hooks (claimed, without pulse, measurement declaration not written yet): it
        receives at the next turn. The hooks' declaration, once written, does not say « aucun
        livreur » either. Claude without a deliverer keeps the warning.
        """
        ide = self._ligne(agent_type="cursor-ide", adapter="cursor-ide",
                          livreur="connecteur", name="cursor-ws-cursor-ide",
                          repo="cursor-ws")
        rv = svc.wakeup_of(ide)
        self.assertEqual((rv.mode, rv.source, rv.raison),
                         ("poussee", "hooks", dc.IDE_TURN))
        self.assertEqual(rv.line(), f"push ({dc.IDE_TURN})")
        a = self._avertissement(ide)
        self.assertNotIn("no active push deliverer", a)
        self.assertNotIn("will not be woken", a)
        self.assertEqual(a, "cursor-ws-cursor-ide « cursor-ws » receives on the next IDE turn")

        # The mode declared by the connector (via hooks): wake-up yes, no « aucun livreur » warning.
        decl = {"poste": {"contrat": 1, "presentes": {dc.WAKEUP: {
            "via": VIA_HOOKS, "fiabilite": "suppose",
            "precision": "relevée par les hooks de Cursor, au prochain tour de l'IDE"}},
            "absentes": {}}}
        declaree = self._ligne(agent_type="cursor-ide", adapter="cursor-ide",
                               livreur="connecteur", name="cursor-ws-cursor-ide",
                               repo="cursor-ws", capacites=decl)
        self.assertEqual(svc.wakeup_of(declaree).source, "connecteur")
        self.assertIsNone(self._avertissement(declaree))

        claude = self._ligne()
        b = self._avertissement(claude)
        self.assertIn("will not be woken by Agora: no active push deliverer", b)
        self.assertEqual(svc.wakeup_of(claude).raison, pulse.REASON_WITHOUT_DELIVERER)

    def test_cursor_ide_non_revendiquee_garde_l_avertissement(self):
        """Not yet served by the connector: the false "delivered by the hooks" does not apply."""
        row = self._ligne(agent_type="cursor-ide", adapter="cursor-ide",
                          livreur=None, name="cursor-ws-cursor-ide")
        a = self._avertissement(row)
        self.assertIn("no active push deliverer", a)
        self.assertFalse(pulse.served_by_ide_hooks(
            {"livreur": None, "adapter": "cursor-ide"}))
