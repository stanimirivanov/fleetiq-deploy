import { randomUUID } from 'node:crypto';
import { chmodSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { fileURLToPath } from 'node:url';
import { lock } from '../policy.mjs';
import { run } from '../process.mjs';
import { specialistRealm } from './realm.mjs';

const keycloak =
  'quay.io/keycloak/keycloak@sha256:7e66a96e4739239070aeaf72e4c5decf0f7f682cfc725b9f7ea2b336eaba38b3';
const docker = (...args) =>
  run('docker', ['--host', 'unix:///var/run/docker.sock', ...args], {
    env: { PATH: process.env.PATH },
  });
const id = randomUUID();
const scratch = mkdtempSync(tmpdir() + '/specialist-');
const files = scratch + '/issuer';
const realm = files + '/specialists-realm.json';
const common = [
  '--pull=never',
  '--rm',
  '--label',
  'fleetiq.fixture=' + id,
  '--cap-drop=ALL',
  '--security-opt=no-new-privileges',
  '--log-driver=none',
];
function cleanup() {
  const ids = docker(
    'ps',
    '-aq',
    '--no-trunc',
    '--filter',
    'label=fleetiq.fixture=' + id,
  );
  for (const owned of ids.split('\n').filter(Boolean)) {
    if (!/^[a-f0-9]{64}$/.test(owned)) throw Error('Unexpected container identity');
    docker('rm', '-f', owned);
  }
}
try {
  mkdirSync(files);
  writeFileSync(realm, JSON.stringify(specialistRealm()));
  run('openssl', [
    'req',
    '-x509',
    '-newkey',
    'rsa:2048',
    '-nodes',
    '-days',
    '1',
    '-subj',
    '/CN=localhost',
    '-addext',
    'subjectAltName=IP:127.0.0.1',
    '-keyout',
    files + '/tls.key',
    '-out',
    files + '/tls.crt',
  ]);
  // Keycloak runs as a different UID. Only the child is mounted through the private parent.
  chmodSync(files, 0o755);
  for (const file of [realm, files + '/tls.crt', files + '/tls.key'])
    chmodSync(file, 0o644);
  const container = docker(
    'run',
    ...common,
    '-d',
    '--network=none',
    '-v',
    files + ':/study:ro',
    '-v',
    realm + ':/opt/keycloak/data/import/specialists-realm.json:ro',
    '-e',
    'JAVA_OPTS_APPEND=-XX:ActiveProcessorCount=4 -XX:TieredStopAtLevel=1',
    keycloak,
    'start-dev',
    '--import-realm',
    '--hostname=https://127.0.0.1:9443',
    '--https-port=9443',
    '--http-enabled=false',
    '--https-certificate-file=/study/tls.crt',
    '--https-certificate-key-file=/study/tls.key',
  );
  if (!/^[a-f0-9]{64}$/.test(container)) throw Error('No issuer');
  docker(
    'run',
    ...common,
    '--network=container:' + container,
    '--read-only',
    '--user',
    process.getuid() + ':' + process.getgid(),
    '-v',
    fileURLToPath(new URL('.', import.meta.url)) + ':/work:ro',
    '-v',
    realm + ':/fixture.json:ro',
    '-v',
    files + '/tls.crt:/ca.crt:ro',
    '-e',
    'NODE_EXTRA_CA_CERTS=/ca.crt',
    lock.images.node,
    'node',
    '/work/probe.mjs',
  );
} finally {
  try {
    cleanup();
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}
console.log('Synthetic Keycloak login, exclusion and independent revocation passed.');
