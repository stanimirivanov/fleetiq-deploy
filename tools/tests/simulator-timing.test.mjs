import assert from 'node:assert/strict';
import { test } from 'node:test';
import { withExclusiveLiveClaims } from '../simulator-timing.mjs';
import {
  completeTiming,
  establishedSocket,
  timingScenario,
  verifyTiming,
} from '../simulator-timing-evidence.mjs';

const base = {
  deviceId: 'fixture',
  target: { transport: 'tcp', host: 'tcp-ingestion', port: 55027 },
  record: {
    timestampMs: '1800000000000',
    latitudeE7: 427000000,
    longitudeE7: 233000000,
  },
};
function samples(mode) {
  const end = mode === 'idle' ? 40000 : 320000;
  return Array.from({ length: end / 1000 + 1 }, (_, i) => ({
    atMs: i * 1000,
    socket:
      mode === 'idle'
        ? i < 16
          ? 'first'
          : i < 21
            ? null
            : i < 36
              ? 'second'
              : null
        : i < 301
          ? 'first'
          : 'second',
  }));
}
test('timing scenarios freeze real source captures without heartbeat or accelerated clocks', () => {
  for (const [mode, count, interval] of [
    ['idle', 3, 20000],
    ['lifetime', 33, 10000],
  ]) {
    const fixture = timingScenario(base, mode);
    assert.equal(fixture.config.playback.timingProfile, 'real-time');
    assert.equal(fixture.config.playback.intervalMs, interval);
    assert.equal(fixture.config.playback.sendIntervalMs, 1000);
    assert.deepEqual(fixture.config.playback.on, []);
    assert.equal(fixture.timestamps.length, count);
    assert.equal(
      BigInt(fixture.timestamps.at(-1)) - BigInt(fixture.timestamps[0]),
      BigInt((count - 1) * interval),
    );
    assert(fixture.config.retry.totalDeadlineMs > (count - 1) * interval);
  }
  assert.throws(() => timingScenario(base, 'shortened'));
});
test('real timing acceptance rejects short runs, early reconnects, missing observations and missing ACKs', () => {
  for (const mode of ['idle', 'lifetime']) {
    const evidence = {
      samples: samples(mode),
      elapsedMs: mode === 'idle' ? 40500 : 320500,
      acknowledged: mode === 'idle' ? 3 : 33,
    };
    assert.equal(verifyTiming(mode, evidence).connections, 2);
    assert.throws(() => verifyTiming(mode, { ...evidence, elapsedMs: 14000 }));
    assert.throws(() =>
      verifyTiming(mode, { ...evidence, acknowledged: evidence.acknowledged - 1 }),
    );
    assert.throws(() =>
      verifyTiming(mode, {
        ...evidence,
        samples: evidence.samples.filter((_, i) => i % 10 === 0),
      }),
    );
    assert.throws(() =>
      verifyTiming(mode, {
        ...evidence,
        samples: evidence.samples.map((s) => ({ ...s, socket: 'first' })),
      }),
    );
    const premature = structuredClone(evidence);
    premature.samples[10].socket = 'early';
    assert.throws(() => verifyTiming(mode, premature));
  }
});
test('lifetime evidence tolerates a bounded observation gap only when the original socket returns', () => {
  const evidence = {
    samples: samples('lifetime'),
    elapsedMs: 320500,
    acknowledged: 33,
  };
  evidence.samples[95].socket = null;
  assert.equal(verifyTiming('lifetime', evidence).connections, 2);

  const unobserved = structuredClone(evidence);
  for (const sample of unobserved.samples.slice(96, 100)) sample.socket = null;
  assert.throws(
    () => verifyTiming('lifetime', unobserved),
    /Original socket observation gap/u,
  );

  const early = structuredClone(evidence);
  for (const sample of early.samples.slice(96)) sample.socket = 'second';
  assert.throws(() => verifyTiming('lifetime', early), /lifetime-boundary/u);

  const late = structuredClone(evidence);
  for (const sample of late.samples.slice(301, 312)) sample.socket = 'first';
  assert.throws(() => verifyTiming('lifetime', late), /retirement=312000/u);

  const churn = structuredClone(evidence);
  churn.samples[95].socket = 'second';
  assert.throws(
    () => verifyTiming('lifetime', churn),
    /Different socket observed before retirement/u,
  );
});
test('socket admission extracts only one established connection to the exact ingestion port', () => {
  const line = (state, inode, port = 'D6F3') =>
    `0: 0100007F:1234 0200007F:${port} ${state} 0:0 00:0 0 1000 0 ${inode}`;
  assert.equal(establishedSocket(line('01', '123')), '0100007F:1234/123');
  assert.equal(establishedSocket(line('08', '123')), null);
  assert.equal(establishedSocket(line('01', '123', '0050')), null);
  assert.throws(() => establishedSocket(`${line('01', '123')}\n${line('01', '456')}`));
});
test('timing evidence cannot pass before installed history and owned lifecycle cleanup', () => {
  const evidence = {
    idle: { elapsedMs: 40500, connections: 2 },
    lifetime: { elapsedMs: 320500, connections: 2 },
    history: true,
  };
  const base = {
    checks: ['owned-reset', 'unrelated-resources-retained', 'retained-restart'],
  };
  assert.equal(completeTiming(base, evidence).length, 2);
  assert.throws(() => completeTiming({ checks: [] }, evidence));
  assert.throws(() => completeTiming(base, { ...evidence, history: false }));
  assert.throws(() => completeTiming(base, { ...evidence, lifetime: undefined }));
});

test('real timing excludes the competing claim and restores replay even on producer failure', async () => {
  for (const fail of [false, true]) {
    let running = true;
    const compose = ([command, ...args]) => {
      assert.equal(args.at(-1), 'replay-worker');
      if (command === 'ps') return `worker ${running ? 'running' : 'exited'}`;
      assert.equal(command, running ? 'stop' : 'start');
      running = !running;
    };
    const result = withExclusiveLiveClaims(compose, async () => {
      assert.equal(running, false, 'recovery may claim a just-acknowledged turn');
      if (fail) throw Error('producer failed');
      return 'observed';
    });
    if (fail) await assert.rejects(result, /producer failed/u);
    else assert.equal(await result, 'observed');
    assert.equal(running, true);
  }
});

test('refuses missing, competing or replaced replay workers and a failed restart', async () => {
  for (const initial of ['', 'worker exited', 'a running\nb running']) {
    await assert.rejects(
      withExclusiveLiveClaims(([command]) => {
        assert.equal(command, 'ps');
        return initial;
      }, assert.fail),
      /one running replay worker/u,
    );
  }
  for (const replaced of [true, false]) {
    let state = 'worker running';
    let starts = 0;
    const compose = ([command]) => {
      if (command === 'ps') return state;
      if (command === 'stop') state = 'worker exited';
      if (command === 'start') starts++;
    };
    await assert.rejects(
      withExclusiveLiveClaims(compose, async () => {
        if (replaced) state = 'other exited';
      }),
      /Replay worker/u,
    );
    assert.equal(starts, replaced ? 0 : 1);
  }
});

test('the PR 215 retirement at 112 seconds still fails with all 33 ACKs', () => {
  const trace = samples('lifetime');
  for (const sample of trace) {
    if (sample.atMs >= 112000) sample.socket = sample.atMs < 122000 ? null : 'second';
  }
  trace[111].atMs = 110941;
  trace[112].atMs = 112049;
  trace[122].atMs = 121976;
  assert.throws(
    () =>
      verifyTiming('lifetime', {
        samples: trace,
        elapsedMs: 320500,
        acknowledged: 33,
      }),
    /prior=110941 retirement=112049 replacement=121976/u,
  );
});
