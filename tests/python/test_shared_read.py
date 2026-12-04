"""`revision.garder` with a stand-in database: one computation shared by
simultaneous callers, kept while the counter does not move, and dropped once
too old to be served. Pure: no database, no application.
"""

import asyncio
import unittest
from datetime import timedelta
from types import SimpleNamespace

from sentinel_agora.v2.db import revision


def stand_in():
    state = {"n": 1}
    return state, SimpleNamespace(
        revision=SimpleNamespace(lire=lambda _vivant: (state["n"],)),
        memoire={}, in_flight={})


class SharedRead(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.calls = 0

    async def compute(self):
        self.calls += 1
        await asyncio.sleep(0)
        return [self.calls]

    async def test_simultaneous_callers_share_one_computation(self):
        _, db = stand_in()
        a, b = await asyncio.gather(revision.garder(db, ("k",), self.compute),
                                    revision.garder(db, ("k",), self.compute))
        self.assertIs(a, b)
        self.assertEqual(self.calls, 1)
        self.assertEqual(db.in_flight, {})

    async def test_replayed_only_when_the_counter_moves(self):
        state, db = stand_in()
        await revision.garder(db, ("k",), self.compute)
        await revision.garder(db, ("k",), self.compute)
        self.assertEqual(self.calls, 1)
        state["n"] = 2
        await revision.garder(db, ("k",), self.compute)
        self.assertEqual(self.calls, 2)

    async def test_a_caller_who_gives_up_leaves_the_others_their_result(self):
        _, db = stand_in()
        first = asyncio.ensure_future(revision.garder(db, ("k",), self.compute))
        second = asyncio.ensure_future(revision.garder(db, ("k",), self.compute))
        await asyncio.sleep(0)
        first.cancel()
        self.assertEqual(await second, [1])

    async def test_a_failure_is_not_kept(self):
        _, db = stand_in()

        async def fail():
            raise ValueError("no")

        with self.assertRaises(ValueError):
            await revision.garder(db, ("k",), fail)
        self.assertEqual(await revision.garder(db, ("k",), self.compute), [1])

    async def test_entries_too_old_to_serve_are_dropped(self):
        _, db = stand_in()
        await revision.garder(db, ("old",), self.compute)
        state_, at, value = db.memoire[("old",)]
        db.memoire[("old",)] = (state_, at - timedelta(seconds=revision.FRAICHEUR_S), value)
        await revision.garder(db, ("new",), self.compute)
        self.assertEqual(list(db.memoire), [("new",)])


if __name__ == "__main__":
    unittest.main()
