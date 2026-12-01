import { randomUUID } from 'node:crypto';
import { isDeepStrictEqual } from 'node:util';
import { propertyPath } from '../../local/qualification/product/keycloak-contract.mjs';

export const refreshBudgetMs = 15000;
// Leave time within the host budget to return the timeout verdict.
const hostReturnReserveMs = 500;
const evidenceCutoffMs = refreshBudgetMs - hostReturnReserveMs;
export const expectedBaseline = {
  generation: '1',
  revision: '0',
  processedCount: '0',
  pending: true,
  winner: null,
};
export const expectedSnapshot = {
  generation: '2',
  revision: '1',
  processedCount: '2',
  pending: false,
  winner: {
    value: '222',
    eventAtMs: '2000',
    messageId: 'new',
    deviceAssetId: 'device',
    endpointId: 'main',
    signalId: 'voltage',
    packageId: 'vendor.fixture',
    packageVersion: '1',
    bindingId: 'voltage',
    bindingRevision: '1',
  },
};

export function matchesPropertyReply(request, reply) {
  return (
    reply?.refreshId === request.refreshId &&
    reply.attemptId === request.attemptId &&
    reply.property === request.property
  );
}

/** The host owns the deadline across both observations and reports only verdicts. */
export async function refreshCurrent({
  attemptId,
  baseline,
  observeJob,
  readProperty,
  now = () => performance.now(),
}) {
  const started = now();
  const elapsed = () => now() - started;
  const controller = new AbortController();
  const expiry = setTimeout(() => controller.abort(), evidenceCutoffMs);
  const timedOut = (duration = elapsed()) =>
    controller.signal.aborted || duration >= evidenceCutoffMs;
  const expired = new Promise((resolve) =>
    controller.signal.addEventListener('abort', () => resolve(null), { once: true }),
  );
  const unresolved = (reason) => ({ verdict: 'unresolved', reason });
  const result = (execution, projection) => {
    const duration = elapsed();
    return {
      elapsedMs: Math.ceil(duration),
      execution,
      projection:
        execution.verdict === 'exited-zero' && timedOut(duration)
          ? unresolved('property-timeout')
          : projection,
    };
  };
  try {
    const job = await Promise.race([observeJob(controller.signal), expired]);
    if (timedOut())
      return result(unresolved('job-timeout'), unresolved('job-unverified'));
    if (job?.attemptId !== attemptId || !job.terminal || job.exitCode !== 0)
      return result(unresolved('job-unverified'), unresolved('job-unverified'));

    const execution = { verdict: 'exited-zero', reason: 'controlled-terminal-job' };
    const request = { refreshId: randomUUID(), attemptId, property: propertyPath };
    const remaining = Math.floor(evidenceCutoffMs - elapsed());
    if (remaining <= 0) return result(execution, unresolved('property-timeout'));
    const reply = await Promise.race([
      readProperty(request, remaining, controller.signal),
      expired,
    ]).catch(() => null);
    if (timedOut()) return result(execution, unresolved('property-timeout'));
    if (!reply) return result(execution, unresolved('property-unavailable'));
    if (!matchesPropertyReply(request, reply))
      return result(execution, unresolved('property-reply-mismatch'));

    const verified =
      isDeepStrictEqual(baseline, expectedBaseline) &&
      isDeepStrictEqual(reply.snapshot, expectedSnapshot);
    return result(
      execution,
      verified
        ? { verdict: 'verified', reason: 'expected-snapshot-change' }
        : unresolved('snapshot-unverified'),
    );
  } finally {
    clearTimeout(expiry);
    controller.abort();
  }
}
