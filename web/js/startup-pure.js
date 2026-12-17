/*
 * Odea v2 — the user's interface, startup-pure.js:
 * the entry sequence on a weak network: `session` and `pour-toi` start together, without
 * waiting for each other. The old start queued them, a lost round trip (0.3 to 0.5 s on 4G).
 * The "pour-toi" response, even if it arrives first, only reaches the screen once the
 * session is confirmed signed in; a refused session (401: the code is wrong) keeps the code
 * screen and nothing from "pour-toi" is displayed. The server refuses "pour-toi" without a
 * session anyway (`require_operator` on the interface routes).
 *
 * Pure logic, no imports: reads and screen are injected, since Odea's DOM does not exist
 * here. Unit tests in tests/front/demarrage-60.test.mjs.
 */

// @ts-check

/**
 * @typedef {object} SessionAnswer
 * @property {boolean} [authenticated]
 */

/**
 * The start: both reads leave at once, together. Returns `{ session, pourToi }`. `pourToi`
 * is only to be consumed AFTER a confirmed session (`demarrer`, below); its rejection is
 * already handled: for a visitor who is not signed in, the server refuses the read and it
 * must trigger nothing, even if nobody consumes it.
 * @param {() => Promise<SessionAnswer>} readSession
 * @param {() => Promise<unknown>} readForYou
 * @returns {{session: Promise<SessionAnswer>, pourToi: Promise<unknown>}}
 */
export function leave(readSession, readForYou) {
  const forYou = readForYou(); // leaves right away, without waiting for the session
  const session = readSession();
  forYou.catch(() => {});       // handled: never a rejection that shouts
  return { session, pourToi: forYou };
}

/**
 * The whole start, with the screen injected: reads leave together (`partir`), the session
 * decides. `ouvrir(reponse, pourToi)` is only called once a signed-in interface is
 * confirmed, and it is the only path to the screen; `null`: nothing to open, an invitation
 * keeps control. A refused session goes up as is: the code screen is the caller's business.
 * Returns the session response.
 * @param {() => Promise<SessionAnswer>} readSession
 * @param {() => Promise<unknown>} readForYou
 * @param {((answer: SessionAnswer, pourToi: Promise<unknown>) => void)|null} [open]
 * @returns {Promise<SessionAnswer>}
 */
export async function startUp(readSession, readForYou, open) {
  const { session, pourToi: forYou } = leave(readSession, readForYou);
  const answer = await session; // a refusal (401) goes up: the code screen
  if (answer.authenticated && open) open(answer, forYou);
  return answer;
}
