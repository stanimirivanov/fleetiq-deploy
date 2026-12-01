import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { keycloakIssuer } from '../../local/qualification/product/keycloak-contract.mjs';

import { root } from '../process.mjs';

export const keycloakImage =
  'quay.io/keycloak/keycloak:26.8.2@sha256:7e66a96e4739239070aeaf72e4c5decf0f7f682cfc725b9f7ea2b336eaba38b3';
export const releasedBackend = JSON.parse(
  readFileSync(
    new URL('../../environments/minimal-demo/backend.json', import.meta.url),
  ),
).backend;

function state(subpath, target) {
  return {
    type: 'volume',
    source: 'state',
    target,
    read_only: true,
    volume: { subpath },
  };
}

/** Keep only the existing product services needed by the separate Keycloak run. */
export function keycloakProductCompose(product) {
  const { init, postgres, backend, issuer, edge, semantic, browser } = product.services;
  // Mount a disposable interpreter from the existing PostgreSQL pin. The
  // distroless backend stays the exact published image and owns its process.
  const launcher = {
    ...init,
    image: postgres.image,
    entrypoint: ['/bin/sh', '-ec'],
    command: [
      'cp -L /lib/ld-musl-*.so.1 /launcher/musl; cp /bin/busybox /launcher/busybox; chmod 555 /launcher/musl /launcher/busybox',
    ],
    volumes: [{ ...state('release-launcher', '/launcher'), read_only: false }],
  };
  const entrypoint = [
    '/run/launcher/musl',
    '/run/launcher/busybox',
    'sh',
    '/opt/fleetiq/qualification-backend.sh',
  ];
  const adapter = {
    type: 'bind',
    source: resolve(root, 'local/qualification/product/keycloak-backend.sh'),
    target: entrypoint.at(-1),
    read_only: true,
  };
  for (const service of [backend, semantic]) {
    service.entrypoint = entrypoint;
    service.volumes = [
      ...service.volumes.filter((mount) => mount.type !== 'bind'),
      state('release-launcher', '/run/launcher'),
      adapter,
    ];
  }
  backend.command = ['serve', '--check-schema'];
  init.environment = { FLEETIQ_PRODUCT_KEYCLOAK: '1' };
  const environment = backend.environment;
  delete environment.FLEETIQ_ARCHIVE_ENDPOINT;
  delete environment.FLEETIQ_ARCHIVE_BUCKET;
  delete environment.FLEETIQ_ARCHIVE_REGION;
  environment.FLEETIQ_OIDC_ISSUER = keycloakIssuer;
  delete backend.depends_on.issuer; // The private runner probes trusted realm discovery.
  const keycloak = {
    ...issuer,
    image: keycloakImage,
    mem_limit: '1024m',
    // The official stock image augments Quarkus on its first start.
    read_only: false,
    command: ['start', '--import-realm'],
    environment: {
      KC_HOSTNAME: new URL(keycloakIssuer).origin,
      KC_HTTP_ENABLED: 'false',
      KC_HTTPS_PORT: '9443',
      KC_HTTPS_CERTIFICATE_FILE: '/run/issuer/tls.crt',
      KC_HTTPS_CERTIFICATE_KEY_FILE: '/run/issuer/tls.key',
    },
    tmpfs: [
      ...issuer.tmpfs,
      '/opt/keycloak/data:size=128m,uid=1000,gid=1000,mode=0700,nosuid,nodev',
    ],
    volumes: [
      state('issuer', '/run/issuer'),
      state('keycloak-import', '/opt/keycloak/data/import'),
    ],
  };
  delete keycloak.healthcheck;
  browser.command = ['local/qualification/product/keycloak-browser.mjs'];
  browser.logging = { driver: 'none' };
  browser.volumes = [
    ...browser.volumes.filter((mount) => typeof mount !== 'string'),
    state('browser-login', '/run/login'),
  ];
  return {
    name: product.name,
    services: {
      init,
      'release-launcher': launcher,
      postgres,
      backend,
      issuer: keycloak,
      edge,
      semantic,
      browser,
    },
    networks: {
      application: product.networks.application,
      database: product.networks.database,
    },
    volumes: { state: product.volumes.state, database: product.volumes.database },
  };
}
