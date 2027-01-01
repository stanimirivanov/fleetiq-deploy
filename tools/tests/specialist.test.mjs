import assert from 'node:assert/strict';
import test from 'node:test';
import { eligible, specialistRealm } from '../specialist/realm.mjs';

test('specialist pilot has dedicated one-time fixture identities and fixed trust', () => {
  const first = specialistRealm(),
    second = specialistRealm();
  const [client] = first.clients;
  assert.equal(first.clients.length, 1);
  assert.deepEqual(client.redirectUris, ['https://localhost:8443/callback']);
  assert.equal(client.clientId, 'fleetiq-grafana-broker-pilot-01');
  assert.equal(client.publicClient, false);
  assert.equal(client.standardFlowEnabled, true);
  assert.equal(client.attributes['pkce.code.challenge.method'], 'S256');
  assert.equal(client.attributes['use.refresh.tokens'], 'false');
  assert.deepEqual(client.optionalClientScopes, []);
  assert.ok(!client.defaultClientScopes.includes('offline_access'));
  assert.equal(first.accessTokenLifespan, 300);
  for (const key of [
    'implicitFlowEnabled',
    'directAccessGrantsEnabled',
    'serviceAccountsEnabled',
    'fullScopeAllowed',
  ])
    assert.equal(client[key], false);
  assert.ok(client.secret !== second.clients[0].secret);
  assert.equal(first.users.length, 3);
  assert.deepEqual(
    first.users.map((u) => eligible(u.id)),
    [true, true, false],
  );
  assert.equal(eligible('alpha'), false);
  assert.equal(new Set(first.users.map((u) => u.id)).size, 3);
  for (const [i, user] of first.users.entries())
    assert.ok(user.credentials[0].value !== second.users[i].credentials[0].value);
});
