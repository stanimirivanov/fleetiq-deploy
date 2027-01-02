import {
  copyFileSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  renameSync,
  rmSync,
} from 'node:fs';
import { resolve } from 'node:path';
import { root, run } from '../process.mjs';

const target = resolve(root, 'target');
mkdirSync(target, { recursive: true });
if (!lstatSync(target).isDirectory()) throw Error('Local target directory required');
const stage = mkdtempSync(`${target}/history-build-`);
const id = 'fleetiq-history-datasource';
const executable = 'gpx_history_linux_amd64';
const options = {
  env: {
    ...process.env,
    CGO_ENABLED: '0',
    GOOS: 'linux',
    GOARCH: 'amd64',
    GOWORK: 'off',
    GOAMD64: 'v1',
  },
  timeout: 300000,
};
try {
  mkdirSync(`${stage}/${id}`);
  for (const name of ['plugin.json', 'module.js', 'logo.svg']) {
    copyFileSync(
      resolve(root, 'plugins/history/assets', name),
      `${stage}/${id}/${name}`,
    );
  }
  for (const [name, pkg] of [
    [`${id}/${executable}`, '.'],
    ['history-probe', './cmd/probe'],
  ]) {
    run(
      'go',
      [
        '-C',
        'plugins/history',
        'build',
        '-mod=readonly',
        '-buildvcs=false',
        '-trimpath',
        '-ldflags=-s -w -buildid=',
        '-o',
        `${stage}/${name}`,
        pkg,
      ],
      options,
    );
  }
  renameSync(`${stage}/${id}`, `${target}/${id}`);
  renameSync(`${stage}/history-probe`, `${target}/history-probe`);
} finally {
  rmSync(stage, { recursive: true, force: true });
}
console.log('Unsigned Linux amd64 package built in target/fleetiq-history-datasource.');
