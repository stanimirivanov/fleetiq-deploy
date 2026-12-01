import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createInterface } from 'node:readline';
import { setTimeout as delay } from 'node:timers/promises';
import { chromium } from '@playwright/test';
import { api } from './api.mjs';
import { trustFixtureCa } from './browser-trust.mjs';
import { writePhase } from './channel.mjs';
import {
  keycloakClient,
  keycloakIssuer,
  propertyPath,
  reviewedProperty,
} from './keycloak-contract.mjs';
import { callbackUri } from './oidc-contract.mjs';
import { InstalledFleetPage } from './page.mjs';

const directory = '/control';
const authorization = `${keycloakIssuer}/protocol/openid-connect/auth`;

function snapshotFacts(snapshot) {
  assert(Array.isArray(snapshot.items) && snapshot.items.length <= 1);
  const change = snapshot.items[0]?.change;
  let winner = null;
  if (change) {
    assert(
      change.tenant_id === reviewedProperty.tenant &&
        change.asset_id === reviewedProperty.asset &&
        change.property_id === reviewedProperty.id &&
        change.property_version === reviewedProperty.version &&
        change.value.kind === 'integer',
      'Protected snapshot scope or value kind changed',
    );
    winner = {
      value: change.value.value,
      eventAtMs: change.event_at_ms,
      messageId: change.source.message_id,
      deviceAssetId: change.source.device_asset_id,
      endpointId: change.source.endpoint_id,
      signalId: change.source.signal_id,
      packageId: change.source.protocol_package_id,
      packageVersion: change.source.protocol_package_version,
      bindingId: change.binding_id,
      bindingRevision: change.binding_revision,
    };
  }
  return {
    generation: snapshot.generation,
    revision: snapshot.revision,
    processedCount: snapshot.processed_count,
    pending: snapshot.pending,
    winner,
  };
}

let browser;
try {
  trustFixtureCa();
  browser = await chromium.launch({ headless: true });
  const page = await browser.newPage({ serviceWorkers: 'block' });
  const fleet = new InstalledFleetPage(page);
  await fleet.openAssets();
  await api(page, propertyPath, { status: 401 });
  await fleet.beginSignIn();
  await page.waitForURL((url) => `${url.origin}${url.pathname}` === authorization);
  const parameters = new URL(page.url()).searchParams;
  assert(
    parameters.get('client_id') === keycloakClient &&
      parameters.get('response_type') === 'code' &&
      parameters.get('redirect_uri') === callbackUri &&
      parameters.get('code_challenge_method') === 'S256' &&
      /^[A-Za-z0-9_-]{43}$/u.test(parameters.get('code_challenge') ?? ''),
    'Expected the reviewed Keycloak authorization request',
  );
  await page.locator('#username').fill('operator-a');
  await page.locator('#password').fill(readFileSync('/run/login/password', 'utf8'));
  await page.getByRole('button', { name: 'Sign In', exact: true }).click();
  await fleet.waitForAssets();
  assert.equal((await api(page, '/api/v1/auth/session')).actor_id, 'operator-a');
  writePhase(directory, 'setup-ready');

  // Never export storage state, cookies, or response bodies over the attached pipe.
  for await (const line of createInterface({
    input: process.stdin,
    crlfDelay: Infinity,
  })) {
    assert(line.length <= 1024, 'Invalid private request');
    const {
      refreshId,
      attemptId,
      property,
      timeoutMs,
      holdReply = false,
    } = JSON.parse(line);
    assert(
      /^[0-9a-f-]{36}$/u.test(refreshId) &&
        /^[0-9a-f-]{36}$/u.test(attemptId) &&
        property === propertyPath &&
        Number.isSafeInteger(timeoutMs) &&
        timeoutMs > 0 &&
        timeoutMs <= 15000 &&
        typeof holdReply === 'boolean',
      'Invalid private request',
    );
    const snapshot = await api(page, propertyPath, {
      timeoutMs,
      cache: 'no-store',
    })
      .then(snapshotFacts)
      .catch(() => null);
    // Hold the real result past the host budget while leaving the protected GET bounded.
    if (holdReply) await delay(15500);
    process.stdout.write(
      `${JSON.stringify({ refreshId, attemptId, property, snapshot })}\n`,
    );
  }
} catch {
  writePhase(directory, 'failed');
  process.exitCode = 1;
} finally {
  await browser?.close();
}
