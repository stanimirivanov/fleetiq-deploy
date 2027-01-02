import { createHash } from 'node:crypto';
import {
  chmodSync,
  lstatSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  writeFileSync,
} from 'node:fs';
import { dirname, join } from 'node:path';
import { rootUrl } from './connector.mjs';

const hash = (data) => createHash('sha256').update(data).digest('hex');
function check(ok) {
  if (!ok) throw Error('Connector package refused');
}

function inventory(source) {
  check(lstatSync(source).isDirectory());
  const files = [];
  let total = 0;
  function walk(parent, depth) {
    check(depth < 16);
    for (const entry of readdirSync(join(source, parent), { withFileTypes: true })) {
      check(/^[A-Za-z0-9_][\w.-]*$/.test(entry.name));
      const path = join(parent, entry.name);
      if (entry.isDirectory()) walk(path, depth + 1);
      else {
        const stat = lstatSync(join(source, path));
        check(stat.isFile() && stat.nlink === 1);
        total += stat.size;
        check(total <= 256 * 1024 * 1024 && files.length < 4096);
        files.push(path);
      }
    }
  }
  walk('', 0);
  return files;
}

// The reviewed digest binds the signed message. Only Grafana verifies its signature.
export function stageConnector(source, target, pin) {
  check(
    /^[a-z0-9]+(?:-[a-z0-9]+)*-datasource$/.test(pin.id) &&
      typeof pin.id === 'string' &&
      /^[a-z0-9-]+$/.test(pin.org) &&
      typeof pin.org === 'string' &&
      pin.id.startsWith(`${pin.org}-`) &&
      typeof pin.version === 'string' &&
      /^\d+\.\d+\.\d+$/.test(pin.version),
  );
  const names = inventory(source);
  const read = (name) => readFileSync(join(source, name));
  check(names.includes('MANIFEST.txt') && names.includes('plugin.json'));
  const raw = read('MANIFEST.txt');
  check(raw.length <= 1024 * 1024 && hash(raw) === pin.manifestSha256);
  const [message, signature] = raw
    .toString()
    .replaceAll('\r\n', '\n')
    .split('\n-----BEGIN PGP SIGNATURE-----');
  check(
    message.startsWith('-----BEGIN PGP SIGNED MESSAGE-----\n') &&
      signature?.trimEnd().endsWith('-----END PGP SIGNATURE-----'),
  );
  const manifest = JSON.parse(message.slice(message.indexOf('\n\n') + 2));
  check(
    manifest.plugin === pin.id &&
      manifest.version === pin.version &&
      manifest.signedByOrg === pin.org &&
      manifest.signatureType === 'private' &&
      Array.isArray(manifest.rootUrls) &&
      manifest.rootUrls.length === 1 &&
      manifest.rootUrls[0] === rootUrl,
  );
  const files = manifest.files;
  check(
    names.length === Object.keys(files).length + 1 &&
      !Object.hasOwn(files, 'MANIFEST.txt'),
  );
  const metadata = read('plugin.json');
  const plugin = JSON.parse(metadata);
  check(
    plugin.id === pin.id &&
      plugin.type === 'datasource' &&
      plugin.info.version === pin.version &&
      plugin.backend === true &&
      typeof plugin.executable === 'string' &&
      /^[a-zA-Z0-9_-]+$/.test(plugin.executable),
  );
  const backend = `${plugin.executable}_linux_amd64`;
  check(names.includes(backend) && names.includes('module.js'));
  for (const name of names) {
    const bytes =
      name === 'MANIFEST.txt' ? raw : name === 'plugin.json' ? metadata : read(name);
    if (name !== 'MANIFEST.txt')
      check(Object.hasOwn(files, name) && hash(bytes) === files[name]);
    const out = join(target, pin.id, name);
    mkdirSync(dirname(out), { recursive: true });
    writeFileSync(out, bytes, { flag: 'wx' });
    chmodSync(out, name === backend ? 0o555 : 0o444);
  }
}

export function stageUnsignedControl(source, target) {
  const id = 'fleetiq-history-datasource';
  const binary = 'gpx_history_linux_amd64';
  const names = inventory(source).sort();
  check(names.join('/') === [binary, 'logo.svg', 'module.js', 'plugin.json'].join('/'));
  const dir = join(target, id);
  mkdirSync(dir);
  for (const name of names) {
    const file = join(dir, name);
    writeFileSync(file, readFileSync(join(source, name)), { flag: 'wx' });
    chmodSync(file, name === binary ? 0o555 : 0o444);
  }
  const plugin = JSON.parse(readFileSync(join(dir, 'plugin.json')));
  check(
    plugin.id === id &&
      plugin.backend === true &&
      plugin.executable === 'gpx_history' &&
      plugin.type === 'datasource',
  );
  return { id, control: true };
}
