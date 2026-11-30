import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import https from 'node:https';
import net from 'node:net';
import { resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { transmit } from '../local/qualification/product/device.mjs';
import { analyticsInstallation } from './analytics.mjs';
import { archiveInstallation, archiveService } from './archive.mjs';
import {
  appliedInstallation,
  assertOwnership,
  context,
  down,
  exportCertificate,
  initialize,
  installation,
  up,
} from './installation.mjs';
import { pipelineInstallation } from './pipeline.mjs';
import { ownedPath } from './policy.mjs';
import { matchesProcessFailure, root, run } from './process.mjs';

async function availablePort() {
  const server = net.createServer();
  await new Promise((ready, fail) =>
    server.once('error', fail).listen(0, '127.0.0.1', ready),
  );
  const { port } = server.address();
  await new Promise((done) => server.close(done));
  return port;
}
export function request(site, path, { ca, hostname = 'localhost', headers = {} } = {}) {
  return new Promise((done, fail) => {
    const req = https.get(
      {
        hostname,
        servername: hostname,
        port: site.settings.httpsPort,
        path,
        ca,
        lookup: (_name, options, callback) =>
          callback(
            null,
            options.all ? [{ address: '127.0.0.1', family: 4 }] : '127.0.0.1',
            4,
          ),
        headers,
        timeout: 5000,
      },
      (response) => {
        const chunks = [];
        let length = 0;
        response.on('data', (chunk) => {
          length += chunk.length;
          if (length > 2 * 1024 * 1024)
            req.destroy(new Error('Response exceeds probe limit'));
          chunks.push(chunk);
        });
        response.on('end', () =>
          done({
            status: response.statusCode,
            headers: response.headers,
            body: Buffer.concat(chunks).toString('utf8'),
          }),
        );
      },
    );
    req.on('error', fail);
    req.on('timeout', () => req.destroy(new Error('HTTPS probe timed out')));
  });
}
async function eventually(action, seconds = 60) {
  const end = Date.now() + seconds * 1000;
  let failure;
  do {
    try {
      return await action();
    } catch (error) {
      failure = error;
    }
    await delay(1000);
  } while (Date.now() < end);
  throw failure;
}
export async function qualify(onProgress = () => {}) {
  const docker = context();
  const name = `qualification-${Date.now().toString(36)}`;
  const port = await availablePort();
  initialize(name, docker, {
    httpsPort: port,
    oidc: {
      issuer: 'https://qualification.example.test',
      clientId: 'qualification',
      authority: 'qualification-oidc',
    },
  });
  const site = installation(name, docker, true);
  // The ordinary restart preflight accepts these disposable inputs. The
  // infrastructure-only Compose override still removes the identity settings.
  writeFileSync(
    ownedPath(site.path, resolve(site.path, 'oidc-client-secret')),
    randomBytes(32).toString('hex'),
  );
  const results = {
    identity: 'unconfigured-infrastructure-only',
    instance: name,
    checks: [],
    images: site.images,
  };
  const record = (check) => {
    results.checks.push(check);
    console.log(`installation: ${check}`);
    onProgress(results);
  };
  onProgress(results);
  let primaryFailure;
  try {
    up(site);
    assertOwnership(appliedInstallation(name, docker));
    const ca = readFileSync(await eventually(async () => exportCertificate(site)));
    const get = (path, options = {}) => request(site, path, { ca, ...options });
    const ready = await get('/health/ready');
    assert.equal(ready.status, 204);
    record('real-backend-readiness-and-migrations');
    assert.throws(() =>
      site.compose(
        ['run', '--rm', '--no-deps', '-e', 'FLEETIQ_OIDC_ISSUER', 'backend'],
        { env: { FLEETIQ_OIDC_ISSUER: 'https://qualification.example.invalid' } },
      ),
    );
    assert.throws(() =>
      site.compose(
        [
          'run',
          '--rm',
          '--no-deps',
          '-e',
          'FLEETIQ_BROWSER_ORIGIN',
          '-e',
          'FLEETIQ_OIDC_ISSUER',
          '-e',
          'FLEETIQ_OIDC_CLIENT_ID',
          '-e',
          'FLEETIQ_OIDC_IDENTITY_AUTHORITY',
          'backend',
        ],
        {
          env: {
            FLEETIQ_BROWSER_ORIGIN: `https://localhost:${port}`,
            FLEETIQ_OIDC_ISSUER: 'https://qualification.example.invalid',
            FLEETIQ_OIDC_CLIENT_ID: 'qualification',
            FLEETIQ_OIDC_IDENTITY_AUTHORITY: 'qualification-oidc',
          },
        },
      ),
    );
    record('real-entrypoint-partial-identity-and-failed-discovery-rejected');
    const bootstrap = () =>
      site.compose(
        [
          'run',
          '--rm',
          '--no-deps',
          '-e',
          'FLEETIQ_BOOTSTRAP_ACTOR_ID',
          '-e',
          'FLEETIQ_BOOTSTRAP_AUTHORITY_ID',
          '-e',
          'FLEETIQ_BOOTSTRAP_EXTERNAL_SUBJECT',
          'backend',
          'bootstrap-platform-operator',
        ],
        {
          env: {
            FLEETIQ_BOOTSTRAP_ACTOR_ID: 'qualification-operator',
            FLEETIQ_BOOTSTRAP_AUTHORITY_ID: 'qualification-oidc',
            FLEETIQ_BOOTSTRAP_EXTERNAL_SUBJECT: 'synthetic-qualification-subject',
          },
        },
      );
    assert.equal(bootstrap(), 'platform operator bootstrapped');
    assert.equal(bootstrap(), 'platform operator was already bootstrapped');
    record('explicit-real-bootstrap-and-idempotent-repeat');
    for (const path of [
      '/',
      '/assets',
      '/assets/asset-1',
      '/tenants/tenant-a/assets/asset-1',
    ]) {
      const response = await get(path);
      assert.equal(response.status, 200);
      assert.match(response.body, /<html/u);
      assert(!response.body.includes('localhost:5173'));
    }
    const missing = await get('/assets/nonexistent.js');
    assert.equal(missing.status, 404);
    const absent = await get('/api/v1/nonexistent');
    assert.equal(absent.status, 404);
    assert(!absent.body.includes('<html'));
    assert.equal(absent.headers['cache-control'], 'no-store');
    record('production-spa-deep-link-and-api-static-separation');
    await assert.rejects(() => request(site, '/health/ready'));
    await assert.rejects(() =>
      request(site, '/health/ready', { ca, hostname: 'wrong-host.invalid' }),
    );
    record('tls-trusted-ca-untrusted-ca-and-hostname-validation');
    const inspect = JSON.parse(
      run('docker', [
        '--context',
        docker,
        'inspect',
        ...site.compose(['ps', '--all', '--quiet']).split(/\s+/u),
      ]),
    );
    for (const container of inspect) {
      const service = container.Config.Labels['com.docker.compose.service'];
      const bindings = Object.values(container.HostConfig.PortBindings ?? {});
      for (const mount of container.Mounts.filter((mount) => mount.Type === 'volume'))
        assert(
          Object.values(site.model.volumes).some(
            (volume) => volume.name === mount.Name,
          ),
          'Unexpected anonymous or unowned writable volume',
        );
      if (service !== 'postgres') {
        assert.equal(container.Config.User, '10001:10001');
        assert.equal(container.HostConfig.ReadonlyRootfs, true);
        assert(container.HostConfig.CapDrop.includes('ALL'));
        assert(!container.HostConfig.CapAdd?.length);
        assert(container.HostConfig.SecurityOpt.includes('no-new-privileges:true'));
        assert.equal(container.HostConfig.Privileged, false);
      }
      if (service === 'edge')
        assert.deepEqual(bindings, [[{ HostIp: '127.0.0.1', HostPort: String(port) }]]);
      else assert.equal(bindings.length, 0);
    }
    record('runtime-private-backend-and-database');
    const sql = (text) =>
      site.compose([
        'exec',
        '--no-TTY',
        'postgres',
        'psql',
        '-U',
        'fleetiq',
        '-d',
        'fleetiq',
        '-v',
        'ON_ERROR_STOP=1',
        '-Atc',
        text,
      ]);
    assert(Number(sql('SELECT count(*) FROM _sqlx_migrations WHERE success')) > 0);
    sql(
      'CREATE TABLE public.deployment_qualification (id integer PRIMARY KEY); INSERT INTO public.deployment_qualification VALUES (1)',
    );
    site.compose(['restart', 'postgres'], { timeout: 120_000 });
    await eventually(async () =>
      assert.equal((await get('/health/ready')).status, 204),
    );
    assert.equal(sql('SELECT count(*) FROM public.deployment_qualification'), '1');
    const caBefore = readFileSync(resolve(site.path, 'root-ca.crt'), 'utf8');
    site.compose(['restart', 'backend', 'edge'], { timeout: 120_000 });
    await eventually(async () =>
      assert.equal((await get('/health/ready')).status, 204),
    );
    assert.equal(readFileSync(exportCertificate(site), 'utf8'), caBefore);
    record('database-and-ca-persist-across-service-restarts');
    site.compose(['stop', 'backend']);
    await eventually(async () =>
      assert.equal((await get('/health/ready')).status, 502),
    );
    site.compose(['start', 'backend']);
    await eventually(async () =>
      assert.equal((await get('/health/ready')).status, 204),
    );
    record('backend-outage-and-recovery-through-edge');
    // The synthetic upstream exercises the proxy, not authentication.
    assertOwnership(site);
    site.compose(
      ['up', '--detach', '--no-deps', 'proxy-probe', 'edge'],
      { timeout: 120_000 },
      true,
    );
    const probe = await eventually(async () => {
      const value = await get('/api/v1/proxy-contract', {
        headers: { Origin: `https://localhost:${port}`, Cookie: 'probe=synthetic' },
      });
      assert.equal(value.status, 200);
      const parsed = JSON.parse(value.body);
      assert.equal(parsed.origin, `https://localhost:${port}`);
      assert.equal(parsed.host, `localhost:${port}`);
      assert.equal(parsed.cookie, 'probe=synthetic');
      assert.equal(parsed.path, '/api/v1/proxy-contract');
      assert.equal(value.headers['cache-control'], 'no-store');
      assert.match(
        value.headers['set-cookie'][0],
        /Secure; HttpOnly; SameSite=Lax; Path=\//u,
      );
      return true;
    });
    assert(probe);
    site.compose(['up', '--detach', '--no-deps', 'edge'], { timeout: 120_000 });
    await eventually(async () =>
      assert.equal((await get('/api/v1/nonexistent')).status, 404),
    );
    record('synthetic-proxy-origin-host-cookie-no-store-and-restored-real-backend');
    const inventory = JSON.parse(
      site.compose([
        'exec',
        '-T',
        'backend',
        '/usr/local/bin/fleetiq-server',
        'migration-inventory',
      ]),
    );
    assert.equal(inventory.format, 'fleetiq-migrations.v1');
    assert.equal(
      sql('SELECT max(version) FROM _sqlx_migrations WHERE success'),
      inventory.migrations.at(-1)?.version,
    );
    const pipelineSettings = {
      identityPolicy: 'registered-identifiers',
      port: await availablePort(),
      tenantId: 'pipeline-qualification',
      channelId: 'qualification-tcp',
      packageId: 'vendor.teltonika',
      packageVersion: 'qualification-1',
    };
    assert.throws(
      () => pipelineInstallation(site, { ...pipelineSettings, port: 0 }, true),
      /Invalid pipeline configuration/u,
    );
    const artifact = site.compose([
      'exec',
      '--no-TTY',
      'backend',
      'base64',
      '-w0',
      '/usr/share/fleetiq/qualification/teltonika.wasm',
    ]);
    assert.match(artifact, /^[A-Za-z0-9+/]+={0,2}$/u);
    site.compose(
      [
        'exec',
        '--no-TTY',
        'postgres',
        'psql',
        '-U',
        'fleetiq',
        '-d',
        'fleetiq',
        '-v',
        'ON_ERROR_STOP=1',
        '-q',
      ],
      {
        input: `\\set artifact '${artifact}'\n${readFileSync(resolve(root, 'local/pipeline/qualification.sql'), 'utf8')}`,
      },
    );
    const pipeline = pipelineInstallation(site, pipelineSettings, true);
    up(pipeline);
    assertOwnership(pipeline);
    const services = Object.keys(pipeline.model.services);
    const containerStarts = () => {
      const ids = pipeline
        .compose(['ps', '--all', '--quiet', ...services])
        .split(/\s+/u)
        .filter(Boolean)
        .sort();
      assert.equal(ids.length, services.length);
      return run('docker', [
        '--context',
        docker,
        'inspect',
        '--format',
        '{{.Id}} {{.State.StartedAt}}',
        ...ids,
      ]);
    };
    const beforeRefusal = containerStarts();
    assert(
      matchesProcessFailure(process.execPath, ['tools/local.mjs', 'restart', name], {
        exitCode: 1,
        stderr:
          'An optional installation overlay is already selected; use local down before switching profiles',
      }),
      'Base restart did not report the applied pipeline overlay refusal',
    );
    assert(
      containerStarts() === beforeRefusal,
      'Base restart touched the applied pipeline',
    );
    record('base-restart-refuses-applied-pipeline-before-mutation');
    pipeline.compose(['stop', 'replay-worker']);
    await eventually(
      () =>
        new Promise((ready, fail) => {
          const socket = net.connect({
            host: '127.0.0.1',
            port: pipelineSettings.port,
          });
          socket.setTimeout(1000, () =>
            socket.destroy(new Error('TCP listener unavailable')),
          );
          socket.once('error', fail);
          socket.once('connect', () => {
            socket.destroy();
            ready();
          });
        }),
    );
    await transmit(1700000000000, 420000000, 230000000, {
      host: '127.0.0.1',
      port: pipelineSettings.port,
    });
    const count = (status) =>
      sql(`SELECT count(*) FROM ingestion.replay_work w
      JOIN ingestion.accepted_messages m USING (tenant_id,message_id)
      WHERE w.tenant_id='pipeline-qualification' AND octet_length(m.payload)=45
        AND w.status='${status}'`);
    assert.equal(count('pending'), '1');
    pipeline.compose(['stop', 'tcp-ingestion']);
    sql(
      'DROP TRIGGER qualification_completion_outage ON ingestion.decoded_message_results',
    );
    pipeline.compose(['start', 'replay-worker']);
    await eventually(() => assert.equal(count('completed'), '1'));
    record('normal-loopback-tcp-acceptance-and-durable-replay-after-restart');

    const privateRouter = resolve(site.path, 'alertmanager.yml');
    writeFileSync(
      privateRouter,
      'route: {receiver: synthetic-sink}\nreceivers: [{name: synthetic-sink}]\n',
      { mode: 0o644 },
    );
    const analyticsSite = analyticsInstallation(pipeline, true);
    up(analyticsSite); // Persist complete recipe before starting, so cleanup owns all resources.
    await delay(10000);
    const runningWorkers = () => {
      assertOwnership(analyticsSite);
      const ids = analyticsSite
        .compose(['ps', '--quiet', 'analytics-worker', 'notification-worker'])
        .split(/\s+/u)
        .filter(Boolean);
      assert.equal(ids.length, 2);
      const workers = JSON.parse(
        run('docker', ['--context', docker, 'inspect', ...ids]),
      );
      for (const worker of workers) {
        assert.equal(worker.State.Status, 'running');
        assert.equal(worker.RestartCount, 0, 'Worker startup must not crash-loop');
        assert.equal(worker.Config.User, '10001:10001');
        assert.equal(worker.HostConfig.ReadonlyRootfs, true);
        assert.equal(Object.keys(worker.HostConfig.PortBindings ?? {}).length, 0);
      }
    };
    runningWorkers();
    analyticsSite.compose(['stop', 'alertmanager']);
    runningWorkers(); // Process observation only, never infer delivery/semantic health.
    analyticsSite.compose(['start', 'alertmanager']);
    analyticsSite.compose(['restart', 'notification-worker']);
    await delay(10000);
    runningWorkers();
    record('checked-schema-packaged-workers-start-restart-with-private-router');
    // No eligible policy is enabled in this installation fixture. The platform
    // producer's executable regression separately interrupts real S3 publication.
    for (const [name, value] of [
      ['archive-access-key', 'synthetic-access'],
      ['archive-secret-key', 'synthetic-secret'],
    ])
      writeFileSync(resolve(site.path, name), value, { flag: 'wx', mode: 0o644 });
    const archiveSite = archiveInstallation(analyticsSite, {
      tenantId: 'pipeline-qualification',
      endpoint: 'https://archive.example.invalid/',
      bucket: 'archive-qualification',
      region: 'us-east-1',
    });
    const archiveState = () =>
      sql(
        "SELECT (SELECT count(*) FROM history.archive_jobs) || ':' || (SELECT count(*) FROM history.asset_property_changes WHERE event_at_ms IS NULL)",
      );
    const beforeArchive = archiveState();
    up(archiveSite);
    const inspectArchive = () => {
      assertOwnership(archiveSite);
      const id = archiveSite.compose(['ps', '--all', '--quiet', archiveService]);
      assert.match(id, /^[a-f0-9]{64}$/u);
      const [container] = JSON.parse(
        run('docker', ['--context', docker, 'inspect', id]),
      );
      return container;
    };
    const observeArchive = () =>
      eventually(() => {
        const worker = inspectArchive();
        assert.equal(worker.State.Status, 'running');
        assert.equal(worker.RestartCount, 0);
        const ip =
          worker.NetworkSettings.Networks[`${site.project}_database`]?.IPAddress;
        assert.equal(net.isIP(ip), 4);
        assert(
          Number(
            sql(
              `SELECT count(*) FROM pg_stat_activity WHERE client_addr='${ip}'::inet AND state='idle'`,
            ),
          ) > 0,
        );
        return worker.State.StartedAt;
      });
    const started = await observeArchive();
    archiveSite.compose(['stop', archiveService]);
    const stopped = inspectArchive().State;
    assert.equal(stopped.Status, 'exited');
    assert.equal(stopped.ExitCode, 0);
    assert.equal(archiveState(), beforeArchive);
    archiveSite.compose(['start', archiveService]);
    assert.notEqual(await observeArchive(), started);
    assert.equal(archiveState(), beforeArchive);
    record('checked-schema-archive-worker-start-stop-restart-with-private-storage');
    // A real packaged turn with no approval must short-circuit before provider I/O.
    assertOwnership(archiveSite);
    assert.equal(
      archiveSite.compose([
        'run',
        '--rm',
        '--no-deps',
        '-T',
        '-e',
        'FLEETIQ_RECLAIM_TENANT_ID=pipeline-qualification',
        '-e',
        'FLEETIQ_RECLAIM_MANIFEST_ID=1',
        '-e',
        'FLEETIQ_RECLAIM_POLICY_REVISION=1',
        archiveService,
        'reclaim-once',
      ]),
      'disabled',
    );
    assert.equal(archiveState(), beforeArchive);
    record('packaged-reclamation-denies-missing-approval');
  } catch (error) {
    primaryFailure = error;
  } finally {
    try {
      down(appliedInstallation(name, docker), true);
      assert.equal(
        run('docker', [
          '--context',
          docker,
          'ps',
          '--all',
          '--quiet',
          '--filter',
          `label=com.docker.compose.project=${site.project}`,
        ]),
        '',
      );
      for (const type of ['volume', 'network'])
        assert.equal(
          run('docker', [
            '--context',
            docker,
            type,
            'ls',
            '--quiet',
            '--filter',
            `label=com.docker.compose.project=${site.project}`,
          ]),
          '',
        );
      record('owned-containers-networks-and-volumes-removed');
    } catch (cleanup) {
      primaryFailure = new Error(
        primaryFailure
          ? `${primaryFailure.message}; owned cleanup also failed`
          : cleanup.message,
      );
    }
  }
  if (primaryFailure) throw primaryFailure;
  return results;
}
