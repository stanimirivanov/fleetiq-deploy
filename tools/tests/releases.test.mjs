import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import {
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmdirSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { basename, dirname, join } from 'node:path';
import test from 'node:test';
import { crc32 } from 'node:zlib';
import { expectedPublicationWorkflow, verifyPublicationWorkflow } from '../ci.mjs';
import { checkContracts, contract, digest } from '../releases/contracts.mjs';
import { publicationEvidence, reportArchive } from '../releases/evidence.mjs';
import { releaseBoundary } from '../releases/git-policy.mjs';
import { maintainer, publicationRequest, reviewedCi } from '../releases/github.mjs';
import { packageVersion } from '../releases/packages.mjs';
import { phaseAdmission } from '../releases/phase-policy.mjs';
import { verifyPublication } from '../releases/provenance.mjs';
import { verifierResult } from '../releases/qualify-kubernetes.mjs';
import { blobLocation, registryClient, verifyBlobs } from '../releases/registry.mjs';
import { admitCandidate, admitPromotion } from '../releases/selection.mjs';
import {
  assertReleaseReadbackRefused,
  fixtureFetch,
  fixtureToken,
  prepareReadbackOutput,
  readbackReceipt,
  readbackRun,
  runReleaseReadback,
} from './release-readback-fixture.mjs';

const sha = 'a'.repeat(40);
const tree = 'b'.repeat(40);
const hash = `sha256:${'c'.repeat(64)}`;
const now = Date.parse('2026-10-19T12:00:00Z');
const source = { repository: 'stanimirivanov/fleetiq-deploy', revision: sha };
const publication = { run: 12, attempt: 1, artifactDigest: hash, recordDigest: hash };
const input = { source, digest: hash };

test('OCI Job result requires the pinned image and source-bound passing checks', () => {
  const result = {
    revision: sha,
    inputDigest: hash,
    checks: {
      emptyCatalog: true,
      archives: true,
      renders: true,
      missing: true,
      overwrite: true,
      retag: true,
    },
    artifacts: Object.fromEntries(
      ['runtime', 'data', 'envelope'].map((role) => [
        role,
        { archive: hash, oci: hash },
      ]),
    ),
  };
  const pod = {
    status: {
      phase: 'Succeeded',
      initContainerStatuses: [{ name: 'registry', restartCount: 0 }],
      containerStatuses: [
        {
          name: 'verifier',
          imageID: hash,
          restartCount: 0,
          state: { terminated: { exitCode: 0, message: JSON.stringify(result) } },
        },
      ],
    },
  };
  const validate = () => verifierResult(pod, sha, hash, hash);
  assert.deepEqual(validate(), result);
  const [container] = pod.status.containerStatuses;
  const [registry] = pod.status.initContainerStatuses;
  registry.restartCount = 1;
  assert.throws(validate, /fresh registry/u);
  registry.restartCount = 0;
  container.imageID = digest('unexpected image');
  assert.throws(validate, /pinned verifier/u);
  container.imageID = hash;
  container.state.terminated.exitCode = 1;
  assert.throws(validate, /did not complete/u);
  container.state.terminated.exitCode = 0;
  for (const invalid of [
    { ...result, inputDigest: digest('different input') },
    { ...result, checks: { ...result.checks, missing: false } },
    { ...result, artifacts: { ...result.artifacts, envelope: { archive: hash } } },
  ]) {
    container.state.terminated.message = JSON.stringify(invalid);
    assert.throws(validate, /differs/u);
  }
  container.state.terminated.message = '{"revision"';
  assert.throws(validate, /malformed JSON/u);
});

function fixture() {
  const release = {
    format: 'fleetiq-release.v1',
    id: 'release-1',
    package: {
      reference: `ghcr.io/stanimirivanov/fleetiq-deploy/fleetiq-release@${hash}`,
      source,
      publication,
    },
    images: Object.fromEntries(
      [
        ['backend', 'fleetiq-platform'],
        ['ux', 'fleetiq-ui'],
      ].map(([role, repo]) => [
        role,
        {
          reference: `ghcr.io/stanimirivanov/${repo}@${hash}`,
          source: { repository: `stanimirivanov/${repo}`, revision: sha },
          publication,
        },
      ]),
    ),
    inputs: { infrastructure: input, tools: input, workflowTemplate: null },
    migrations: [
      {
        version: '202610190001',
        description: 'initial schema',
        checksum: 'd'.repeat(96),
      },
    ],
  };
  const candidate = {
    format: 'fleetiq-release-candidate.v1',
    release: hash,
    releaseId: release.id,
    environment: 'local',
    clusterUid: 'cluster-incarnation-1',
    expectedCurrent: null,
    phases: [{ name: 'activation', commit: sha, tree }],
    policy: {
      mode: 'install',
      execution: 'guided',
      migration: 'none',
      backup: 'none',
      created: '2026-10-19T11:00:00Z',
      expires: '2026-10-19T13:00:00Z',
    },
  };
  const context = {
    releaseDigest: hash,
    environment: 'local',
    clusterUid: candidate.clusterUid,
    currentDigest: null,
    recoveryRequired: false,
    clean: true,
    candidateReviewed: true,
    maxLifetimeMs: 86400000,
    now,
    reviewedPhases: new Map([[sha, { tree, name: 'activation' }]]),
    emptyTargetVerified: true,
    verifiedInputs: new Map(
      Object.entries(release.inputs)
        .filter(([, value]) => value)
        .map(([key, value]) => [
          key,
          `${value.source.repository}@${value.source.revision}:${value.digest}`,
        ]),
    ),
    verifiedPublications: new Map(
      Object.entries({ package: release.package, ...release.images }).map(
        ([role, value]) => [role, JSON.stringify(value)],
      ),
    ),
    verifiedMigrationInventory: JSON.stringify(release.migrations),
  };
  const request = {
    format: 'fleetiq-release-request.v1',
    id: 'request-1',
    candidate: hash,
    candidateCommit: sha,
    environment: 'local',
    clusterUid: candidate.clusterUid,
    expectedCurrent: null,
    created: candidate.policy.created,
    expires: candidate.policy.expires,
  };
  return { release, candidate, context, request };
}

test('closed release contracts compile offline and reject unknown nested fields/types', () => {
  assert.equal(checkContracts().contracts, 6);
  const { release, candidate, request } = fixture();
  for (const [name, value] of [
    ['release-bom', release],
    ['candidate', candidate],
    ['request', request],
  ]) {
    contract(name, value);
    assert.throws(() => contract(name, { ...value, approved: true }));
  }
  const altered = structuredClone(candidate);
  altered.policy.approved = true;
  assert.throws(() => contract('candidate', altered));
  assert.throws(() => contract('candidate', { ...candidate, clusterUid: 123 }));
  assert.throws(() =>
    contract('release-bom', {
      ...release,
      images: { ...release.images, spare: release.images.ux },
    }),
  );
  assert.throws(() => contract('candidate', { ...candidate, release: 'latest' }));
  const receipt = {
    format: 'fleetiq-release-receipt.v1',
    requestId: request.id,
    candidate: hash,
    release: hash,
    environment: 'local',
    clusterUid: candidate.clusterUid,
    previous: null,
    outcome: 'recovery-required',
    phase: 'migration',
    revision: sha,
    evidence: [hash],
    finished: '2026-10-19T12:00:00Z',
  };
  contract('receipt', receipt);
  assert.throws(() => contract('receipt', { ...receipt, outcome: 'rolled-back' }));
  assert.notEqual(
    digest(Buffer.from('{}\n')),
    digest(Buffer.from('{}\r\n')),
    'Records bind bytes, including line endings',
  );
});

test('candidate admission needs independent publication/review/live-target evidence', () => {
  const { candidate, release, context } = fixture();
  assert.equal(admitCandidate(candidate, release, context).activation, 'not-performed');
  const changes = [
    (v) => {
      v.context.clusterUid = 'other-cluster';
    },
    (v) => {
      v.context.currentDigest = hash;
    },
    (v) => {
      v.context.recoveryRequired = true;
    },
    (v) => {
      v.context.clean = false;
    },
    (v) => {
      v.context.candidateReviewed = false;
    },
    (v) => {
      v.context.emptyTargetVerified = false;
    },
    (v) => {
      v.context.reviewedPhases.clear();
    },
    (v) => {
      v.candidate.phases[0].tree = sha;
    },
    (v) => {
      v.context.verifiedPublications.delete('ux');
    },
    (v) => {
      v.context.verifiedInputs.delete('infrastructure');
    },
    (v) => {
      v.context.verifiedMigrationInventory = '[]';
    },
    (v) => {
      v.candidate.policy.expires = '2026-10-19T12:00:00Z';
    },
    (v) => {
      v.candidate.policy.created = '2026-10-19T12:01:00Z';
    },
    (v) => {
      v.candidate.policy.expires = '2026-10-21T12:00:00Z';
    },
    (v) => {
      v.candidate.policy.expires = '2026-02-31T12:00:00Z';
    },
    (v) => {
      v.candidate.policy.execution = 'workflow';
    },
    (v) => {
      v.candidate.policy.mode = 'upgrade';
    },
    (v) => {
      v.candidate.policy.migration = 'forward-only';
    },
    (v) => {
      v.release.migrations.push({
        ...v.release.migrations[0],
        checksum: 'e'.repeat(96),
      });
      v.context.verifiedMigrationInventory = JSON.stringify(v.release.migrations);
    },
  ];
  for (const change of changes) {
    const value = fixture();
    change(value);
    assert.throws(() => admitCandidate(value.candidate, value.release, value.context));
  }
});

test('maintenance precedes drain, backup and irreversible approval; continuations need the same live lease', () => {
  const { candidate, release, context, request } = fixture();
  candidate.expectedCurrent = hash;
  context.currentDigest = hash;
  candidate.policy.mode = 'upgrade';
  candidate.policy.migration = 'forward-only';
  candidate.policy.backup = 'required';
  candidate.phases.unshift(
    { name: 'maintenance', commit: 'd'.repeat(40), tree },
    { name: 'migration', commit: 'e'.repeat(40), tree },
  );
  for (const phase of candidate.phases)
    context.reviewedPhases.set(phase.commit, { tree, name: phase.name });
  assert.equal(admitCandidate(candidate, release, context).outcome, 'eligible');
  const maintenance = {
    leaseHeld: true,
    usedRequestIds: new Set(),
    completedPhases: new Set(),
    phase: 'maintenance',
    targetRevision: 'd'.repeat(40),
    activeRevision: tree,
  };
  phaseAdmission(request, candidate, maintenance);
  const migration = {
    ...maintenance,
    usedRequestIds: new Set([request.id]),
    activeRequest: {
      id: request.id,
      candidate: request.candidate,
      principal: 'release',
    },
    principal: 'release',
    completedPhases: new Set(['maintenance']),
    phase: 'migration',
    targetRevision: 'e'.repeat(40),
    drainVerified: true,
    backupDigest: hash,
    verifiedBackups: new Set([hash]),
    irreversibleApproval: true,
  };
  phaseAdmission(request, candidate, migration);
  for (const change of [
    { drainVerified: false },
    { irreversibleApproval: false },
    { verifiedBackups: new Set() },
    { leaseHeld: false },
    { activeRequest: null },
    { completedPhases: new Set(['activation']) },
    { principal: 'other' },
  ])
    assert.throws(() =>
      phaseAdmission(request, candidate, { ...migration, ...change }),
    );
  assert.throws(() =>
    phaseAdmission(request, candidate, {
      ...maintenance,
      phase: 'activation',
      targetRevision: sha,
    }),
  );
  phaseAdmission(request, candidate, {
    ...migration,
    completedPhases: new Set(['maintenance', 'migration']),
    phase: 'activation',
    targetRevision: sha,
  });
});

test('promotion requires a distinct principal, active-ref CAS, fresh request identity and reviewed exact phase', () => {
  const { candidate, request } = fixture();
  const context = {
    leaseHeld: true,
    completedPhases: new Set(),
    clusterUid: candidate.clusterUid,
    currentDigest: null,
    recoveryRequired: false,
    candidateDigest: hash,
    candidateCommit: sha,
    selectionOutcome: 'eligible',
    principal: 'fleet-release',
    registeredReleasePrincipal: 'fleet-release',
    activationRef: 'refs/heads/environments/local/active',
    activeRevision: tree,
    expectedActiveRevision: tree,
    usedRequestIds: new Set(),
    now,
    maxLifetimeMs: 86400000,
    targetRevision: sha,
    phase: 'activation',
  };
  assert.equal(admitPromotion(request, candidate, context).compareAndSwap.after, sha);
  for (const change of [
    { principal: 'candidate-ci' },
    { principal: undefined, registeredReleasePrincipal: undefined },
    { activationRef: 'refs/heads/main' },
    { activeRevision: sha },
    { candidateDigest: digest(Buffer.from('changed')) },
    { usedRequestIds: new Set([request.id]) },
    { usedRequestIds: undefined },
    { targetRevision: tree },
    { selectionOutcome: 'unverified' },
    { now: now + 86400000 },
  ])
    assert.throws(() => admitPromotion(request, candidate, { ...context, ...change }));
});

test('candidate boundary rejects active edits, deletions, ApplicationSets and main-tracking Argo graphs', () => {
  const { candidate } = fixture();
  releaseBoundary(
    [['releases/candidates/local.json', JSON.stringify(candidate)]],
    new Set(['releases/candidates/local.json']),
  );
  for (const file of ['releases/active/local.json', 'releases/active/removed.yaml'])
    assert.throws(() => releaseBoundary([], new Set([file])));
  for (const kind of ['Application', 'ApplicationSet'])
    assert.throws(() =>
      releaseBoundary(
        [
          [
            'environments/local/app.yaml',
            `apiVersion: argoproj.io/v1alpha1\nkind: ${kind}\nspec:\n  source:\n    targetRevision: main\n`,
          ],
        ],
        new Set(),
      ),
    );
});

test('maintainer-only publication binds exact manual main, latest passing CI and immutable identity', () => {
  const request = {
    repository: source.repository,
    event: 'workflow_dispatch',
    ref: 'refs/heads/main',
    revision: sha,
    workflowRevision: sha,
    run: '12',
    attempt: '1',
  };
  publicationRequest(request, sha);
  for (const change of [
    { event: 'push' },
    { ref: 'refs/heads/feature' },
    { revision: tree },
    { run: '0' },
  ])
    assert.throws(() => publicationRequest({ ...request, ...change }, sha));
  maintainer({ user: { login: 'operator' }, permission: 'admin' }, 'operator');
  assert.throws(() =>
    maintainer({ user: { login: 'operator' }, permission: 'write' }, 'operator'),
  );
  const pulls = [
    {
      number: 7,
      merged_at: 'today',
      merge_commit_sha: sha,
      base: { ref: 'main' },
      head: { sha: tree, repo: { full_name: source.repository } },
    },
  ];
  const run = {
    id: 1,
    run_attempt: 1,
    head_sha: tree,
    event: 'pull_request',
    status: 'completed',
    conclusion: 'success',
    path: '.github/workflows/ci.yml',
    display_title: `FleetIQ PR 7 from ${tree} to main at ${sha}`,
  };
  assert.equal(reviewedCi(pulls, { workflow_runs: [run] }, sha).tested_revision, sha);
  assert.throws(() =>
    reviewedCi(
      pulls,
      { workflow_runs: [run, { ...run, id: 2, conclusion: 'failure' }] },
      sha,
    ),
  );
  assert.throws(() =>
    reviewedCi(
      pulls,
      { workflow_runs: [{ ...run, display_title: 'unbound checkout' }] },
      sha,
    ),
  );
  assert.match(packageVersion(sha, '12', '1'), /^0\.1\.0-r/u);
  assert.throws(() => packageVersion('main', '12', '1'));
  assert.throws(() => registryClient('registry.example/arbitrary'));
  assert.throws(() => registryClient('127.0.0.1:5000/test'));
  assert.equal(
    blobLocation(
      'https://pkg-containers.githubusercontent.com/blobs/x?grant=public-test',
    ).hostname,
    'pkg-containers.githubusercontent.com',
  );
  for (const url of [
    'http://pkg-containers.githubusercontent.com/x',
    'https://attacker.example/x',
    'https://pkg-containers.githubusercontent.com.attacker.example/x',
    'https://user:private@pkg-containers.githubusercontent.com/x',
    'https://pkg-containers.githubusercontent.com:8443/x',
  ])
    assert.throws(() => blobLocation(url));
});

test('publication workflow preserves least privilege, no push trigger and all qualification gates', () => {
  verifyPublicationWorkflow();
  verifyPublicationWorkflow(expectedPublicationWorkflow.replaceAll('\n', '\r\n'));
  for (const [before, after] of [
    ['packages: write', 'contents: write'],
    ['needs: authorize', 'needs: []'],
    ['workflow_dispatch:', 'push:'],
    ['pnpm check', 'echo skipped'],
    ['pnpm packages:check', 'echo skipped'],
    ['persist-credentials: false', 'persist-credentials: true'],
    ['actions/checkout@v7', 'actions/checkout@v8'],
  ])
    assert.throws(() =>
      verifyPublicationWorkflow(expectedPublicationWorkflow.replace(before, after)),
    );
});

// Stored ZIP builder is test-only, to exercise the maintained reader with hostile inputs.
function zip(entries) {
  const local = [];
  const central = [];
  let offset = 0;
  for (const [path, content, mode = 0o100644] of entries) {
    const name = Buffer.from(path);
    const bytes = Buffer.from(content);
    const crc = crc32(bytes);
    const header = Buffer.alloc(30);
    header.writeUInt32LE(0x04034b50);
    header.writeUInt16LE(20, 4);
    header.writeUInt32LE(crc, 14);
    header.writeUInt32LE(bytes.length, 18);
    header.writeUInt32LE(bytes.length, 22);
    header.writeUInt16LE(name.length, 26);
    local.push(header, name, bytes);
    const directory = Buffer.alloc(46);
    directory.writeUInt32LE(0x02014b50);
    directory.writeUInt16LE(0x0314, 4);
    directory.writeUInt16LE(20, 6);
    directory.writeUInt32LE(crc, 16);
    directory.writeUInt32LE(bytes.length, 20);
    directory.writeUInt32LE(bytes.length, 24);
    directory.writeUInt16LE(name.length, 28);
    directory.writeUInt32LE((mode << 16) >>> 0, 38);
    directory.writeUInt32LE(offset, 42);
    central.push(directory, name);
    offset += header.length + name.length + bytes.length;
  }
  const records = Buffer.concat(central);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50);
  end.writeUInt16LE(entries.length, 8);
  end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(records.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...local, records, end]);
}

test('evidence reader rejects traversal, links, ambiguous reports, non-JSON and expanded bounds', async () => {
  assert.equal(
    (await reportArchive(zip([['reports/publication.json', '{}']])))
      .get('publication.json')
      .toString(),
    '{}',
  );
  for (const entries of [
    [['../publication.json', '{}']],
    [['linked.json', '{}', 0o120777]],
    [
      ['a/publication.json', '{}'],
      ['b/publication.json', '{}'],
    ],
    [['secret.txt', 'no']],
    [['huge.json', 'x'.repeat(32 * 1024 * 1024)]],
  ])
    await assert.rejects(() => reportArchive(zip(entries)));
});

test('UX evidence selects the trusted publication run directory without qualification fallback', async () => {
  const options = { directory: '12-1' };
  const reports = await reportArchive(
    zip([
      ['qualification-id/qualification.json', '{"outcome":"passed"}'],
      ['12-11/publication.json', '{"wrong":"attempt"}'],
      ['12-1/publication.json', '{"exact":"publication"}'],
      ['12-1/qualification.json', '{"exact":"qualification"}'],
    ]),
    options,
  );
  assert.deepEqual([...reports.keys()], ['publication.json', 'qualification.json']);
  assert.equal(
    reports.get('qualification.json').toString(),
    '{"exact":"qualification"}',
  );
  for (const entries of [
    [['qualification-id/publication.json', '{}']],
    [['12-11/publication.json', '{}']],
    [['12-1/nested/publication.json', '{}']],
    [
      ['12-1/publication.json', '{}'],
      ['12-1/publication.json', '{}'],
    ],
    [
      ['12-1/publication.json', '{}'],
      ['other/secret.txt', 'no'],
    ],
    [
      ['12-1/publication.json', '{}'],
      ['other/link.json', '{}', 0o120777],
    ],
    [
      ['12-1/publication.json', '{}'],
      ['../escape.json', '{}'],
    ],
    [
      ['12-1/publication.json', '{}'],
      ['other/huge.json', 'x'.repeat(32 * 1024 * 1024)],
    ],
  ])
    await assert.rejects(() => reportArchive(zip(entries), options));
  for (const directory of ['../12-1', '12-1/', '12-1/other', '12-0'])
    await assert.rejects(() => reportArchive(zip([]), { directory }));
});

test('schema-valid producer claims cannot substitute for independent GitHub publication evidence', () => {
  const { release } = fixture();
  const selected = structuredClone(release.images.backend);
  const qualification = Buffer.from('{"outcome":"passed"}\n');
  const record = {
    format: 'fleetiq-image-publication.v1',
    outcome: 'published',
    image: selected.reference,
    source: { revision: sha, dirty: false },
    authorization: {
      repository: selected.source.repository,
      revision: sha,
      run: '12',
      attempt: '1',
      actor: 'operator',
      triggeringActor: 'operator',
    },
    qualification: digest(qualification),
  };
  const bytes = Buffer.from(JSON.stringify(record));
  selected.publication.recordDigest = digest(bytes);
  const reports = new Map([
    ['publication.json', bytes],
    ['qualification.json', qualification],
  ]);
  const run = {
    id: 12,
    run_attempt: 1,
    repository: { full_name: selected.source.repository },
    path: '.github/workflows/publish-image.yml',
    event: 'workflow_dispatch',
    head_branch: 'main',
    head_sha: sha,
    status: 'completed',
    conclusion: 'success',
    actor: { login: 'operator' },
    triggering_actor: { login: 'operator' },
  };
  publicationEvidence('backend', selected, run, reports);
  for (const change of [
    { conclusion: 'failure' },
    { event: 'push' },
    { head_sha: tree },
    { path: '.github/workflows/untrusted.yml' },
    { run_attempt: 2 },
    { actor: { login: 'other' } },
  ])
    assert.throws(() =>
      publicationEvidence('backend', selected, { ...run, ...change }, reports),
    );
  assert.throws(() => publicationEvidence('ux', selected, run, reports));
  assert.throws(() => publicationEvidence('backend', selected, run, new Map()));
});

test('new UI selections reject historical or mixed repository and image identities', () => {
  const { release } = fixture();
  assert.equal(release.images.ux.source.repository, 'stanimirivanov/fleetiq-ui');
  contract('release-bom', release);
  for (const repository of ['stanimirivanov/fleetiq-ux', 'other/fleetiq-ui']) {
    const changed = structuredClone(release);
    changed.images.ux.source.repository = repository;
    assert.throws(() => contract('release-bom', changed));
  }
  const selected = release.images.ux;
  const qualification = Buffer.from('{"outcome":"passed"}\n');
  const record = {
    format: 'fleetiq-image-publication.v1',
    outcome: 'published',
    image: selected.reference,
    source: { revision: sha, dirty: false },
    authorization: {
      repository: selected.source.repository,
      revision: sha,
      run: '12',
      attempt: '1',
      actor: 'operator',
      triggeringActor: 'operator',
    },
    qualification: digest(qualification),
  };
  const bytes = Buffer.from(JSON.stringify(record));
  selected.publication.recordDigest = digest(bytes);
  const reports = new Map([
    ['publication.json', bytes],
    ['qualification.json', qualification],
  ]);
  const run = {
    id: 12,
    run_attempt: 1,
    repository: { full_name: selected.source.repository },
    path: '.github/workflows/publish-image.yml',
    event: 'workflow_dispatch',
    head_branch: 'main',
    head_sha: sha,
    status: 'completed',
    conclusion: 'success',
    actor: { login: 'operator' },
    triggering_actor: { login: 'operator' },
  };
  publicationEvidence('ux', selected, run, reports);
  for (const changed of [
    {
      ...selected,
      source: { ...selected.source, repository: 'stanimirivanov/fleetiq-ux' },
    },
    { ...selected, reference: `ghcr.io/stanimirivanov/fleetiq-ux@${hash}` },
  ])
    assert.throws(() => publicationEvidence('ux', changed, run, reports));
  assert.throws(() =>
    publicationEvidence(
      'ux',
      selected,
      {
        ...run,
        repository: { full_name: 'stanimirivanov/fleetiq-ux' },
      },
      reports,
    ),
  );
});

test('live OCI descriptor checks reject missing blobs, wrong sizes and retagged bytes', async (context) => {
  let status = 200;
  let length = '2';
  let identity = hash;
  const server = createServer((_request, response) => {
    response.writeHead(status, {
      'Content-Length': length,
      'Docker-Content-Digest': identity,
    });
    response.end();
  });
  await new Promise((ready) => server.listen(0, '127.0.0.1', ready));
  context.after(() => new Promise((done) => server.close(done)));
  const registry = registryClient(`127.0.0.1:${server.address().port}/fixture`, {
    loopback: true,
  });
  const descriptor = { digest: hash, size: 2 };
  await verifyBlobs(registry, { config: descriptor, layers: [descriptor] });
  status = 404;
  await assert.rejects(() => registry.descriptor(descriptor));
  status = 200;
  length = '3';
  await assert.rejects(() => registry.descriptor(descriptor));
  length = '2';
  identity = digest(Buffer.from('changed'));
  await assert.rejects(() => registry.descriptor(descriptor));
  await assert.rejects(() => registry.descriptor({ digest: 'latest', size: 2 }));
});

test('GHCR blob redirects reach only approved storage without forwarding registry credentials', async (context) => {
  const content = Buffer.from('{}');
  const reference = digest(content);
  let location = 'https://pkg-containers.githubusercontent.com/blob';
  let storageStatus = 200;
  let storageRequests = 0;
  context.mock.method(globalThis, 'fetch', async (input, options = {}) => {
    const url = new URL(input);
    if (url.hostname === 'ghcr.io' && url.pathname === '/token')
      return Response.json({ token: 'fixture' });
    if (url.hostname === 'ghcr.io') {
      assert.equal(options.redirect, 'manual');
      assert.equal(options.headers.Authorization, 'Bearer fixture');
      return new Response(null, { status: 307, headers: { Location: location } });
    }
    assert.equal(url.hostname, 'pkg-containers.githubusercontent.com');
    assert.equal(options.redirect, 'error');
    assert.equal(options.headers, undefined);
    storageRequests += 1;
    return new Response(options.method === 'HEAD' ? null : content, {
      status: storageStatus,
      headers: { 'Content-Length': String(content.length) },
    });
  });
  const registry = registryClient('ghcr.io/stanimirivanov/fixture');
  assert.equal((await registry.object(reference, 'blobs')).digest, reference);
  await registry.descriptor({ digest: reference, size: content.length });
  assert.equal(storageRequests, 2);
  await assert.rejects(() => registry.object(reference), /OCI object unavailable/);
  assert.equal(storageRequests, 2, 'Manifest redirects must never reach storage');
  for (const forbidden of [
    'https://example.com/blob',
    'http://pkg-containers.githubusercontent.com/blob',
    'https://pkg-containers.githubusercontent.com:8443/blob',
  ]) {
    location = forbidden;
    await assert.rejects(
      () => registry.object(reference, 'blobs'),
      /Untrusted registry blob redirect/,
    );
    await assert.rejects(
      () => registry.descriptor({ digest: reference, size: 2 }),
      /Untrusted registry blob redirect/,
    );
  }
  assert.equal(storageRequests, 2, 'Untrusted destinations must never be fetched');
  location = 'https://pkg-containers.githubusercontent.com/blob';
  storageStatus = 307;
  await assert.rejects(
    () => registry.object(reference, 'blobs'),
    /OCI object unavailable/,
  );
  await assert.rejects(
    () => registry.descriptor({ digest: reference, size: 2 }),
    /Referenced OCI blob is unavailable/,
  );
});

function releaseReadbackFixture(withWorkflowTemplate, publisherRun = publication.run) {
  const { release } = fixture();
  release.id = `fixture-${randomUUID()}`;
  if (withWorkflowTemplate) release.inputs.workflowTemplate = structuredClone(input);
  const responses = {};
  const get = (url, json) => {
    responses[`GET ${url}`] = { json };
  };
  const binary = (url, bytes, headers) => {
    responses[`GET ${url}`] = { bytes: bytes.toString('base64'), headers };
  };
  const oci = (repository, kind, value) => {
    const bytes = Buffer.from(JSON.stringify(value));
    const identity = digest(bytes);
    const endpoint = `https://ghcr.io/v2/${repository}/${kind}/${identity}`;
    const headers = {
      'Content-Length': String(bytes.length),
      'Docker-Content-Digest': identity,
    };
    get(`https://ghcr.io/token?service=ghcr.io&scope=repository:${repository}:pull`, {
      token: 'fixture-pull-grant',
    });
    binary(endpoint, bytes, headers);
    responses[`HEAD ${endpoint}`] = { headers };
    return { digest: identity, size: bytes.length };
  };
  const chart = (repository) => {
    const config = oci(repository, 'blobs', { repository });
    const archive = oci(repository, 'blobs', {
      chart: repository,
      withWorkflowTemplate,
    });
    const manifest = oci(repository, 'manifests', { config, layers: [archive] });
    return {
      reference: `ghcr.io/${repository}@${manifest.digest}`,
      archive: archive.digest,
    };
  };
  const reports = {};
  const mutations = {};
  for (const [role, selected] of Object.entries({
    package: release.package,
    ...release.images,
  })) {
    const { repository, revision } = selected.source;
    const api = `https://api.github.com/repos/${repository}/`;
    const run = publisherRun;
    const { attempt } = selected.publication;
    const isPackage = role === 'package';
    const qualification = '{"outcome":"passed"}\r\n';
    const contents = { 'qualification.json': qualification };
    const metadata = {};
    if (isPackage) {
      const target = `${repository}/fleetiq-`;
      const envelope = chart(`${target}release`);
      selected.reference = envelope.reference;
      const [repositoryPath, manifestDigest] = envelope.reference
        .slice('ghcr.io/'.length)
        .split('@');
      const endpoint = `GET https://ghcr.io/v2/${repositoryPath}/manifests/${manifestDigest}`;
      const original = responses[endpoint];
      const altered = Buffer.concat([
        Buffer.from(original.bytes, 'base64'),
        Buffer.from(' '),
      ]);
      mutations.manifest = [
        endpoint,
        { ...original, bytes: altered.toString('base64') },
      ];
      metadata.archive = envelope.archive;
      contents['package-bom.json'] = `${JSON.stringify({
        format: 'fleetiq-release-package.v1',
        source: selected.source,
        version: packageVersion(revision, run, attempt),
        toolchain: hash,
        qualification: digest(qualification),
        charts: { runtime: chart(`${target}runtime`), data: chart(`${target}data`) },
      })}\n`;
      metadata.bom = digest(contents['package-bom.json']);
    } else {
      const config = oci(repository, 'blobs', {
        config: {
          Labels: {
            'org.opencontainers.image.source': `https://github.com/${repository}`,
            'org.opencontainers.image.revision': revision,
          },
        },
      });
      const manifest = oci(repository, 'manifests', { config, layers: [] });
      const index = oci(repository, 'manifests', {
        manifests: [{ ...manifest, platform: { os: 'linux', architecture: 'amd64' } }],
      });
      selected.reference = `ghcr.io/${repository}@${index.digest}`;
      if (role === 'backend') {
        contents['migrations.json'] = `${JSON.stringify({
          format: 'fleetiq-migrations.v1',
          checksum_algorithm: 'sha384',
          migrations: release.migrations,
        })}\r\n`;
        metadata.inventory = {
          digest: digest(contents['migrations.json']),
          count: release.migrations.length,
        };
      }
    }
    contents['publication.json'] = `${JSON.stringify({
      format: isPackage
        ? 'fleetiq-package-publication.v1'
        : 'fleetiq-image-publication.v1',
      outcome: 'published',
      image: selected.reference,
      source: { revision, dirty: false },
      authorization: {
        repository,
        revision,
        run,
        attempt,
        actor: 'reviewer',
        triggeringActor: 'reviewer',
      },
      qualification: digest(qualification),
      ...metadata,
    })}\n`;
    const entries = Object.entries(contents).map(([name, value]) => [
      role === 'ux' ? `${run}-${attempt}/${name}` : name,
      value,
    ]);
    const archive = zip(entries);
    selected.publication = {
      run,
      attempt,
      recordDigest: digest(contents['publication.json']),
      artifactDigest: digest(archive),
    };
    const prefix = {
      package: 'release-package-reports',
      backend: 'backend-publication',
      ux: 'ux-image-reports',
    }[role];
    get(`${api}actions/runs/${run}/attempts/${attempt}`, {
      id: run,
      run_attempt: attempt,
      repository: { full_name: repository },
      path:
        '.github/workflows/' +
        (isPackage ? 'publish-release.yml' : 'publish-image.yml'),
      event: 'workflow_dispatch',
      head_branch: 'main',
      head_sha: revision,
      status: 'completed',
      conclusion: 'success',
      actor: { login: 'reviewer' },
      triggering_actor: { login: 'reviewer' },
    });
    get(`${api}actions/runs/${run}/artifacts?per_page=100`, {
      total_count: 1,
      artifacts: [
        {
          id: run,
          name: `${prefix}-${run}-${attempt}`,
          expired: false,
          digest: digest(archive),
          size_in_bytes: archive.length,
        },
      ],
    });
    const grant = `https://evidence.actions.githubusercontent.com/${role}/${run}`;
    responses[`GET ${api}actions/artifacts/${run}/zip`] = {
      status: 302,
      headers: { location: grant },
    };
    binary(grant, archive);
    const pull = {
      number: 9,
      merged_at: '2026-10-19T00:00:00Z',
      merge_commit_sha: revision,
      base: { ref: 'main' },
      head: { repo: { full_name: repository } },
    };
    const pulls = `${api}commits/${revision}/pulls?per_page=100`;
    get(pulls, [pull]);
    get(`${api}pulls/9`, { ...pull, merged: true, merged_by: { login: 'reviewer' } });
    get(`${api}collaborators/reviewer/permission`, {
      user: { login: 'reviewer' },
      permission: 'admin',
    });
    reports[role] = contents;
    if (role === 'backend') {
      mutations.archive = [
        `GET ${grant}`,
        { bytes: Buffer.from('altered archive').toString('base64') },
      ];
      mutations.source = [`GET ${pulls}`, { json: [] }];
    }
  }
  return { release, responses, reports, mutations };
}

for (const [shape, withWorkflowTemplate] of [
  ['without a workflow template', false],
  ['with a synthetic workflow template', true],
]) {
  test(`artifact readback retains evidence ${shape}`, async (context) => {
    const { release, responses, reports, mutations } =
      releaseReadbackFixture(withWorkflowTemplate);
    const bytes = `${JSON.stringify(release)}\r\n`;
    const releaseDigest = digest(bytes);
    const directory = join(
      prepareReadbackOutput('release-evidence'),
      releaseDigest.slice(7),
    );
    mkdirSync(directory);
    context.after(() => {
      assert(lstatSync(directory).isDirectory(), 'Expected the owned digest directory');
      for (const name of readdirSync(directory))
        rmSync(readbackRun(directory, name), { recursive: true });
      rmdirSync(directory);
    });
    const tmp = mkdtempSync(join(tmpdir(), 'fleetiq-release-readback-'));
    context.after(() => rmSync(tmp, { recursive: true }));
    const file = join(tmp, 'release.json');
    writeFileSync(file, bytes, { flag: 'wx' });
    const command = ['verify-artifacts', file];
    const accepted = runReleaseReadback(command, responses);
    const receiptFile = 'artifact-verification.json';
    const path = readbackReceipt(accepted, directory, receiptFile);
    const run = dirname(path);
    assert(lstatSync(path).isFile(), 'Expected a plain artifact receipt');
    assert.deepEqual(JSON.parse(readFileSync(path)), {
      format: 'fleetiq-release-artifacts.v1',
      release: releaseDigest,
      outcome: 'verified',
      liveAdmission: 'not-performed',
      activation: 'not-performed',
    });
    for (const [role, contents] of Object.entries(reports)) {
      assert.deepEqual(
        readdirSync(join(run, role)).sort(),
        Object.keys(contents).sort(),
      );
      for (const [name, value] of Object.entries(contents))
        assert.deepEqual(readFileSync(join(run, role, name)), Buffer.from(value));
    }

    for (const [name, role, message] of [
      ['archive', 'backend', /Publication archive digest mismatch/u],
      ['manifest', 'package', /OCI content digest mismatch/u],
      ['source', 'backend', /Producer source lacks a merged repository review/u],
    ]) {
      const [url, reply] = mutations[name];
      const changed = { ...responses, [url]: reply };
      assertReleaseReadbackRefused(command, changed);
      const selected = role === 'package' ? release.package : release.images[role];
      const fetchMock = context.mock.method(globalThis, 'fetch', fixtureFetch(changed));
      try {
        await assert.rejects(
          verifyPublication(role, selected, { token: fixtureToken }),
          message,
        );
      } finally {
        fetchMock.mock.restore();
      }
    }
    const successfulRuns = readdirSync(directory)
      .map((name) => readbackRun(directory, name))
      .filter((run) => existsSync(join(run, receiptFile)));
    assert.deepEqual(successfulRuns, [run]);
  });
}

test('verify-artifacts keeps the release selected on disk after discovery tags move', (context) => {
  const x = releaseReadbackFixture(false);
  const y = releaseReadbackFixture(true, publication.run + 1);
  const tmp = mkdtempSync(join(tmpdir(), 'fleetiq-moved-tag-'));
  context.after(() => rmSync(tmp, { recursive: true }));
  const trace = join(tmp, 'manifest-requests');
  const select = ({ release }) => {
    const bytes = JSON.stringify(release);
    const file = join(tmp, release.id);
    writeFileSync(file, bytes, { flag: 'wx' });
    const output = join(
      prepareReadbackOutput('release-evidence'),
      digest(bytes).slice(7),
    );
    mkdirSync(output);
    context.after(() => rmSync(output, { recursive: true }));
    return { command: ['verify-artifacts', file], output };
  };
  const manifest = (ref) => {
    const [repository, digest] = ref.replace('ghcr.io/', '').split('@');
    return `https://ghcr.io/v2/${repository}/manifests/${digest}`;
  };
  const inventory = (publication) =>
    JSON.parse(publication.reports.package['package-bom.json']);
  const xInventory = inventory(x);
  const yInventory = inventory(y);
  // Both publisher runs and all immutable OCI objects remain available after the tag moves.
  const registry = { ...x.responses, ...y.responses };
  for (const [before, after] of [
    [x.release.package.reference, y.release.package.reference],
    [xInventory.charts.runtime.reference, yInventory.charts.runtime.reference],
  ]) {
    assert.notEqual(before, after);
    const endpoint = manifest(before);
    const tag = endpoint.slice(0, endpoint.lastIndexOf('/') + 1) + xInventory.version;
    registry[`GET ${tag}`] = registry[`GET ${manifest(after)}`];
  }
  const first = select(x);
  const second = select(y);
  const options = { manifestTrace: trace };
  const receipt = 'artifact-verification.json';
  function verify(selected, publication) {
    const stdout = runReleaseReadback(selected.command, registry, options);
    const run = dirname(readbackReceipt(stdout, selected.output, receipt));
    assert.deepEqual(
      readFileSync(join(run, 'package/package-bom.json')),
      Buffer.from(publication.reports.package['package-bom.json']),
    );
    return run;
  }
  const firstRun = verify(first, x);
  const successfulReads = readFileSync(trace, 'utf8').trim().split('\n');
  assert(successfulReads.includes(manifest(x.release.package.reference)));
  assert(successfulReads.includes(manifest(xInventory.charts.runtime.reference)));
  assert(
    successfulReads.every((url) => /\/manifests\/sha256:[a-f0-9]{64}$/u.test(url)),
  );
  const missing = manifest(xInventory.charts.runtime.reference);
  registry[`GET ${missing}`] = { status: 404 };
  writeFileSync(trace, '');
  assertReleaseReadbackRefused(first.command, registry, options);
  const requested = readFileSync(trace, 'utf8').trim().split('\n');
  assert.deepEqual(requested, [manifest(x.release.package.reference), missing]);
  assert.deepEqual(
    readdirSync(first.output).filter((run) =>
      existsSync(join(first.output, run, receipt)),
    ),
    [basename(firstRun)],
  );
  verify(second, y);
});
