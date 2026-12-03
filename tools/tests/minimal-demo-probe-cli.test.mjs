import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { rootCertificates } from 'node:tls';

function invoke(
  t,
  { version, failCleanup = false, failSource = false, neutral = false, clock },
) {
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-probe-cli-test-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const request = join(directory, 'request');
  const kubeconfig = join(directory, 'kubeconfig');
  const calls = join(directory, 'calls');
  const witnessConfig = join(directory, 'witness-kubeconfig');
  const handoffPath = join(directory, 'handoff');
  const patch = join(directory, 'cleanup-test.mjs');
  const probeImage = `registry.invalid/probe@sha256:${'a'.repeat(64)}`;
  const role = (name, index) => [
    name,
    {
      name: `network-probe-${name}`,
      podUid: `00000000-0000-0000-0000-00000000000${index}`,
      probeImage,
      imageId: `sha256:${'b'.repeat(64)}`,
    },
  ];
  const ingestion = {
    selection: {
      consumer: 'fleetiq',
      simulatorAttempt: 'demo-launch-0123456789abcdef01234567',
      issuerAddress: '172.18.0.9',
    },
    target: {
      name: 'fleetiq-local',
      workerUid: '00000000-0000-0000-0000-000000000000',
      namespaceUids: Object.fromEntries(
        ['apps', 'data', 'foreign', 'support', 'system'].map((name) => [
          name,
          '00000000-0000-0000-0000-000000000000',
        ]),
      ),
    },
    candidate: `sha256:${'c'.repeat(64)}`,
    phase: 'ingestion',
    probes: Object.fromEntries(
      ['simulator', 'other', 'foreign', 'foreign-listener'].map(role),
    ),
  };
  const neutralBaseline = {
    phase: 'gateway-neutral',
    stage: 'baseline',
    target: {
      name: ingestion.target.name,
      clusterUid: ingestion.target.workerUid,
      appsUid: ingestion.target.workerUid,
      workerUid: ingestion.target.workerUid,
    },
    selection: {
      consumer: 'fleetiq',
      gatewayCertificateName: 'neutral-tls',
      publicPort: 18463,
    },
    provider: {
      revision: 'd'.repeat(40),
      cilium: '1.20.3',
      handoffDigest: ingestion.candidate,
    },
    caCertificate: rootCertificates[0],
    probeImage,
    probes: Object.fromEntries(
      ['neutral-client', 'neutral-peer', 'neutral-backend'].map(role),
    ),
  };
  function writeRequest(data) {
    writeFileSync(request, JSON.stringify(data), { mode: 0o600 });
  }
  if (clock) {
    writeRequest({
      phase: 'clock-neutral',
      target: {
        name: ingestion.target.name,
        workerUid: ingestion.target.workerUid,
      },
      probe: {
        probeImage,
        imageId: ingestion.candidate,
        podUid: ingestion.target.workerUid,
      },
    });
    writeFileSync(witnessConfig, '{}', { mode: 0o600 });
    writeFileSync(
      handoffPath,
      JSON.stringify({
        outcome: 'qualified',
        profile: 'kind-recovery-qualification',
        providerRevision: 'd'.repeat(40),
        context: 'kind-fleetiq-local',
        consumer: 'fleetiq',
        target: {
          registration: 'deploy/fleetiq',
          clusterName: ingestion.target.name,
          kubeSystemUid: ingestion.target.workerUid,
        },
      }),
      { mode: 0o600 },
    );
  } else {
    writeRequest(neutral ? neutralBaseline : ingestion);
  }
  writeFileSync(kubeconfig, '{}', { mode: 0o600 });
  const kubectl = join(directory, 'kubectl');
  writeFileSync(
    kubectl,
    `#!${process.execPath}
const { appendFileSync } = require('node:fs');
const args = process.argv.slice(2);
appendFileSync(${JSON.stringify(calls)}, JSON.stringify(args) + '\\n');
if (args[0] === 'version') {
  console.log(JSON.stringify({ clientVersion: { gitVersion: ${JSON.stringify(version)} } }));
} else if (${Boolean(clock)}) {
  const settings = ${JSON.stringify(clock ?? {})};
  const witness = args[1] === ${JSON.stringify(witnessConfig)};
  if (args.includes('config')) {
    console.log(JSON.stringify([{
      server: 'https://127.0.0.1:6443',
      'certificate-authority-data': 'Y2E=',
      ...(witness ? settings.witnessTransport : {}),
    }]));
  } else if (args.includes('whoami')) {
    const username = witness ? settings.witnessUsername : settings.statusUsername;
    console.log(JSON.stringify({ status: { userInfo: {
      username,
      groups: ['system:authenticated'],
      extra: { private: ['private authentication diagnostic'] },
    } } }));
  } else {
    console.log('{}');
  }
} else if (${neutral}) {
  const identity = ${JSON.stringify(ingestion.target.workerUid)};
  const labels = {
    'k8s-infrastructure.io/consumer': 'fleetiq',
    'k8s-infrastructure.io/role': 'worker',
    'pod-security.kubernetes.io/enforce': 'baseline',
    'pod-security.kubernetes.io/enforce-version': 'v1.35',
  };
  const kind = args[args.indexOf('get') + 1];
  const name = args[args.indexOf('get') + 2];
  const metadata = { name, uid: identity, labels };
  if (kind === 'namespace' && ['fleetiq-apps', 'kube-system'].includes(name)) {
    labels['kubernetes.io/metadata.name'] = name;
    console.log(JSON.stringify({ metadata, status: { phase: 'Active' } }));
  } else if (kind === 'node') {
    const status = {
      addresses: [{ type: 'InternalIP', address: '172.18.0.4' }],
      conditions: [{ type: 'Ready', status: 'True' }],
    };
    console.log(JSON.stringify({ metadata, status }));
  } else if (kind === 'endpointslices.discovery.k8s.io') {
    console.log('{"items":[]}');
  } else if (!args.includes('--ignore-not-found')) {
    console.log('{}');
  }
} else {
  console.log('{}');
}
`,
  );
  chmodSync(kubectl, 0o700);
  writeFileSync(
    patch,
    `
import fs from 'node:fs';
import { syncBuiltinESMExports } from 'node:module';
if (${failCleanup}) {
  const remove = fs.rmSync;
  fs.rmSync = (path, options) => {
    remove(path, options);
    if (String(path).includes('fleetiq-minimal-network-kube-'))
      throw new Error('private deletion diagnostic');
  };
}
if (${failSource}) {
  const read = fs.readFileSync;
  let previousRead = false;
  fs.readFileSync = (path, options) => {
    const bytes = read(path, options);
    if (path === ${JSON.stringify(resolve('package.json'))}) {
      if (previousRead) return Buffer.concat([bytes, Buffer.from('source changed')]);
      previousRead = true;
    }
    return bytes;
  };
}
syncBuiltinESMExports();
`,
  );
  function run(injectFailure) {
    return spawnSync(
      process.execPath,
      [
        ...(injectFailure && (failCleanup || failSource) ? ['--import', patch] : []),
        'tools/manifests/minimal-demo-probe-cli.mjs',
        '--execute',
        '--confirm-target',
        'fleetiq-local',
        '--request',
        request,
        '--kubeconfig',
        kubeconfig,
        ...(clock
          ? [
              '--registered-handoff',
              handoffPath,
              '--clock-witness-kubeconfig',
              witnessConfig,
            ]
          : []),
      ],
      {
        env: { ...process.env, PATH: `${directory}:${process.env.PATH}` },
        encoding: 'utf8',
        timeout: 10000,
      },
    );
  }
  if (neutral) {
    const baseline = JSON.parse(run(false).stdout);
    assert.match(baseline.binding, /^sha256:[a-f0-9]{64}$/u);
    writeRequest({
      ...neutralBaseline,
      stage: 'cleanup',
      previous: {
        binding: baseline.binding,
        format: baseline.format,
        stage: 'rollback',
        outcome: 'passed',
        comparisonPassed: true,
        fixtureIncarnation: ingestion.candidate,
        history: [
          'baseline',
          'interrupted',
          'recovery',
          'baseline',
          'candidate',
          'rollback',
        ],
      },
    });
  }
  return {
    ...run(true),
    calls: (() => {
      try {
        return readFileSync(calls, 'utf8').trim().split('\n').map(JSON.parse);
      } catch {
        return [];
      }
    })(),
  };
}

test('the CLI rejects an unpinned kubectl client before any configured command', (t) => {
  const result = invoke(t, { version: 'v1.35.1' });
  assert.equal(result.status, 1);
  assert.deepEqual(
    result.calls,
    [['version', '--client', '-o', 'json']],
    result.stderr,
  );
  assert.match(result.stderr, /pinned Kubernetes client/);
});

test('a kubectl cache cleanup failure is recorded and keeps diagnostics private', (t) => {
  const result = invoke(t, { version: 'v1.35.0', failCleanup: true });
  assert.equal(result.status, 1);
  const receipt = JSON.parse(result.stdout);
  assert.equal(receipt.kubectlVersion, 'v1.35.0');
  assert.equal(receipt.outcome, 'failed');
  assert.deepEqual(receipt.checks.at(-1), {
    name: 'private-cache-cleanup',
    outcome: 'failed',
  });
  assert.match(receipt.reason, /cache cleanup failed/);
  assert.doesNotMatch(result.stdout + result.stderr, /private deletion diagnostic/);
});

test('neutral API cleanup cannot advance handoff after final source or cache verification fails', (t) => {
  const passed = invoke(t, { version: 'v1.35.0', neutral: true });
  assert.equal(passed.status, 0, passed.stdout + passed.stderr);
  assert.equal(JSON.parse(passed.stdout).handoff, 'pending-listener-retirement');
  for (const [failure, reason] of [
    [{ failSource: true }, /source identity changed/],
    [{ failCleanup: true }, /cache cleanup failed/],
  ]) {
    const result = invoke(t, { version: 'v1.35.0', neutral: true, ...failure });
    const receipt = JSON.parse(result.stdout);
    assert.equal(result.status, 1, result.stdout + result.stderr);
    assert.equal(receipt.outcome, 'failed');
    assert.match(receipt.reason, reason);
    assert.equal(receipt.handoff, 'blocked');
  }
});

const statusUsername =
  'system:serviceaccount:fleetiq-apps:network-probe-neutral-status';
const witnessUsername = 'system:serviceaccount:kube-system:private-witness-username';

test('clock CLI refuses status credentials for a different consumer and duplicate witness credentials', (t) => {
  for (const [clock, expectedConfigs] of [
    [
      {
        statusUsername: statusUsername.replace('fleetiq-apps', 'foreign-apps'),
        witnessUsername,
      },
      ['/kubeconfig'],
    ],
    [
      { statusUsername, witnessUsername: statusUsername },
      ['/kubeconfig', '/witness-kubeconfig'],
    ],
  ]) {
    const { status, stdout, stderr, calls } = invoke(t, { version: 'v1.35.0', clock });
    assert.equal(status, 1, stdout + stderr);
    assert.deepEqual(JSON.parse(stdout).projection, {
      state: 'unresolved',
      reason: 'probe-unavailable',
    });
    const reviews = calls.filter((args) => args.includes('whoami'));
    assert.equal(reviews.length, expectedConfigs.length);
    for (const [index, args] of reviews.entries()) {
      assert.equal(args[0], '--kubeconfig');
      assert.ok(args[1].endsWith(expectedConfigs[index]));
      assert.deepEqual(args.slice(2, 4), ['--context', 'kind-fleetiq-local']);
      assert.match(args[6], /^--request-timeout=[1-9][0-9]*ms$/u);
      assert.deepEqual(args.slice(7), ['auth', 'whoami', '-o', 'json']);
    }
    assert.ok(calls.every((args) => !args.includes('get')));
    assert.ok(!stdout.includes(clock.statusUsername));
    assert.doesNotMatch(stdout + stderr, /private authentication diagnostic/u);
  }
});

test('clock CLI refuses mismatched API endpoints and CAs before submitting identity reviews', (t) => {
  for (const witnessTransport of [
    { server: 'https://127.0.0.1:6444' },
    { 'certificate-authority-data': 'Y2Iy' },
  ]) {
    const clock = { statusUsername, witnessUsername, witnessTransport };
    const { status, stdout, stderr, calls } = invoke(t, { version: 'v1.35.0', clock });
    assert.equal(status, 1, stdout + stderr);
    assert.deepEqual(JSON.parse(stdout).projection, {
      state: 'unresolved',
      reason: 'probe-unavailable',
    });
    assert.equal(calls.length, 3);
    assert.ok(calls.slice(1).every((args) => args.includes('config')));
    assert.ok(
      !stdout.includes(
        witnessTransport.server ?? witnessTransport['certificate-authority-data'],
      ),
    );
  }
});
