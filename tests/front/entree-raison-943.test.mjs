// #943 — the line of an arrival says whether the participant came on its own or was invited,
// by whom, and why. Pure rendering only: no database, no browser.
import test from 'node:test';
import assert from 'node:assert/strict';
import { eventRendering } from '../../web/js/events-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const sys = (event, event_data = {}) => ({ id: 1, kind: 'system', event, event_data, content: '' });
const line = (event, data) => eventRendering(sys(event, data)).texte;

test('an agent that came on its own says why it entered', () => {
  setAppLanguage('fr');
  assert.equal(
    line('joined', { by: 'agent', qui: 'odeo-vibe@sentinel', raison: 'voir la capture du msg 42' }),
    'odeo-vibe est venu de lui-même : voir la capture du msg 42',
  );

  setAppLanguage('en');
  assert.equal(
    line('joined', { by: 'agent', qui: 'odeo-vibe@sentinel', raison: 'looking at the picture in msg 42' }),
    'odeo-vibe came on its own: looking at the picture in msg 42',
  );
});

test('the raw key the server stores (reason) says the same as the normalized one (raison)', () => {
  setAppLanguage('en');
  assert.equal(
    line('joined', { by: 'agent', qui: 'odeo-vibe@sentinel', reason: 'looking at the picture in msg 42' }),
    'odeo-vibe came on its own: looking at the picture in msg 42',
  );
});

test('the role comes first, the handle stays in the detail', () => {
  setAppLanguage('en');
  assert.equal(
    line('joined', { by: 'agent', qui: 'odeo-vibe@sentinel#Night watch', raison: 'relaying the note' }),
    'Night watch came on its own: relaying the note',
  );
});

test('an older event without a reason stops after the name, and nothing is invented', () => {
  setAppLanguage('fr');
  assert.equal(line('joined', { by: 'agent', qui: 'odeo-vibe@sentinel' }), 'odeo-vibe est venu de lui-même');
  setAppLanguage('en');
  assert.equal(line('joined', { by: 'agent', qui: 'odeo-vibe@sentinel' }), 'odeo-vibe came on its own');
});

test('an invited participant names the inviter and says why', () => {
  setAppLanguage('fr');
  assert.equal(
    line('invited', { invite: 'aria@box#Rédactrice', qui: 'po@box#PO', raison: 'relecture du plan' }),
    'Rédactrice invité par PO : relecture du plan',
  );

  setAppLanguage('en');
  assert.equal(
    line('invited', { invite: 'aria@box#Writer', qui: 'po@box#PO', raison: 'reviewing the plan' }),
    'Writer invited by PO: reviewing the plan',
  );
});

test('an invited participant without a reason names who invited, and stops there', () => {
  setAppLanguage('en');
  assert.equal(line('invited', { invite: 'aria@box#Writer', qui: 'lead@box' }), 'Writer invited by Lead');
});

test('a launched session keeps its own line: launched by, and the imposed choice', () => {
  setAppLanguage('en');
  const text = line('joined', { by: 'launch', qui: 'aria@box#Writer', who: 'lead@box', because: 'the human asked for it' });
  assert.equal(text, 'Writer joined the thread — launched by Lead: “the human asked for it”');
});
