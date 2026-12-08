// Unit and regression tests for identity helpers (string vs object values)
// and thread-wide message hide labels.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const Core = await import(STATIC + 'js/core.js');
const Docs = await import(STATIC + 'js/documents-pure.js');
const I18n = await import(STATIC + 'js/i18n-pure.js');

test('doSessionName and sessionAddress handle bare handle strings without throwing', () => {
  assert.equal(Core.doSessionName('alice@workstation'), 'alice');
  assert.equal(Core.doSessionName('ops-claude-code@workstation'), 'ops · Claude Code');
  assert.equal(Core.sessionAddress('alice@workstation'), 'alice@workstation');
  assert.equal(Core.identText('alice@workstation'), 'alice@workstation');
});

test('doSessionName, sessionAddress, identText, toolLabel, and textPresence never throw on non-object values', () => {
  for (const val of [null, undefined, '', 0, 42, true, false]) {
    assert.doesNotThrow(() => Core.doSessionName(val));
    assert.doesNotThrow(() => Core.sessionAddress(val));
    assert.doesNotThrow(() => Core.identText(val));
    assert.doesNotThrow(() => Core.toolLabel(val));
    assert.doesNotThrow(() => Core.textPresence(val));
  }
  assert.equal(Core.doSessionName(null), 'Agora');
  assert.equal(Core.doSessionName(42), 'Agora');
  assert.equal(Core.sessionAddress(42), '');
  assert.equal(Core.textPresence('alice@workstation'), null);
});

test('doSessionName and sessionAddress preserve object identity behavior', () => {
  const human = {
    handle: 'alice@agora',
    name: 'alice',
    display_name: 'Alice',
    agent_type: 'human',
  };
  assert.equal(Core.doSessionName(human), 'Alice');
  assert.equal(Core.sessionAddress(human), 'alice@agora');

  const sessionAuthor = {
    handle: 'ops-claude@workstation',
    agent_type: 'claude-code',
    repo: 'agora',
    session_code: 'abcde',
    session_role: 'Reviewer',
  };
  assert.equal(Core.doSessionName(sessionAuthor), 'Reviewer');
  assert.equal(Core.sessionAddress(sessionAuthor), 'ops-claude@workstation#abcde');

  const networkSession = {
    agent_handle: 'ops-claude@workstation',
    code: 'vwxyz',
    role: '',
    repo: 'agora',
  };
  assert.equal(Core.sessionAddress(networkSession), 'ops-claude@workstation#vwxyz');
});

test('hiderName handles both handle strings and identity objects', () => {
  assert.equal(Docs.hiderName('alice@agora', 'alice@agora', 'Alice'), 'Alice');
  assert.equal(Docs.hiderName('bob@agora', 'alice@agora', 'Alice'), 'bob');
  assert.equal(
    Docs.hiderName({ handle: 'alice@agora', display_name: 'Alice' }, 'alice@agora', 'Alice'),
    'Alice',
  );
  assert.equal(
    Docs.hiderName({ handle: 'bob@agora', display_name: 'Bob' }, 'alice@agora', 'Alice'),
    'Bob',
  );
  assert.equal(
    Docs.hiderName({ handle: 'carol@agora' }, 'alice@agora', 'Alice'),
    'carol',
  );
  assert.ok(Docs.hiderName(null).length > 0);
});

test('message hide action labels and tooltips clarify thread-wide reversible visibility in FR and EN', () => {
  const frLabel = I18n.translate('fr', 'msg.hide_thread');
  const enLabel = I18n.translate('en', 'msg.hide_thread');
  assert.notEqual(frLabel, 'msg.hide_thread');
  assert.notEqual(enLabel, 'msg.hide_thread');
  assert.notEqual(frLabel, enLabel);

  const frTip = I18n.translate('fr', 'msg.hide_thread_tip', { geste: I18n.translate('fr', 'msg.show_hidden') });
  const enTip = I18n.translate('en', 'msg.hide_thread_tip', { geste: I18n.translate('en', 'msg.show_hidden') });
  assert.match(frTip, /tout le monde/i);
  assert.match(frTip, /réversible/i);
  assert.match(enTip, /everyone in the thread/i);
  assert.match(enTip, /reversible/i);
});
