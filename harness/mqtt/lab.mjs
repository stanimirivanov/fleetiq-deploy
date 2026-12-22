import { randomUUID } from 'node:crypto';
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { isIPv4 } from 'node:net';
import { resolve } from 'node:path';
import { root, run } from '../../tools/process.mjs';

const dir = resolve(root, 'harness/mqtt');
function qualify(version, lab) {
  const project = `mqtt-${randomUUID()}`;
  function docker(...args) {
    return run('docker', ['--host', 'unix:///var/run/docker.sock', ...args], {
      cwd: dir,
      env: {
        PATH: process.env.PATH,
        LAB_UID: String(process.getuid()),
        LAB_GID: String(process.getgid()),
        LAB_DIR: lab,
      },
    });
  }
  function compose(...args) {
    return docker(
      'compose',
      '--env-file',
      '/dev/null',
      '-p',
      project,
      '-f',
      'compose.yaml',
      ...args,
    );
  }
  function inventory() {
    const filter = `label=com.docker.compose.project=${project}`;
    return [
      docker('ps', '-aq', '--filter', filter),
      docker('network', 'ls', '-q', '--filter', filter),
      docker('volume', 'ls', '-q', '--filter', filter),
    ].join('');
  }

  function step(phase, action) {
    try {
      return action();
    } catch {
      throw Error(phase);
    }
  }
  if (inventory()) throw Error('Project already exists');
  try {
    step('private network', () => compose('up', '-d', 'keeper'));
    const address = docker(
      'inspect',
      '--format',
      '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}',
      compose('ps', '-q', 'keeper'),
    );
    if (!isIPv4(address)) throw Error('No private IPv4 address');
    step('credential issuance', () => issue(lab, address));
    const start = () => compose('up', '-d', '--wait', 'broker');
    step('startup', start);
    const check = (phase) =>
      run(
        resolve(root, 'target/mqtt-venv/bin/python'),
        ['-I', resolve(dir, 'probe.py'), address, version, phase],
        { cwd: lab, timeout: 30000 },
      );
    step('TLS, access and interrupted delivery', () => check('before'));
    step('durable broker stop', () => {
      compose('stop', 'broker');
      compose('exec', '-T', 'keeper', 'test', '-s', '/mosquitto/data/mosquitto.db');
    });
    step('broker restart', start);
    step('session, DUP and offline queue', () => check('after'));
  } finally {
    step('cleanup', () => {
      compose('down', '--volumes');
      if (inventory()) throw Error('Cleanup incomplete');
    });
  }
}
function issue(lab, address) {
  const openssl = (...args) => run('openssl', args, { cwd: lab });
  mkdirSync(`${lab}/server`);
  const request = (name, ...args) =>
    openssl(
      'req',
      '-new',
      '-newkey',
      'ec',
      '-pkeyopt',
      'ec_paramgen_curve:prime256v1',
      '-nodes',
      '-subj',
      `/CN=${name.split('/').at(-1)}`,
      '-keyout',
      `${name}.key`,
      ...args,
    );
  request('ca', '-x509', '-days', '1', '-out', 'ca.crt');
  request('stranger', '-x509', '-days', '1', '-out', 'stranger.crt');
  copyFileSync(`${lab}/ca.crt`, `${lab}/server/ca.crt`);
  for (const name of ['server/broker', 'alpha', 'beta', 'probe']) {
    request(name, '-out', 'request.csr');
    writeFileSync(
      `${lab}/extensions`,
      name === 'server/broker'
        ? `extendedKeyUsage=serverAuth\nsubjectAltName=IP:${address}`
        : 'extendedKeyUsage=clientAuth',
    );
    openssl(
      'x509',
      '-req',
      '-in',
      'request.csr',
      '-CA',
      'ca.crt',
      '-CAkey',
      'ca.key',
      '-days',
      '1',
      '-extfile',
      'extensions',
      '-out',
      `${name}.crt`,
    );
  }
  rmSync(`${lab}/ca.key`);
}

process.umask(0o077);
if (process.platform !== 'linux' || !process.getuid() || process.argv.length !== 2)
  throw Error('Run as an ordinary Linux user without arguments');
for (const version of ['3.1.1', '5.0']) {
  const lab = mkdtempSync('/dev/shm/fleetiq-mqtt-');
  try {
    try {
      qualify(version, lab);
    } finally {
      rmSync(lab, { recursive: true });
    }
  } catch (error) {
    console.error(`MQTT ${version} incomplete: ${error.code ?? error.message}`);
    process.exitCode = 1;
    break;
  }
  console.log(
    `Synthetic MQTT ${version}: mTLS, ACLs and identity isolation passed. Session resumed, DUP redelivered, offline message delivered, cleanup passed.`,
  );
}
