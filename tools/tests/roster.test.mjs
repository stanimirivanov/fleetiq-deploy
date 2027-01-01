import assert from 'node:assert/strict';
import { copyFileSync, mkdtempSync, rmSync, unlinkSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { createRoster, openRoster } from '../specialist/roster.mjs';

const issuer = 'https://127.0.0.1:9443/realms/specialists';
const members = [
  { issuer, subject: 'Alpha', viewer: 'viewer-1' },
  { issuer, subject: 'Bravo', viewer: 'viewer-2' },
];
function paths(t) {
  const dir = mkdtempSync(join(tmpdir(), 'roster-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return [join(dir, 'roster'), join(dir, 'anchor')];
}
test('exact identity and unique Viewer mapping are required', (t) => {
  assert.throws(() =>
    createRoster(...paths(t), [members[0], { ...members[1], viewer: 'viewer-1' }]),
  );
  assert.throws(() =>
    createRoster(...paths(t), [members[0], { ...members[0], viewer: 'viewer-3' }]),
  );
  const roster = createRoster(...paths(t), members);
  t.after(() => roster.close());
  const start = roster.begin();
  for (const [authority, subject] of [
    [issuer, 'alpha'],
    [issuer + '/', 'Alpha'],
    [issuer, 'Customer'],
  ]) {
    assert.equal(roster.admit(start, authority, subject), null);
  }
  const login = roster.admit(start, issuer, 'Alpha');
  assert.equal(login.viewer, 'viewer-1');
  assert.equal(roster.current({ ...login, viewer: 'viewer-2' }), false);
  assert.equal(roster.current(null), false);
  assert.throws(() => roster.set(issuer, 'Customer', true));
});
test('removal and return invalidate pending and active access even between polls, across restart', (t) => {
  const files = paths(t);
  const roster = createRoster(...files, members);
  const other = openRoster(...files);
  t.after(() => other.close());
  const pending = roster.begin();
  const alpha = roster.admit(pending, issuer, 'Alpha');
  const bravo = roster.admit(pending, issuer, 'Bravo');
  other.set(issuer, 'Alpha', false);
  assert.equal(roster.current(alpha), false);
  const during = roster.begin();
  assert.equal(roster.admit(during, issuer, 'Alpha'), null);
  other.set(issuer, 'Alpha', true);
  roster.close();
  const recovered = openRoster(...files);
  t.after(() => recovered.close());
  assert.equal(recovered.current(alpha), false);
  assert.equal(recovered.admit(pending, issuer, 'Alpha'), null);
  assert.equal(recovered.admit(during, issuer, 'Alpha'), null);
  assert.equal(recovered.current(bravo), true);
  assert.deepEqual(recovered.admit(pending, issuer, 'Bravo'), bravo);
  const fresh = recovered.admit(recovered.begin(), issuer, 'Alpha');
  assert.equal(fresh.revision, alpha.revision + 2);
  assert.ok(recovered.current(fresh));
  assert.equal(roster.current(fresh), false);
});
test('rollback of either file, missing evidence and replacement authority fail closed', (t) => {
  const files = paths(t);
  const first = createRoster(...files, members);
  const start = first.begin();
  const login = first.admit(start, issuer, 'Alpha');
  first.close();
  const backup = paths(t);
  for (const [i, file] of files.entries()) copyFileSync(file, backup[i]);
  const writer = openRoster(...files);
  writer.set(issuer, 'Alpha', false);
  writer.close();
  for (const i of [0, 1]) {
    const pair = [...files];
    pair[i] = backup[i];
    assert.throws(() => openRoster(...pair));
  }
  const replacement = createRoster(...paths(t), members);
  t.after(() => replacement.close());
  assert.equal(replacement.admit(start, issuer, 'Alpha'), null);
  assert.equal(replacement.current(login), false);
  unlinkSync(files[1]);
  assert.throws(() => openRoster(...files));
  assert.throws(() => createRoster(...files, members));
});
test('witness loss denies in-flight status and cannot be repaired by a write', (t) => {
  const files = paths(t);
  const roster = createRoster(...files, members);
  t.after(() => roster.close());
  const start = roster.begin();
  const login = roster.admit(start, issuer, 'Alpha');
  roster.set(issuer, 'Alpha', true);
  assert.deepEqual(roster.begin(), start);
  unlinkSync(files[1]);
  assert.equal(roster.begin(), null);
  assert.equal(roster.current(login), false);
  assert.equal(roster.admit(start, issuer, 'Alpha'), null);
  assert.throws(() => roster.set(issuer, 'Alpha', false));
});
