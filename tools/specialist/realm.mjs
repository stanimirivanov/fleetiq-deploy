import { randomBytes } from 'node:crypto';

const subjects = {
  alpha: 'e47cc742-c106-48a5-a867-120a757880f9',
  bravo: '038fab6f-d3c3-4015-9660-8828ec4220ad',
  customer: 'cedfd1bc-f443-4ddd-8d14-d9e3b2cc62f5',
};
export const issuer = 'https://127.0.0.1:9443/realms/specialists';
export const eligible = (subject) =>
  subject === subjects.alpha || subject === subjects.bravo;
const secret = () => randomBytes(32).toString('base64url');

export function specialistRealm() {
  const clientId = 'fleetiq-grafana-broker-pilot-01';
  return {
    realm: 'specialists',
    enabled: true,
    accessTokenLifespan: 300,
    registrationAllowed: false,
    resetPasswordAllowed: false,
    users: Object.entries(subjects).map(([username, id]) => ({
      username,
      id,
      enabled: true,
      email: username + '@example.invalid',
      emailVerified: true,
      firstName: username,
      lastName: 'Fixture',
      credentials: [{ type: 'password', temporary: false, value: secret() }],
    })),
    clients: [
      {
        clientId,
        secret: secret(),
        enabled: true,
        publicClient: false,
        standardFlowEnabled: true,
        implicitFlowEnabled: false,
        directAccessGrantsEnabled: false,
        serviceAccountsEnabled: false,
        fullScopeAllowed: false,
        defaultClientScopes: ['basic', 'profile', 'email'],
        optionalClientScopes: [],
        protocolMappers: [
          {
            name: 'broker audience',
            protocol: 'openid-connect',
            protocolMapper: 'oidc-audience-mapper',
            config: {
              'included.client.audience': clientId,
              'access.token.claim': 'true',
              'id.token.claim': 'false',
              'introspection.token.claim': 'true',
            },
          },
        ],
        redirectUris: ['https://localhost:8443/callback'],
        attributes: {
          'pkce.code.challenge.method': 'S256',
          'use.refresh.tokens': 'false',
        },
      },
    ],
  };
}
