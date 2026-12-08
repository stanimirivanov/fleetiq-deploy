import assert from 'node:assert/strict';
import {
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  writeFileSync,
} from 'node:fs';
import { join, resolve } from 'node:path';
import { stringify } from 'yaml';
import { documents } from '../manifests/render.mjs';
import { toolsLock } from '../manifests/toolchain.mjs';
import { root, run } from '../process.mjs';
import { contract, digest } from './contracts.mjs';
import { registryClient, verifyBlobs } from './registry.mjs';

export function packageVersion(revision, run, attempt) {
  assert(
    /^[a-f0-9]{40}$/u.test(revision) &&
      /^[1-9][0-9]*$/u.test(String(run)) &&
      /^[1-9][0-9]*$/u.test(String(attempt)),
    'Invalid immutable package identity',
  );
  return `0.1.0-r${revision}.run${run}.attempt${attempt}`;
}

function chartRender(tools, chart, role, directory, providerLocal, packageRoot) {
  const output = mkdtempSync(join(directory, 'render-'));
  tools.helm(
    [
      'template',
      '--output-dir',
      output,
      'fleetiq',
      chart,
      '--namespace',
      role === 'runtime' ? 'fleetiq-local' : 'fleetiq-data',
      '--kube-version',
      toolsLock.kubernetes,
      '--values',
      resolve(packageRoot, `environments/local-preview/${role}.yaml`),
      ...(providerLocal
        ? [
            '--values',
            resolve(packageRoot, `environments/qualified-local-preview/${role}.yaml`),
          ]
        : []),
    ],
    { cwd: directory },
  );
  // Read Helm's exact files: the process adapter trims terminal output.
  const rendered = new Map();
  for (const file of readdirSync(output, { recursive: true }).sort()) {
    const path = join(output, file);
    if (!lstatSync(path).isFile()) continue;
    const bytes = readFileSync(path);
    documents(bytes.toString('utf8'));
    rendered.set(file, digest(bytes));
  }
  assert(rendered.size > 0, 'Expected rendered workload files');
  return rendered;
}

/** Discovery tags are used only during publication to capture the manifest digest. */
export async function publishChart(
  tools,
  directory,
  chart,
  name,
  version,
  target,
  options = {},
) {
  const repository = `${target}/${name}`;
  const registry = registryClient(repository, options);
  await registry.absent(version);
  tools.helm(['package', chart, '--version', version, '--destination', directory]);
  const archive = join(directory, `${name}-${version}.tgz`);
  const archiveDigest = digest(readFileSync(archive));
  const auth = options.registryConfig
    ? ['--registry-config', options.registryConfig]
    : [];
  const transport = options.loopback ? ['--plain-http'] : [];
  tools.helm(['push', archive, `oci://${target}`, ...auth, ...transport]);
  const published = await registry.object(version);
  const selected = {
    reference: `${repository}@${published.digest}`,
    archive: archiveDigest,
  };
  const pulled = await pullSelectedChart(tools, directory, name, selected, options);
  return { ...selected, pulled, tag: version, registry };
}

async function pullSelectedChart(tools, directory, name, selected, options) {
  const [repository, expected] = selected.reference.split('@');
  assert.match(expected ?? '', /^sha256:[0-9a-f]{64}$/u);
  const registry = registryClient(repository, options);
  const manifest = await registry.object(expected);
  const { archive } = selected;
  await verifyBlobs(registry, manifest.value);
  assert.equal(
    manifest.value.config?.mediaType,
    'application/vnd.cncf.helm.config.v1+json',
    'Unexpected Helm config media type',
  );
  assert.equal(manifest.value.layers?.length, 1, 'Unexpected Helm package layers');
  assert.equal(
    manifest.value.layers[0].mediaType,
    'application/vnd.cncf.helm.chart.content.v1.tar+gzip',
    'Unexpected chart media type',
  );
  assert.equal(
    manifest.value.layers[0].digest,
    archive,
    'Registry chart differs from packaged bytes',
  );
  const output = join(directory, `pulled-${name}`);
  mkdirSync(output);
  tools.helm([
    'pull',
    `oci://${selected.reference}`,
    '--destination',
    output,
    '--content-cache',
    join(directory, 'helm-content-cache'),
    ...(options.registryConfig ? ['--registry-config', options.registryConfig] : []),
    ...(options.loopback ? ['--plain-http'] : []),
  ]);
  const retrieved = readdirSync(output);
  assert.equal(retrieved.length, 1, 'Unexpected OCI pull output');
  assert(retrieved[0].endsWith('.tgz'), 'OCI pull did not produce a chart');
  const pulled = join(output, retrieved[0]);
  assert(
    lstatSync(pulled).isFile() && !lstatSync(pulled).isSymbolicLink(),
    'Linked chart archive refused',
  );
  assert.equal(digest(readFileSync(pulled)), archive, 'Pulled archive differs');
  return pulled;
}

function readInventory(tools, envelope) {
  assert.deepEqual(
    documents(tools.helm(['template', 'inventory', envelope])),
    [],
    'Release envelope must never activate resources',
  );
  const inventory = JSON.parse(
    run('tar', ['-xOf', envelope, 'fleetiq-release/release.json']),
  );
  contract('package-bom', inventory);
  return inventory;
}

function verifyRenders(tools, pulled, role, directory, packageRoot) {
  for (const providerLocal of [false, true]) {
    assert.deepEqual(
      chartRender(tools, pulled, role, directory, providerLocal, packageRoot),
      chartRender(
        tools,
        resolve(packageRoot, 'charts', `fleetiq-${role}`),
        role,
        directory,
        providerLocal,
        packageRoot,
      ),
      'Packaged chart render differs from reviewed source',
    );
  }
}

/** Reopen a selected publication through the same digest, archive and render checks as the publisher. */
export async function prepareReleasePackage(tools, directory, selected, options = {}) {
  const { packageRoot = root } = options;
  const envelope = await pullSelectedChart(
    tools,
    directory,
    'fleetiq-release',
    selected,
    options,
  );
  const inventory = readInventory(tools, envelope);
  const target = selected.reference.slice(0, selected.reference.lastIndexOf('/'));
  for (const role of ['runtime', 'data']) {
    const name = `fleetiq-${role}`;
    const chart = inventory.charts[role];
    assert.equal(
      chart.reference.split('@')[0],
      `${target}/${name}`,
      'Unexpected chart repository',
    );
    const pulled = await pullSelectedChart(tools, directory, name, chart, options);
    verifyRenders(tools, pulled, role, directory, packageRoot);
  }
  return inventory;
}

/** The metadata-only Helm artifact is a portable OCI envelope, with no Kubernetes objects. */
export async function publishReleasePackage(
  tools,
  directory,
  {
    target,
    source,
    run: runId,
    attempt,
    qualification,
    packageRoot = root,
    ...options
  },
) {
  const version = packageVersion(source.revision, runId, attempt);
  const charts = {};
  for (const role of ['runtime', 'data']) {
    const sourceChart = resolve(packageRoot, `charts/fleetiq-${role}`);
    const chart = await publishChart(
      tools,
      directory,
      sourceChart,
      `fleetiq-${role}`,
      version,
      target,
      options,
    );
    verifyRenders(tools, chart.pulled, role, directory, packageRoot);
    charts[role] = { reference: chart.reference, archive: chart.archive };
  }
  const bom = {
    format: 'fleetiq-release-package.v1',
    source,
    version,
    toolchain: digest(
      readFileSync(resolve(packageRoot, 'tools/manifests/tools.lock.json')),
    ),
    qualification: digest(Buffer.from(JSON.stringify(qualification))),
    charts,
  };
  contract('package-bom', bom);
  const metadata = join(directory, 'fleetiq-release');
  mkdirSync(metadata);
  writeFileSync(
    join(metadata, 'Chart.yaml'),
    stringify({
      apiVersion: 'v2',
      name: 'fleetiq-release',
      description: 'FleetIQ immutable package inventory; no workloads or hooks',
      type: 'application',
      version,
    }),
  );
  writeFileSync(join(metadata, 'values.yaml'), '{}\n');
  writeFileSync(join(metadata, 'release.json'), `${JSON.stringify(bom, null, 2)}\n`);
  const result = await publishChart(
    tools,
    directory,
    metadata,
    'fleetiq-release',
    version,
    target,
    options,
  );
  const inventory = readInventory(tools, result.pulled);
  assert.deepEqual(inventory, bom, 'Retrieved inventory differs from published BOM');
  writeFileSync(
    join(directory, 'package-bom.json'),
    `${JSON.stringify(bom, null, 2)}\n`,
  );
  return { bom, reference: result.reference, archive: result.archive };
}
