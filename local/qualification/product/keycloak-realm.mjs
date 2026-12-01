import { randomBytes } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import {
  keycloakClient,
  keycloakRealm,
  keycloakSubject,
} from './keycloak-contract.mjs';
import { callbackUri } from './oidc-contract.mjs';

const password = randomBytes(32).toString('hex');
const secret = readFileSync('/state/backend/oidc_client_secret', 'utf8').trim();
const realm = {
  realm: keycloakRealm,
  enabled: true,
  sslRequired: 'all',
  registrationAllowed: false,
  clients: [
    {
      clientId: keycloakClient,
      protocol: 'openid-connect',
      enabled: true,
      publicClient: false,
      clientAuthenticatorType: 'client-secret',
      secret,
      redirectUris: [callbackUri],
      standardFlowEnabled: true,
      implicitFlowEnabled: false,
      directAccessGrantsEnabled: false,
      serviceAccountsEnabled: false,
      attributes: { 'pkce.code.challenge.method': 'S256' },
    },
  ],
  users: [
    {
      id: keycloakSubject,
      username: 'operator-a',
      firstName: 'FleetIQ',
      lastName: 'Qualification',
      email: 'operator-a@example.test',
      emailVerified: true,
      enabled: true,
      credentials: [{ type: 'password', value: password, temporary: false }],
    },
  ],
};
mkdirSync('/state/keycloak-import');
mkdirSync('/state/browser-login');
writeFileSync(
  `/state/keycloak-import/${keycloakRealm}-realm.json`,
  JSON.stringify(realm),
);
writeFileSync('/state/browser-login/password', password);
