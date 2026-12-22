import assert from 'node:assert/strict';
import { test } from 'node:test';
import { download } from '../manifests/download.mjs';
import { sha256 } from '../manifests/toolchain.mjs';

const url = 'https://get.helm.sh/tool.tar.gz';
const bytes = Buffer.from('reviewed archive');
const checksum = sha256(bytes);

test('retries the runner’s dual-stack timeout with exponential backoff and one deadline', async (t) => {
  const delays = [];
  const signals = [];
  t.mock.method(globalThis, 'fetch', async (input, { signal }) => {
    assert.equal(input, url);
    signals.push(signal);
    if (signals.length < 3) {
      const cause = Object.assign(new AggregateError([]), { code: 'ETIMEDOUT' });
      throw new TypeError('fetch failed', { cause });
    }
    return new Response(bytes);
  });
  assert.deepEqual(await download(url, checksum, (ms) => delays.push(ms)), bytes);
  assert.deepEqual(delays, [1000, 2000]);
  assert.equal(signals.length, 3);
  assert.ok(signals[0] instanceof AbortSignal);
  assert.ok(signals.every((signal) => signal === signals[0]));
});

test('exhausts three attempts, cancelling temporary gateway errors before retry', async (t) => {
  const delays = [];
  let cancelled = 0;
  const request = t.mock.method(
    globalThis,
    'fetch',
    async () =>
      new Response(
        new ReadableStream({
          cancel() {
            cancelled++;
          },
        }),
        { status: 503 },
      ),
  );
  await assert.rejects(
    download(url, checksum, (ms) => delays.push(ms)),
    /Reviewed manifest input download failed/,
  );
  assert.equal(request.mock.callCount(), 3);
  assert.equal(cancelled, 3);
  assert.deepEqual(delays, [1000, 2000]);
});

test('host, trust, HTTP authorization and checksum failures never retry', async (t) => {
  const noRetry = () => assert.fail('unexpected retry');
  const request = t.mock.method(globalThis, 'fetch', async () => {
    throw new TypeError('fetch failed', { cause: { code: 'CERT_HAS_EXPIRED' } });
  });
  await assert.rejects(
    download('https://github.com.invalid/tool', checksum, noRetry),
    /Unreviewed/,
  );
  assert.equal(request.mock.callCount(), 0);
  await assert.rejects(download(url, checksum, noRetry), /fetch failed/);
  request.mock.mockImplementation(async () => new Response(null, { status: 403 }));
  await assert.rejects(
    download(url, checksum, noRetry),
    /Reviewed manifest input download failed/,
  );
  request.mock.mockImplementation(async () => new Response('altered'));
  await assert.rejects(download(url, checksum, noRetry), /checksum mismatch/);
  assert.equal(request.mock.callCount(), 3);
});

test('discards interrupted bodies and still checks the replacement bytes', async (t) => {
  const request = t.mock.method(
    globalThis,
    'fetch',
    async () => new Response('altered'),
  );
  request.mock.mockImplementationOnce(
    async () =>
      new Response(
        new ReadableStream({
          start(controller) {
            controller.error(
              new TypeError('terminated', { cause: { code: 'ECONNRESET' } }),
            );
          },
        }),
      ),
  );
  await assert.rejects(
    download(url, checksum, () => {}),
    /checksum mismatch/,
  );
  assert.equal(request.mock.callCount(), 2);
});

test('persistent network failure propagates the final error after two waits', async (t) => {
  const delays = [];
  let lastError;
  const request = t.mock.method(globalThis, 'fetch', async () => {
    lastError = new TypeError('fetch failed', { cause: { code: 'ETIMEDOUT' } });
    throw lastError;
  });
  await assert.rejects(
    download(url, checksum, (ms) => {
      delays.push(ms);
      assert.ok(delays.length <= 2);
    }),
    (error) => error === lastError,
  );
  assert.equal(request.mock.callCount(), 3);
  assert.deepEqual(delays, [1000, 2000]);
});
