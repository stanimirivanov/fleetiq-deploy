import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parse } from 'yaml';
import { verifyPublicationWorkflow, verifyWorkflow } from './ci.mjs';
import { qualifierScripts } from './ci-routing.mjs';
import { lock, sourceCompose, validateLock } from './policy.mjs';
import { root, run } from './process.mjs';
import { productCompose } from './product/compose.mjs';
import { productPolicy } from './product/policy.mjs';
import { qualifiedEdge } from './qualified-edge.mjs';

/** Keep the existing opening-summary boundary and identify the guide to repair. */
export function guideSummary(file, contents) {
  if (contents.split('\n').length > 100)
    assert(
      contents.slice(0, 500).includes('TL;DR'),
      `Long guide requires a TL;DR in its first 500 characters: ${file}`,
    );
}

export function structure() {
  validateLock();
  productPolicy(
    productCompose({
      name: 'product-0123456789abcdef',
      owner: '01234567-89ab-cdef-0123-456789abcdef',
      images: {
        backend: `sha256:${'a'.repeat(64)}`,
        edge: qualifiedEdge.image,
        normalEdge: `sha256:${'b'.repeat(64)}`,
      },
      helper: `sha256:${'c'.repeat(64)}`,
      control: resolve(root, '.local/product-policy/control'),
    }),
  );
  verifyWorkflow();
  verifyPublicationWorkflow();
  const packageFile = JSON.parse(readFileSync(resolve(root, 'package.json')));
  assert.equal(packageFile.packageManager, `pnpm@${lock.tools.pnpm}`);
  assert.equal(
    packageFile.scripts.test,
    'node --test --test-concurrency=2 tools/tests/*.test.mjs harness/tests/*.test.mjs',
  );
  assert.equal(
    packageFile.scripts['manifests:install'],
    'node tools/manifests/install.mjs',
  );
  assert.equal(packageFile.scripts.verify, 'node tools/verify.mjs');
  const compose = sourceCompose();
  assert.deepEqual(Object.keys(compose.services).sort(), [
    'backend',
    'edge',
    'postgres',
  ]);
  assert(!compose.services.backend.ports && !compose.services.postgres.ports);
  assert.equal(compose.services.edge.ports[0].host_ip, '127.0.0.1');
  assert.equal(compose.networks.database.internal, true);
  assert.deepEqual(
    compose.services.postgres.healthcheck.test,
    ['CMD', 'pg_isready', '-h', '127.0.0.1', '-U', 'fleetiq', '-d', 'fleetiq'],
    'Database readiness must use TCP, not the temporary initialization socket',
  );
  const caddy = readFileSync(resolve(root, 'local/Caddyfile'), 'utf8');
  for (const rule of [
    'admin off',
    'tls internal',
    'header >Cache-Control "no-store"',
    '@backend path /api /api/* /health/*',
    '@staticAssets path_regexp ^/assets/.*\\.(js|mjs|css|woff|woff2|png|jpg|jpeg|gif|svg|ico)$',
    'handle @staticAssets',
    'try_files {path} /index.html',
  ])
    assert(caddy.includes(rule), 'Required edge policy changed');
  assert(
    !/header_up\s+(?:Host|Origin|Cookie)|header_down\s+(?:Set-Cookie)|tls_insecure_skip_verify/u.test(
      caddy,
    ),
  );
  for (const file of [
    'local/images/backend.Dockerfile',
    'local/images/edge.Dockerfile',
  ])
    assert(
      !/FROM\s+[^$\s]/u.test(readFileSync(resolve(root, file), 'utf8')),
      'Image bases must come from the reviewed artifact lock',
    );
  const workflow = parse(
    readFileSync(resolve(root, '.github/workflows/ci.yml'), 'utf8'),
  );
  assert.deepEqual(Object.keys(workflow.on), ['workflow_dispatch']);
  assert.equal(
    workflow.jobs.route.if,
    "github.ref == 'refs/heads/main' && inputs.source_revision == github.sha",
  );
  assert.equal(workflow.jobs.structural.needs, 'route');
  assert.equal(workflow.jobs.packages.needs, 'route');
  assert.deepEqual(workflow.permissions, { contents: 'read' });
  const requiredCommands = {
    build: [
      'pnpm install --frozen-lockfile',
      'pnpm local sources',
      'pnpm local build',
      'node tools/ci-images.mjs export',
    ],
    packages: [
      'pnpm install --frozen-lockfile',
      'pnpm secrets:install',
      'pnpm packages:check',
    ],
    qualify: [
      'pnpm install --frozen-lockfile',
      'pnpm secrets:install',
      'node tools/ci-images.mjs import',
      'pnpm development:sources',
      'pnpm "$FLEETIQ_QUALIFIER"',
      'node tools/ci-evidence.mjs "$FLEETIQ_GROUP"',
    ],
    route: ['node tools/ci-routing.mjs'],
    structural: [
      'pnpm install --frozen-lockfile',
      'pnpm secrets:install',
      'pnpm manifests:install',
      'pnpm check',
    ],
    verdict: [],
  };
  assert.deepEqual(
    Object.keys(workflow.jobs).sort(),
    Object.keys(requiredCommands).sort(),
  );
  const expectedActions = {
    'actions/checkout': 'v7',
    'actions/setup-node': 'v7',
    'actions/upload-artifact': 'v7',
    'actions/download-artifact': 'v7',
  };
  for (const [name, job] of Object.entries(workflow.jobs)) {
    assert(!job['continue-on-error'] && !job.permissions);
    for (const step of job.steps) {
      assert(!step['continue-on-error']);
      if (step.uses) {
        const [action, version] = step.uses.split('@');
        assert.equal(version, expectedActions[action], 'Unreviewed CI action');
      }
    }
    const commands = job.steps.map((step) => step.run);
    for (const command of requiredCommands[name])
      assert(commands.includes(command), `Missing CI command in ${name}: ${command}`);
  }
  assert.equal(
    workflow.jobs.qualify.strategy.matrix.include,
    `\${{ fromJSON(needs.route.outputs.qualifiers) }}`,
  );
  for (const [group, script] of Object.entries(qualifierScripts))
    assert.equal(packageFile.scripts[script], `node tools/verify.mjs ${group}`);
  const sourceAccess = Object.values(workflow.jobs)
    .flatMap((job) => job.steps)
    .filter((step) => step.env?.GH_TOKEN);
  assert.deepEqual(
    sourceAccess.map((step) => step.run),
    ['pnpm local sources', 'pnpm development:sources'],
  );
  for (const { env } of sourceAccess)
    assert.equal(env.GH_TOKEN, `\${{ secrets.FLEETIQ_SOURCE_READ_TOKEN }}`);
  const tracked = run('git', [
    'ls-files',
    '--cached',
    '--others',
    '--exclude-standard',
    '-z',
  ])
    .split('\0')
    .filter(Boolean);
  for (const file of tracked) {
    assert(
      !/(?:^|\/)(?:\.local|\.env)(?:\/|$)/u.test(file),
      'Private configuration must not enter Git',
    );
    if (!file.endsWith('.md') || !existsSync(resolve(root, file))) continue;
    const bytes = readFileSync(resolve(root, file), 'utf8');
    guideSummary(file, bytes);
    for (const match of bytes.matchAll(/\]\(([^)#]+)(?:#[^)]*)?\)/gu)) {
      if (/^(?:https?:|mailto:)/u.test(match[1])) continue;
      assert(
        existsSync(resolve(root, file, '..', match[1])),
        `Broken documentation link: ${file}`,
      );
    }
  }
}
