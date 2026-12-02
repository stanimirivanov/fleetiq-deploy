import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { createServer as createTcpServer } from 'node:net';
import { resolve } from 'node:path';
import test from 'node:test';
import { runInNewContext } from 'node:vm';
import { api, packagePath } from '../../local/qualification/product/api.mjs';
import {
  apiOperation,
  formatApiFailure,
  parseApiFailure,
} from '../../local/qualification/product/api-failure.mjs';
import {
  browserFailure,
  browserUiCause,
  formatBrowserFailure,
  parseBrowserFailure,
} from '../../local/qualification/product/browser-failure.mjs';
import { transmit } from '../../local/qualification/product/device.mjs';
import {
  callbackUri,
  interactionCsp,
} from '../../local/qualification/product/oidc-contract.mjs';
import { context } from '../installation.mjs';
import { root } from '../process.mjs';
import { diagnosticSummary, serviceDiagnostic } from '../product/diagnostics.mjs';
import { issuerBrowserPolicy } from '../product/policy.mjs';

test('issuer CSP permits only same-origin submission and the registered cross-origin callback', () => {
  issuerBrowserPolicy();
  assert.equal(callbackUri, 'https://fleet.test:8443/api/v1/auth/callback');
  const source = readFileSync(
    resolve(root, 'local/qualification/product/issuer.mjs'),
    'utf8',
  );
  assert(source.includes('redirect_uris: [callbackUri]'));
  assert(source.includes("'Content-Security-Policy': interactionCsp"));
  for (const value of [
    "default-src 'none'; form-action 'self'; base-uri 'none'",
    interactionCsp.replace(callbackUri, '*'),
    interactionCsp.replace(callbackUri, 'https:'),
    interactionCsp.replace(callbackUri, 'https://unregistered.test/callback'),
    interactionCsp.replace("default-src 'none'", "default-src 'unsafe-inline'"),
    interactionCsp.replace("base-uri 'none'", "base-uri 'self'"),
    `${interactionCsp}; form-action *`,
  ])
    assert.throws(() => issuerBrowserPolicy(value));
  assert.throws(() =>
    issuerBrowserPolicy(interactionCsp, 'https://unregistered.test/callback'),
  );
});
test('browser failures retain only fixed steps and causes, never URLs, OAuth parameters or assertions', () => {
  const marker = randomBytes(32).toString('hex');
  const error = new Error(
    `https://issuer.test:9443/authorize?code=${marker}&state=${marker}`,
  );
  error.name = 'TimeoutError';
  const record = browserFailure('callback', error, true);
  assert.deepEqual(record, { step: 'callback', cause: 'content-security-policy' });
  const line = formatBrowserFailure(record);
  assert(!line.includes(marker));
  assert(!line.includes('https:'));
  assert.deepEqual(parseBrowserFailure(`${marker}\n${line}\r\n${marker}`), record);
  assert.deepEqual(browserFailure(marker, error), {
    step: 'unknown',
    cause: 'timeout',
  });
  assert.throws(() => formatBrowserFailure({ step: marker, cause: 'timeout' }));
  assert.throws(() => formatBrowserFailure({ step: 'callback', cause: marker }));
  assert.equal(
    parseBrowserFailure('FleetIQ browser failure: step=callback; cause=unreviewed'),
    undefined,
  );
  assert.equal(
    parseBrowserFailure(`FleetIQ browser failure: step=${marker}; cause=timeout`),
    undefined,
  );
  assert.equal(parseBrowserFailure(`${line}; private=${marker}`), undefined);
  const tcpFailure = { step: 'live-update', cause: 'tcp-closed' };
  const tcpLine = formatBrowserFailure(tcpFailure);
  assert.throws(() => formatBrowserFailure({ ...tcpFailure, tcpPhase: marker }));
  assert.equal(parseBrowserFailure(`${tcpLine}; tcp-phase=unreviewed`), undefined);
  assert.throws(() => formatBrowserFailure({ ...record, tcpPhase: 'device-record' }));
  assert.equal(parseBrowserFailure(`${line}; tcp-phase=device-record`), undefined);
  assert.deepEqual(parseBrowserFailure(tcpLine), tcpFailure);
  assert.equal(
    browserFailure('browser-launch', new Error('Target page closed')).cause,
    'browser-closed',
  );
  assert.equal(
    browserFailure('application', new Error('net::ERR_CERT_AUTHORITY_INVALID')).cause,
    'certificate-trust',
  );
});
test('owned browser diagnostics report the exact safe action without provider details', () => {
  const marker = randomBytes(32).toString('hex');
  const resource = {
    Config: {
      Labels: {
        'com.docker.compose.project': 'product-test',
        'com.fleetiq.deploy.owner': 'owner',
        'com.docker.compose.service': 'browser',
      },
    },
    State: { Status: 'exited', ExitCode: 1, OOMKilled: false },
  };
  const record = serviceDiagnostic(
    resource,
    {
      stdout: marker,
      stderr: `${marker}\n${formatBrowserFailure({ step: 'callback', cause: 'content-security-policy' })}`,
    },
    { project: 'product-test', owner: 'owner' },
  );
  assert.deepEqual(record.browserFailure, {
    step: 'callback',
    cause: 'content-security-policy',
  });
  const summary = diagnosticSummary({ services: [record] });
  assert(summary.includes('browser-step=callback'));
  assert(summary.includes('browser-cause=content-security-policy'));
  assert(!JSON.stringify(record).includes(marker));
  assert(!summary.includes(marker));
});

test('the installed product receipt distinguishes loopback closes before each TCP acknowledgment', async () => {
  const identity = { project: 'product-test', owner: 'owner' };
  const resource = {
    Config: {
      Labels: {
        'com.docker.compose.project': identity.project,
        'com.fleetiq.deploy.owner': identity.owner,
        'com.docker.compose.service': 'browser',
      },
    },
  };
  for (const phase of ['device-identification', 'device-record']) {
    const server = createTcpServer((socket) => {
      let pending = 0;
      let identified = false;
      socket.on('data', (chunk) => {
        pending += chunk.length;
        if (!identified && pending >= 17) {
          if (phase === 'device-identification') {
            socket.end();
            return;
          }
          pending -= 17;
          identified = true;
          socket.write(Buffer.from([1]));
        }
        if (identified && pending >= 45) socket.end();
      });
    });
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    try {
      await assert.rejects(
        transmit(1790000000124, 515000100, -1200100, {
          host: '127.0.0.1',
          port: server.address().port,
          timeout: 2000,
        }),
        (error) => {
          const line = formatBrowserFailure(browserFailure('live-update', error));
          const record = serviceDiagnostic(resource, { stderr: line }, identity);
          assert.deepEqual(record.browserFailure, {
            step: 'live-update',
            cause: 'tcp-closed',
            tcpPhase: phase,
          });
          assert(
            diagnosticSummary({ services: [record] }).includes(`tcp-phase=${phase}`),
          );
          return true;
        },
      );
    } finally {
      await new Promise((done) => server.close(done));
    }
  }
});

test('local browser verification checks the Linux Docker runtime on a local Unix transport', () => {
  const execute =
    ({
      os = 'linux',
      endpoint = 'unix:///var/run/docker.sock',
      version = '5.5.1',
    } = {}) =>
    (_program, args) => {
      if (args[0] === 'context' && args[1] === 'show') return 'local-test';
      if (args[0] === 'context' && args[1] === 'inspect')
        return JSON.stringify([{ Endpoints: { docker: { Host: endpoint } } }]);
      if (args.includes('info')) return os;
      if (args.includes('compose')) return version;
      throw new Error('Unexpected Docker prerequisite command');
    };
  assert.equal(context({ execute: execute(), environment: {} }), 'local-test');
  assert.throws(() =>
    context({
      execute: execute({ endpoint: 'npipe:////./pipe/dockerDesktopLinuxEngine' }),
      environment: {},
    }),
  );
  assert.throws(() =>
    context({ execute: execute({ os: 'windows' }), environment: {} }),
  );
  assert.throws(() =>
    context({
      execute: execute({ endpoint: 'tcp://remote.example:2375' }),
      environment: {},
    }),
  );
  assert.throws(() =>
    context({ execute: execute({ version: '0.0.0' }), environment: {} }),
  );
  assert.throws(() =>
    context({ execute: execute(), environment: { NODE_TLS_REJECT_UNAUTHORIZED: '0' } }),
  );
});

test('artifact upload sends raw bytes and the required matching SHA-256 header over a real HTTP connection', async () => {
  const bytes = Buffer.from([0, 97, 115, 109, 13, 0, 1, 0, 128, 255, 0]);
  let received;
  const server = createServer(async (request, response) => {
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    const actual = Buffer.concat(chunks);
    received = {
      body: actual,
      sha: request.headers['x-artifact-sha256'],
      type: request.headers['content-type'],
      csrf: request.headers['x-fleetiq-csrf'],
      method: request.method,
      path: request.url,
    };
    response.writeHead(
      received.sha === createHash('sha256').update(actual).digest('hex') ? 201 : 400,
      { 'Content-Type': 'application/json' },
    );
    response.end('{}');
  });
  await new Promise((ready) => server.listen(0, '127.0.0.1', ready));
  try {
    const origin = `http://127.0.0.1:${server.address().port}`;
    const page = {
      evaluate: (fn, args) =>
        runInNewContext(`(${fn.toString()})(args)`, {
          args,
          Uint8Array,
          AbortSignal,
          fetch: (path, options) => fetch(new URL(path, origin), options),
        }),
    };
    await api(page, packagePath, { method: 'PUT', wasm: true, body: [...bytes] });
    assert.deepEqual(received.body, bytes);
    assert.equal(received.sha, createHash('sha256').update(bytes).digest('hex'));
    assert.equal(received.type, 'application/wasm');
    assert.equal(received.csrf, '1');
    assert.equal(received.path, packagePath);
    assert.equal(received.method, 'PUT');
  } finally {
    server.closeAllConnections();
    await new Promise((done) => server.close(done));
  }
});
test('API diagnostics retain only reviewed operation identifiers and numeric status, never request values', () => {
  const marker = randomBytes(32).toString('hex');
  assert.equal(apiOperation(packagePath, 'PUT', true), 'upload-package');
  assert.equal(
    apiOperation(`/api/v1/unknown?token=${marker}`, 'GET', true),
    'other-api',
  );
  assert.equal(
    apiOperation('/api/v1/tenants/tenant-a/properties', 'POST', false),
    'reject-missing-csrf',
  );
  const line = formatApiFailure('upload-package', 400, undefined);
  assert.deepEqual(parseApiFailure(line), {
    operation: 'upload-package',
    status: 400,
    expected: '2xx',
  });
  assert(!line.includes(marker));
  for (const status of [0, 999, '400'])
    assert.throws(() => formatApiFailure('upload-package', status));
  assert.throws(() => formatApiFailure(marker, 400));
  assert.equal(
    parseApiFailure(
      `FleetIQ API failure: operation=${marker}; status=400; expected=2xx`,
    ),
    undefined,
  );
  assert.equal(parseApiFailure(`${line}; token=${marker}`), undefined);
});

test('UI fallback diagnosis returns fixed categories without retaining arbitrary DOM values', async () => {
  const marker = randomBytes(32).toString('hex');
  const page = (text) => ({
    isClosed: () => false,
    evaluate: (fn) =>
      Promise.resolve(
        runInNewContext(`(${fn.toString()})()`, {
          document: { body: { textContent: text } },
        }),
      ),
  });
  for (const [copy, cause] of [
    ['The service returned an invalid response.', 'metadata-invalid-response'],
    ['Your session has ended.', 'session-ended'],
    ['The metadata service is unavailable.', 'metadata-unavailable'],
  ]) {
    const actual = await browserUiCause(page(`${marker} ${copy}`));
    assert.equal(actual, cause);
    assert.equal(
      browserFailure('inspector-selection', new Error(marker), false, actual).cause,
      cause,
    );
    assert(!JSON.stringify(actual).includes(marker));
  }
  assert.equal(await browserUiCause(page(marker)), undefined);
  assert.equal(await browserUiCause({ isClosed: () => true }), undefined);
  assert.equal(await browserUiCause(undefined), undefined);
});

test('TCP failure phases cannot be obscured by an incidental metadata page fallback', () => {
  for (const [message, cause] of [
    ['Device connection failed', 'tcp-connection'],
    ['Device connection closed', 'tcp-closed'],
    ['Device deadline exceeded', 'tcp-deadline'],
    ['Device reply budget exceeded', 'tcp-reply-budget'],
    [
      'Registered device identification must be accepted',
      'tcp-identification-rejected',
    ],
    ['Only durable acceptance releases the record ACK', 'tcp-record-rejected'],
  ]) {
    assert.deepEqual(
      browserFailure(
        'device-identification',
        new Error(message),
        false,
        'metadata-context',
      ),
      { step: 'device-identification', cause },
    );
  }
});

test('mixed-history diagnostics retain the exact step and assertion without exposing details', () => {
  const error = new assert.AssertionError({ message: 'private assertion detail' });
  for (const step of [
    'restored-export',
    'mixed-history-window',
    'mixed-history-membership',
    'mixed-history-hot-inspect',
    'mixed-history-restored-inspect',
    'restored-inspect-revoked',
  ]) {
    const record = browserFailure(step, error, false, 'metadata-context');
    assert.deepEqual(record, { step, cause: 'assertion' });
    assert.deepEqual(parseBrowserFailure(formatBrowserFailure(record)), record);
  }
});

test('idle metadata context is not a failure and cannot obscure actionable browser timeouts', async () => {
  const marker = randomBytes(32).toString('hex');
  const idlePage = {
    isClosed: () => false,
    evaluate: (fn) =>
      Promise.resolve(
        runInNewContext(`(${fn.toString()})()`, {
          document: {
            body: {
              textContent: `Choose the required context to review asset identity. ${marker}`,
            },
          },
        }),
      ),
  };
  assert.equal(await browserUiCause(idlePage), undefined);
  for (const [step, prefix, cause] of [
    ['map-navigation', 'page.goto', 'navigation-timeout'],
    ['live-recovery-reading', 'locator.textContent', 'locator-timeout'],
    ['browser-export-request', 'page.waitForResponse', 'response-timeout'],
    ['browser-export-request', 'locator.click', 'action-timeout'],
  ]) {
    const error = new Error(`${prefix}: Timeout 30000ms exceeded. ${marker}`);
    error.name = 'TimeoutError';
    const record = browserFailure(step, error, false, 'metadata-context');
    assert.deepEqual(record, { step, cause });
    assert.deepEqual(parseBrowserFailure(formatBrowserFailure(record)), record);
    assert(!JSON.stringify(record).includes(marker));
    assert.equal(
      browserFailure(step, error, false, 'application-error').cause,
      'application-error',
    );
  }
});

test('demo seeding failures retain only their reviewed commissioning phase', () => {
  const error = Object.assign(new Error('private commissioning detail'), {
    phase: 'property',
  });
  assert.deepEqual(browserFailure('demo-metadata-reconciliation', error), {
    step: 'demo-metadata-reconciliation',
    cause: 'demo-seed-property',
  });
  error.phase = 'private-unreviewed-detail';
  assert.equal(
    browserFailure('demo-metadata-reconciliation', error).cause,
    'unclassified',
  );
});

test('known browser lifecycle and selector errors remain actionable without retaining messages', () => {
  for (const [message, cause] of [
    ['page.waitForResponse: Page crashed', 'browser-page-crashed'],
    ['locator.click: strict mode violation: private details', 'locator-ambiguous'],
    [
      'page.goto: Navigation is interrupted by another navigation to private URL',
      'navigation-interrupted',
    ],
  ])
    assert.equal(
      browserFailure(
        'browser-export-request',
        new Error(message),
        false,
        'metadata-context',
      ).cause,
      cause,
    );
});

test('browser diagnostics retain only an allowlisted source frame, never stack text', () => {
  const marker = randomBytes(32).toString('hex');
  const error = {
    message: marker,
    stack: `Error: ${marker}\n    at private (${marker}:1:1)\n    at qualifyExport (/fixture/local/qualification/product/lifecycle.mjs:224:61)\n    at private (/run/private/${marker}:22:2)`,
  };
  const record = browserFailure('restored-export', error);
  assert.deepEqual(record.source, { module: 'lifecycle', line: 224 });
  assert.deepEqual(parseBrowserFailure(formatBrowserFailure(record)), record);
  assert(!JSON.stringify(record).includes(marker));
  assert(!formatBrowserFailure(record).includes(marker));
  assert.equal(
    parseBrowserFailure(
      'FleetIQ browser failure: step=restored-export; cause=unclassified; source=private:224',
    ),
    undefined,
  );
});

test('post-analytics mapping correction diagnostics retain only reviewed steps and exception classes', () => {
  for (const step of [
    'mapping-correction-snapshot',
    'mapping-correction-bindings',
    'mapping-correction-send',
    'mapping-correction-current',
    'mapping-correction-provenance',
  ]) {
    const error = new TypeError('unreviewed private response');
    const record = browserFailure(step, error);
    assert.deepEqual(record, { step, cause: 'type-error' });
    assert.deepEqual(parseBrowserFailure(formatBrowserFailure(record)), record);
    assert(!formatBrowserFailure(record).includes('unreviewed'));
  }
});

test('browser response-body failures have bounded categories without retaining request data', () => {
  for (const [message, cause] of [
    [
      'response.body: Protocol error (Network.getResponseBody): No resource with given identifier found private-canary',
      'response-body-unavailable',
    ],
    [
      'response.body: Protocol error (Network.getResponseBody): No data found for resource with given identifier private-canary',
      'response-body-unavailable',
    ],
    [
      'response.body: Request content was evicted from inspector cache private-canary',
      'response-body-unavailable',
    ],
    [
      'response.json: Unexpected end of JSON input private-canary',
      'response-json-invalid',
    ],
  ]) {
    const record = browserFailure('mixed-history-restored-inspect', new Error(message));
    assert.equal(record.cause, cause);
    assert(!formatBrowserFailure(record).includes('private-canary'));
  }
});

test('live recovery and mapping sends preserve fixed TCP failure categories without private text', () => {
  for (const step of ['live-update', 'live-recovery-send', 'mapping-correction-send']) {
    const result = browserFailure(
      step,
      new Error('Device connection closed private-canary'),
    );
    assert.deepEqual(result, { step, cause: 'tcp-closed' });
    assert(!formatBrowserFailure(result).includes('private-canary'));
  }
});
