import { randomBytes, randomUUID } from 'node:crypto';
import {
  chmodSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { fileURLToPath } from 'node:url';
import { lock } from '../policy.mjs';
import { run } from '../process.mjs';
import { grafanaVersion, rootUrl } from './connector.mjs';
import { stageConnector, stageUnsignedControl } from './stage-connector.mjs';

const grafana =
  'grafana/grafana@sha256:5733544633c2af3000acf7cb689848aaa9a87f8562d15e3f27b3f0f1341263a7';
const docker = (...args) =>
  run('docker', ['--host', 'unix:///var/run/docker.sock', ...args], {
    env: { PATH: process.env.PATH },
  });
const label = `fleetiq.fixture=${randomUUID()}`;
const scratch = mkdtempSync(`${tmpdir()}/connector-`);
const config = `${scratch}/config`;
const plugins = `${scratch}/plugins`;
const common = [
  '--pull=never',
  '--rm',
  '--label',
  label,
  '--read-only',
  '--cap-drop=ALL',
  '--security-opt=no-new-privileges',
  '--log-driver=none',
  '--pids-limit=256',
  '--memory=1g',
  '--tmpfs',
  '/tmp:rw,noexec,nosuid,mode=1777,size=64m',
  '-v',
  `${config}:/review:ro`,
];

function prepare(args) {
  if (args.length === 1 && args[0] === '--unsigned-build') {
    return stageUnsignedControl(
      fileURLToPath(
        new URL('../../target/fleetiq-history-datasource', import.meta.url),
      ),
      plugins,
    );
  }
  if (args.length === 1 && args[0] === '--negative-control') {
    const id = 'example-test-datasource';
    mkdirSync(`${plugins}/${id}`);
    writeFileSync(
      `${plugins}/${id}/plugin.json`,
      JSON.stringify({
        id,
        type: 'datasource',
        name: 'Example',
        backend: true,
        executable: 'gpx_test',
        info: { version: '1.0.0' },
        dependencies: { grafanaDependency: '>=13.0.0', plugins: [] },
      }),
    );
    writeFileSync(`${plugins}/${id}/module.js`, '');
    return { id, control: true };
  }
  if (args.length !== 2) throw Error('Expected distribution and reviewed pin');
  const pin = JSON.parse(readFileSync(args[1]));
  stageConnector(args[0], plugins, pin);
  return { id: pin.id, version: pin.version, control: false };
}

function probe() {
  if (/[,:\n]/.test(scratch)) throw Error('Unsupported scratch directory');
  for (const path of [config, plugins]) {
    mkdirSync(path);
    chmodSync(path, 0o755);
  }
  const expected = prepare(process.argv.slice(2));
  // The private parent stays mode 0700. Only its children are mounted.
  for (const [name, value] of [
    ['password', randomBytes(32).toString('hex')],
    ['expected.json', JSON.stringify(expected)],
  ]) {
    writeFileSync(`${config}/${name}`, value);
    chmodSync(`${config}/${name}`, 0o444);
  }
  const server = docker(
    'run',
    ...common,
    '-d',
    '--network=none',
    '--tmpfs',
    '/var/lib/grafana:rw,mode=0777,size=128m',
    '--tmpfs',
    '/var/log/grafana:rw,mode=0777,size=16m',
    '-v',
    `${plugins}:/plugins:ro`,
    '-e',
    'GF_PATHS_PLUGINS=/plugins',
    '-e',
    'GF_SECURITY_ADMIN_PASSWORD__FILE=/review/password',
    '-e',
    'GF_PLUGINS_PREINSTALL_DISABLED=true',
    '-e',
    `GF_SERVER_ROOT_URL=${rootUrl}`,
    '-e',
    'GF_SERVER_HTTP_ADDR=127.0.0.1',
    '-e',
    'GF_ANALYTICS_REPORTING_ENABLED=false',
    '-e',
    'GF_PLUGINS_PUBLIC_KEY_RETRIEVAL_DISABLED=true',
    grafana,
  );
  if (!/^[a-f0-9]{64}$/.test(server)) throw Error('Invalid server identity');
  const result = docker(
    'run',
    ...common,
    `--network=container:${server}`,
    '-v',
    `${fileURLToPath(new URL('.', import.meta.url))}:/work:ro`,
    lock.images.node,
    'node',
    '/work/connector-probe.mjs',
  );
  if (result !== (expected.control ? 'unsigned-rejected' : 'private-loaded'))
    throw Error('Unknown outcome');
  return result;
}

function clean() {
  const owned = () => docker('ps', '-aq', '--no-trunc', '--filter', `label=${label}`);
  for (const id of owned().split('\n').filter(Boolean)) {
    if (!/^[a-f0-9]{64}$/.test(id)) throw Error('Invalid container identity');
    docker('rm', '-f', id);
  }
  if (owned()) throw Error('Incomplete cleanup');
}

try {
  let outcome;
  try {
    outcome = probe();
  } finally {
    try {
      clean();
    } finally {
      rmSync(scratch, { recursive: true, force: true });
    }
  }
  console.log(JSON.stringify({ grafanaVersion, outcome }));
} catch {
  console.error('Connector admission or cleanup failed. No qualification evidence.');
  process.exitCode = 1;
}
