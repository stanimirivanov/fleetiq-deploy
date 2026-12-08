import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import {
  cpSync,
  mkdirSync,
  mkdtempSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { checkManifests } from '../manifests/check.mjs';
import { manifestTools } from '../manifests/toolchain.mjs';
import { root, run } from '../process.mjs';
import { prepareReleasePackage, publishReleasePackage } from './packages.mjs';
import { registryClient } from './registry.mjs';

export const REGISTRY_IMAGE =
  'registry:3.0.0@sha256:6c5666b861f3505b116bb9aa9b25175e71210414bd010d92035ff64018f9457e';

/** Real OCI round trip. All mutations and cleanup are restricted to this UUID-owned registry. */
export async function qualifyPackages() {
  const tools = manifestTools();
  const qualification = checkManifests();
  const context = run('docker', ['context', 'show']);
  const docker = (args) => run('docker', ['--context', context, ...args]);
  assert.equal(
    docker(['info', '--format', '{{.OSType}}']),
    'linux',
    'Linux Docker engine required for OCI fixture',
  );
  const owner = `fleetiq-packages-${randomUUID()}`;
  const parent = realpathSync(tmpdir());
  const directory = mkdtempSync(join(parent, 'fleetiq-packages-'));
  let created = false;
  try {
    docker(['pull', REGISTRY_IMAGE]);
    docker([
      'create',
      '--name',
      owner,
      '--label',
      `io.fleetiq.package-owner=${owner}`,
      '--user',
      '65532:65532',
      '--read-only',
      '--env',
      'REGISTRY_STORAGE_DELETE_ENABLED=true',
      '--cap-drop',
      'ALL',
      '--security-opt',
      'no-new-privileges:true',
      '--memory',
      '192m',
      '--cpus',
      '1',
      '--pids-limit',
      '128',
      '--tmpfs',
      '/var/lib/registry:rw,noexec,nosuid,size=64m,mode=0700,uid=65532,gid=65532',
      '--publish',
      '127.0.0.1::5000',
      REGISTRY_IMAGE,
    ]);
    created = true;
    docker(['start', owner]);
    const inspect = () => JSON.parse(docker(['inspect', owner]))[0];
    const port = inspect().NetworkSettings.Ports['5000/tcp'][0];
    assert.equal(port.HostIp, '127.0.0.1', 'Fixture registry must not be public');
    const host = `127.0.0.1:${port.HostPort}`;
    const target = `${host}/fleetiq-deploy`;
    const manifests = (name) => `http://${host}/v2/fleetiq-deploy/${name}/manifests`;
    let ready = false;
    for (let attempt = 0; attempt < 30; attempt++) {
      try {
        const response = await fetch(`http://127.0.0.1:${port.HostPort}/v2/`, {
          signal: AbortSignal.timeout(1000),
        });
        ready = response.ok;
      } catch {
        /* Startup only; exhaustion fails below. */
      }
      if (ready) break;
      await delay(200);
    }
    assert(ready, 'Owned OCI registry did not become ready');
    const source = {
      repository: 'stanimirivanov/fleetiq-deploy',
      revision: run('git', ['rev-parse', 'HEAD']),
    };
    const result = await publishReleasePackage(tools, directory, {
      target,
      source,
      run: '1',
      attempt: '1',
      loopback: true,
      qualification,
    });
    const chart = result.bom.charts.runtime.reference;
    const [repository, expected] = chart.split('@');
    const registry = registryClient(repository, { loopback: true });
    await assert.rejects(() => registry.absent(result.bom.version), /exists/u);
    await assert.rejects(
      () => registry.object(`sha256:${'0'.repeat(64)}`),
      /unavailable/u,
    );
    // Y has a visibly different runtime render, not just another OCI annotation.
    const otherSource = join(directory, 'other-source');
    for (const path of [
      'charts/fleetiq-runtime',
      'charts/fleetiq-data',
      'environments/local-preview',
      'environments/qualified-local-preview',
      'tools/manifests/tools.lock.json',
    ]) {
      cpSync(join(root, path), join(otherSource, path), { recursive: true });
    }
    writeFileSync(
      join(otherSource, 'charts/fleetiq-runtime/templates/qualification-marker.yaml'),
      'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: qualification-y\n',
    );
    const otherDirectory = join(directory, 'other-publication');
    mkdirSync(otherDirectory);
    const other = await publishReleasePackage(tools, otherDirectory, {
      target,
      source,
      run: '2',
      attempt: '1',
      loopback: true,
      qualification,
      packageRoot: otherSource,
    });
    const envelopeRepository = result.reference.split('@')[0];
    const envelopes = registryClient(envelopeRepository, { loopback: true });
    async function moveTag(client, name, reference) {
      const replacement = await client.object(reference.split('@')[1]);
      const response = await fetch(`${manifests(name)}/${result.bom.version}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/vnd.oci.image.manifest.v1+json' },
        body: replacement.bytes,
        signal: AbortSignal.timeout(10_000),
      });
      assert.equal(response.status, 201, 'Owned retag fixture failed');
      assert.equal(
        (await client.object(result.bom.version)).digest,
        replacement.digest,
      );
    }
    await moveTag(envelopes, 'fleetiq-release', other.reference);
    await moveTag(registry, 'fleetiq-runtime', other.bom.charts.runtime.reference);
    assert.notEqual(result.reference, other.reference);
    assert.notEqual(chart, other.bom.charts.runtime.reference);

    const prepare = (selected, packageRoot = root) => {
      const cold = mkdtempSync(join(directory, 'cold-'));
      return prepareReleasePackage(tools, cold, selected, {
        loopback: true,
        packageRoot,
      });
    };
    assert.deepEqual(await prepare(result), result.bom);
    await assert.rejects(
      () => prepare(result, otherSource),
      /Packaged chart render differs from reviewed source/u,
    );
    const removed = await fetch(`${manifests('fleetiq-runtime')}/${expected}`, {
      method: 'DELETE',
      signal: AbortSignal.timeout(10_000),
    });
    assert.equal(removed.status, 202, 'Owned manifest deletion failed');
    await assert.rejects(() => prepare(result), /OCI object unavailable \(HTTP 404\)/u);
    assert.deepEqual(await prepare(other, otherSource), other.bom);
    return {
      charts: 2,
      package: result.reference,
      qualificationDigest: result.bom.qualification,
      artifacts: Object.fromEntries(
        Object.entries({ ...result.bom.charts, envelope: result }).map(
          ([role, { archive, reference }]) => [
            role,
            { archive, oci: reference.split('@')[1] },
          ],
        ),
      ),
      renderCompared: true,
      missingRejected: true,
      overwriteRejected: true,
      retagObserved: true,
      digestPreserved: true,
      activation: 'not-performed',
    };
  } finally {
    try {
      if (created) {
        const owned = JSON.parse(docker(['inspect', owner]))[0];
        assert.equal(
          owned.Config.Labels['io.fleetiq.package-owner'],
          owner,
          'Registry cleanup ownership mismatch',
        );
        docker(['rm', '--force', owner]);
        assert.equal(
          docker([
            'ps',
            '--all',
            '--filter',
            `label=io.fleetiq.package-owner=${owner}`,
            '--format',
            '{{.ID}}',
          ]),
          '',
          'Owned registry cleanup incomplete',
        );
      }
    } finally {
      assert.equal(
        dirname(realpathSync(directory)),
        parent,
        'Unsafe package scratch cleanup',
      );
      rmSync(directory, { recursive: true, force: true });
    }
  }
}
