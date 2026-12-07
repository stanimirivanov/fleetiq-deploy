import assert from 'node:assert/strict';
import { appendFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { run } from './process.mjs';

export const qualifierScripts = {
  docker: 'qualify',
  product: 'qualify:product',
  simulator: 'qualify:simulator',
  development: 'qualify:development',
};

const developmentOnly = new Set([
  'local/demo/dev-browser.mjs',
  'local/demo/dev.yaml',
  'local/demo/scanner.Dockerfile',
  'local/demo/vite.config.mjs',
  'tools/demo-dev-lifecycle.mjs',
  'tools/demo-dev-platform-scan.mjs',
  'tools/demo-dev-qualification.mjs',
  'tools/demo-dev-sources.mjs',
  'tools/tests/demo-dev.test.mjs',
]);

function impact(path) {
  if (developmentOnly.has(path)) return 'development';
  // The installed product consumes the edge pin and the opt-in Keycloak fixture
  // consumes the demo backend pin. Keep those reviewed image inputs on the full path.
  if (
    path === 'charts/fleetiq-runtime/qualified-edge.json' ||
    path === 'environments/minimal-demo/backend.json'
  )
    return 'full';
  if (
    /^(?:charts|environments|gitops|operations|harness\/manifests|tools\/manifests)\//u.test(
      path,
    )
  )
    return 'kubernetes';
  if (
    path === 'book/minimal-demo/index.html' ||
    /^(?:docs\/.+\/)?[\w.-]+\.md$/u.test(path) ||
    /^docs\/[\w.-]+\.md$/u.test(path)
  )
    return 'documentation';
  return 'full';
}

export function prQualification(diff) {
  const changes = diff.split('\0');
  assert.equal(changes.pop(), '', 'Malformed changed-file list');
  assert.equal(changes.length % 2, 0, 'Incomplete changed-file list');
  const impacts = new Set();
  for (let index = 0; index < changes.length; index += 2) {
    const [status, path] = [changes[index], changes[index + 1]];
    assert(path, 'Missing changed path');
    impacts.add(/^[ADM]$/u.test(status) ? impact(path) : 'full');
  }
  if (impacts.has('full'))
    return {
      route: 'full',
      reason: 'Shared, Compose, image, or unclassified inputs changed.',
    };
  if (impacts.has('development'))
    return {
      route: 'development',
      reason: 'Development rebuild or HMR verification inputs changed.',
    };
  if (impacts.has('kubernetes'))
    return {
      route: 'offline',
      reason: 'Kubernetes inputs use the Harness manifest and OCI package evidence.',
    };
  return {
    route: 'offline',
    reason: 'Only documentation changed or the merge tree is unchanged.',
  };
}

export function qualificationMatrix(route) {
  assert(
    ['offline', 'development', 'full'].includes(route),
    'Unknown qualification route',
  );
  return Object.entries(qualifierScripts)
    .filter(([group]) => route === 'full' || group === route)
    .map(([group, script]) => ({ group, script }));
}

export function ciQualification(environment, options = {}) {
  const head = environment.GITHUB_SHA ?? '';
  assert.match(head, /^[a-f0-9]{40}$/u, 'Invalid workflow commit');
  const git = (args) => run('git', args, { timeout: 15_000, ...options });
  assert.equal(
    git(['rev-parse', 'HEAD']),
    head,
    'Checkout does not match workflow commit',
  );
  if (environment.GITHUB_EVENT_NAME === 'workflow_dispatch') {
    assert.equal(
      environment.GITHUB_REF,
      'refs/heads/main',
      'Full dispatch requires main',
    );
    assert.equal(
      environment.FLEETIQ_SOURCE_REVISION,
      head,
      'Select the exact main revision',
    );
    return {
      route: 'full',
      reason: 'Full qualification requested for the exact main revision.',
    };
  }
  assert.equal(environment.GITHUB_EVENT_NAME, 'pull_request', 'Unknown CI event');
  const base = environment.FLEETIQ_BASE_SHA ?? '';
  const pullHead = environment.FLEETIQ_HEAD_SHA ?? '';
  for (const sha of [base, pullHead])
    assert.match(sha, /^[a-f0-9]{40}$/u, 'Invalid PR commit');
  assert.equal(
    git(['rev-list', '--parents', '-1', head]),
    `${head} ${base} ${pullHead}`,
    'Workflow checkout does not match the reviewed PR merge and base',
  );
  return prQualification(
    git([
      'diff',
      '--name-status',
      '--no-renames',
      '--no-ext-diff',
      '-z',
      base,
      head,
      '--',
    ]),
  );
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const { route, reason } = ciQualification(process.env);
    const include = qualificationMatrix(route);
    appendFileSync(
      process.env.GITHUB_OUTPUT,
      `route=${route}\nqualifiers=${JSON.stringify(include)}\n`,
    );
    const live = include.map(({ group }) => group).join(', ') || 'none';
    appendFileSync(
      process.env.GITHUB_STEP_SUMMARY,
      `## Deployment verification plan\n\n${reason}\n\n` +
        `- Revision: \`${process.env.GITHUB_SHA}\`\n` +
        '- Required on every run: Harness (including offline manifests and policy), OCI package round trip\n' +
        `- Live qualifiers: ${live}\n`,
    );
  } catch (error) {
    console.error(error.message.split('\n')[0]);
    process.exitCode = 1;
  }
}
