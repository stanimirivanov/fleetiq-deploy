import assert from 'node:assert/strict';
import { lstatSync, readFileSync, realpathSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  consumerLabel,
  demoNamespaces,
  minimalDemoNamespace,
} from './minimal-demo-network.mjs';

export const managedByLabel = 'app.kubernetes.io/managed-by';

export function argoNamespaces(consumer) {
  const apps = minimalDemoNamespace(demoNamespaces(consumer).apps, consumer);
  apps.metadata.labels[managedByLabel] = consumer;
  const releases = {
    apiVersion: 'v1',
    kind: 'Namespace',
    metadata: {
      name: `${consumer}-releases`,
      labels: { [consumerLabel]: consumer, [managedByLabel]: consumer },
    },
  };
  return { apps, releases };
}

export function privateArgoFile(path, maxBytes) {
  assert(
    typeof path === 'string' && resolve(path) === path,
    'Use an absolute private path',
  );
  const stat = lstatSync(path);
  assert(
    stat.isFile() &&
      realpathSync(path) === path &&
      stat.nlink === 1 &&
      stat.uid === process.getuid() &&
      (stat.mode & 0o077) === 0 &&
      stat.size > 0 &&
      stat.size <= maxBytes,
    'Use a bounded owned private file',
  );
  return path;
}

function render(selection, asset) {
  assert.deepEqual(Object.keys(selection ?? {}).sort(), [
    'approvedTemplate',
    'consumer',
  ]);
  const { consumer, approvedTemplate } = selection;
  assert(
    typeof approvedTemplate === 'string' &&
      /^[a-z][a-z0-9-]{0,61}[a-z0-9]$/u.test(approvedTemplate),
    'Select one exact reviewed template name',
  );
  const { apps, releases } = argoNamespaces(consumer);
  if (asset === 'namespaces')
    return { apiVersion: 'v1', kind: 'List', items: [apps, releases] };
  return {
    consumer,
    workloadNamespaces: [apps.metadata.name],
    approvedTemplates: [approvedTemplate],
  };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const [, , path, asset, ...extra] = process.argv;
    assert(!extra.length && ['namespaces', 'delegation'].includes(asset));
    const selection = JSON.parse(readFileSync(privateArgoFile(path, 4_096), 'utf8'));
    console.log(JSON.stringify(render(selection, asset), null, 2));
  } catch {
    console.error(
      'Minimal-demo Argo render refused the reviewed selection or asset name.',
    );
    process.exitCode = 1;
  }
}
