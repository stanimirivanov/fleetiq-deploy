import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { manifestTools } from '../manifests/toolchain.mjs';
import { CommandFailure } from '../process.mjs';

const { conftest } = manifestTools();
const semantic = {
  databaseOid: 17253,
  source: '1'.repeat(64),
  expectation: '2'.repeat(64),
  tenantActive: true,
  policyVersion: 1,
  eventTimeBasis: 'device_recorded',
  knownAtMs: 10_000,
  semanticStatus: 'pending',
  semanticReason: null,
  semanticGeneration: 1,
  semanticLeaseUntilMs: 42_000,
  bindingRevision: '1',
  selected: true,
  latestBindingRevision: '1',
  latestBindingRecordedAtMs: 9000,
  historyCount: 0,
  attributed: false,
  changeFingerprint: null,
  projectionPending: false,
  currentMatches: false,
  currentPresent: false,
  projectionGeneration: null,
  projectionRevision: null,
  projectionProcessedCount: null,
  sampledAtMs: 12_500,
};
const history = {
  ...semantic,
  semanticStatus: 'completed',
  semanticGeneration: 2,
  semanticLeaseUntilMs: 72_500,
  latestBindingRevision: '2',
  latestBindingRecordedAtMs: 15_000,
  historyCount: 1,
  attributed: true,
  changeFingerprint: '3'.repeat(64),
  projectionPending: true,
  projectionGeneration: '1',
  projectionRevision: '0',
  projectionProcessedCount: '0',
  sampledAtMs: 43_000,
};
const missing = {
  ...semantic,
  source: '4'.repeat(64),
  expectation: '5'.repeat(64),
  semanticStatus: 'unresolved',
  semanticReason: 'no_binding',
  bindingRevision: null,
  selected: false,
  latestBindingRevision: null,
  latestBindingRecordedAtMs: null,
};
const ambiguous = {
  ...missing,
  source: '6'.repeat(64),
  expectation: '7'.repeat(64),
  semanticReason: 'ambiguous',
  latestBindingRevision: '1',
  latestBindingRecordedAtMs: 9500,
};

const samples = {
  'semantic-selected': semantic,
  'semantic-stopped': { ...semantic, sampledAtMs: 13_000 },
  'history-completed': history,
  'projection-stopped': { ...history, sampledAtMs: 46_000 },
  projected: {
    ...history,
    projectionPending: false,
    currentMatches: true,
    currentPresent: true,
    projectionRevision: '1',
    projectionProcessedCount: '1',
    sampledAtMs: 47_000,
  },
  'no-binding-before': missing,
  'no-binding-after': {
    ...missing,
    latestBindingRevision: '1',
    latestBindingRecordedAtMs: 16_000,
    sampledAtMs: 48_000,
    currentPresent: true,
  },
  'newly-bound-projected': {
    ...missing,
    source: '9'.repeat(64),
    semanticStatus: 'completed',
    semanticReason: null,
    knownAtMs: 17_000,
    semanticLeaseUntilMs: 47_000,
    bindingRevision: '1',
    selected: true,
    latestBindingRevision: '1',
    latestBindingRecordedAtMs: 16_000,
    historyCount: 1,
    attributed: true,
    changeFingerprint: 'a'.repeat(64),
    currentMatches: true,
    currentPresent: true,
    projectionGeneration: '1',
    projectionRevision: '1',
    projectionProcessedCount: '1',
    sampledAtMs: 47_500,
  },
  'ambiguous-before': ambiguous,
  'ambiguous-after': { ...ambiguous, sampledAtMs: 48_000 },
};

function verifier(t) {
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-semantic-policy-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  return (receipts) => {
    const paths = Object.entries(receipts).map(([phase, sample]) => {
      const path = join(directory, `${phase}.json`);
      writeFileSync(path, JSON.stringify(sample));
      return path;
    });
    return JSON.parse(
      conftest(
        [
          'test',
          '--config-file',
          'harness/manifests/conftest.toml',
          '--policy',
          'harness/manifests/minimal-demo-semantics.rego',
          '--namespace',
          'fleetiq.minimal_demo.semantics',
          '--strict',
          '--combine',
          '--output',
          'json',
          ...paths,
        ],
        { timeout: 5_000 },
      ),
    );
  };
}

const rejected = (error) => error instanceof CommandFailure && error.exitCode === 1;

test('semantic qualification requires durable selected lineage, separate projection and retained negatives', (t) => {
  const verify = verifier(t);
  const result = verify(samples);
  assert.equal(result.length, 1);
  assert.equal(result[0].successes, 6);
  const incomplete = structuredClone(samples);
  delete incomplete['projection-stopped'];
  assert.throws(() => verify(incomplete), rejected);
  for (const [phase, update, reason] of [
    ['semantic-stopped', { knownAtMs: 12_001 }, 'cutoff changed during interruption'],
    [
      'semantic-stopped',
      { semanticGeneration: 2 },
      'claim changed during interruption',
    ],
    ['history-completed', { semanticLeaseUntilMs: 71_999 }, 'claim started too early'],
    ['history-completed', { bindingRevision: '2' }, 'retry selected a later binding'],
    [
      'history-completed',
      { latestBindingRevision: '1' },
      'no later correction was recorded',
    ],
    ['history-completed', { attributed: false }, 'no exact attributed history'],
    [
      'projection-stopped',
      { projectionPending: false },
      'pending projection disappeared',
    ],
    ['projected', { changeFingerprint: '8'.repeat(64) }, 'current lineage changed'],
    [
      'projected',
      { currentMatches: false },
      'target points to a different history fact',
    ],
    ['projected', { projectionRevision: '0' }, 'checkpoint did not advance'],
    ['no-binding-after', { latestBindingRevision: null }, 'no correction was recorded'],
    ['no-binding-after', { historyCount: 1 }, 'missing binding falsely interpreted'],
    [
      'newly-bound-projected',
      { expectation: 'b'.repeat(64) },
      'positive control uses another binding',
    ],
    [
      'newly-bound-projected',
      { sampledAtMs: 48_001 },
      'control did not precede retained negative',
    ],
    [
      'newly-bound-projected',
      { currentMatches: false },
      'positive control did not reach current',
    ],
    ['ambiguous-after', { currentMatches: true }, 'ambiguous source was materialized'],
    ['ambiguous-after', { semanticReason: 'no_binding' }, 'ambiguity was relabelled'],
    ['projected', { databaseOid: 17000 }, 'target changed'],
  ]) {
    const changed = structuredClone(samples);
    Object.assign(changed[phase], update);
    assert.throws(() => verify(changed), rejected, reason);
  }
});
