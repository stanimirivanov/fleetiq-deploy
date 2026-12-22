import assert from 'node:assert/strict';
import { setTimeout as sleep } from 'node:timers/promises';
import { sha256 } from './toolchain.mjs';

const transientCodes = new Set([
  'ETIMEDOUT',
  'ECONNRESET',
  'EAI_AGAIN',
  'ENETUNREACH',
  'UND_ERR_CONNECT_TIMEOUT',
  'UND_ERR_HEADERS_TIMEOUT',
  'UND_ERR_BODY_TIMEOUT',
  'UND_ERR_SOCKET',
]);

const transientStatuses = new Set([408, 502, 503, 504]);
const maxAttempts = 3;

async function fetchBytes(url, wait) {
  const signal = AbortSignal.timeout(120_000);
  for (let attempt = 0; ; attempt++) {
    signal.throwIfAborted();
    const lastAttempt = attempt + 1 >= maxAttempts;
    try {
      const response = await fetch(url, { signal });
      if (!response.ok) await response.body?.cancel();
      if (lastAttempt || !transientStatuses.has(response.status)) {
        assert(response.ok, 'Reviewed manifest input download failed');
        return Buffer.from(await response.arrayBuffer());
      }
    } catch (error) {
      if (lastAttempt || !transientCodes.has(error.cause?.code)) throw error;
    }
    await wait(1000 * 2 ** attempt, undefined, { signal });
  }
}

export async function download(url, checksum, wait = sleep) {
  assert(
    /^https:\/\/(get\.helm\.sh|github\.com|raw\.githubusercontent\.com)\//u.test(url),
    'Unreviewed manifest download host',
  );
  const bytes = await fetchBytes(url, wait);
  assert(
    bytes.length <= 128 * 1024 * 1024 && sha256(bytes) === checksum,
    'Manifest input checksum mismatch',
  );
  return bytes;
}
