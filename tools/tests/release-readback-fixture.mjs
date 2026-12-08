import assert from 'node:assert/strict';
import {
  closeSync,
  fstatSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  readFileSync,
  rmSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, dirname, join, relative, resolve } from 'node:path';
import { CommandFailure, capture, root } from '../process.mjs';

export const fixtureToken = 'fixture-read-token';

export function fixtureFetch(responses) {
  return async (url, { method = 'GET' } = {}) => {
    const reply = responses[`${method} ${url}`];
    if (!reply) throw new Error('Unmodeled readback request');
    const { bytes, json, ...metadata } = reply;
    if (json !== undefined) return Response.json(json, metadata);
    return new Response(
      bytes === undefined ? null : Buffer.from(bytes, 'base64'),
      metadata,
    );
  };
}

// The CLI's evidence roots are shared even when these test files run in parallel.
export function prepareReadbackOutput(...fragments) {
  let directory = root;
  for (const fragment of ['target', ...fragments]) {
    directory = join(directory, fragment);
    try {
      mkdirSync(directory);
    } catch (error) {
      if (error.code !== 'EEXIST') throw error;
    }
    assert(lstatSync(directory).isDirectory(), 'Expected a plain evidence directory');
  }
  return directory;
}

export function readbackRun(directory, name) {
  assert(/^run-[0-9a-zA-Z]{6}$/u.test(name), 'Expected a random readback run name');
  const run = join(directory, name);
  assert(lstatSync(run).isDirectory(), 'Expected a plain readback run directory');
  return run;
}

export function readbackReceipt(stdout, directory, file, previousRuns = new Set()) {
  assert(stdout.endsWith('\n'), 'Expected a printed receipt path');
  const printed = stdout.split(/\r?\n/u).at(-2);
  const name = basename(dirname(resolve(root, printed)));
  assert(
    printed === relative(root, join(directory, name, file)),
    'Expected a receipt under the assigned evidence root',
  );
  assert(!previousRuns.has(name), 'Expected a new readback run');
  return join(readbackRun(directory, name), file);
}

// Replace only the remote HTTP transport in a fresh verifier process.
export function runReleaseReadback(
  args,
  responses,
  { token = fixtureToken, manifestTrace } = {},
) {
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-readback-'));
  try {
    const env = {
      PATH: process.env.PATH,
      GIT_CONFIG_GLOBAL: join(directory, 'gitconfig'),
      GIT_CONFIG_NOSYSTEM: '1',
    };
    if (process.platform === 'win32') env.SystemRoot = process.env.SystemRoot;
    const base =
      process.env.FLEETIQ_BASE_SHA ||
      capture('git', ['rev-parse', '--verify', 'refs/remotes/origin/main^{commit}'], {
        cwd: root,
        env,
        timeout: 10_000,
      }).stdout.trim();
    assert(/^[a-f0-9]{40}$/u.test(base), 'Expected a trusted base SHA');
    env.FLEETIQ_BASE_SHA = base;
    if (manifestTrace) env.FLEETIQ_TEST_MANIFEST_TRACE = manifestTrace;
    if (token) env.FLEETIQ_SOURCE_READ_TOKEN = token;
    const stdout = join(directory, 'stdout');
    const fd = openSync(stdout, 'wx', 0o600);
    try {
      capture(
        process.execPath,
        [
          '--import',
          new URL('./release-readback-preload.mjs', import.meta.url).href,
          'tools/releases/cli.mjs',
          ...args,
        ],
        {
          cwd: root,
          input: JSON.stringify(responses),
          stdio: ['pipe', fd, 'ignore'],
          env,
          timeout: 30_000,
        },
      );
    } catch (error) {
      if (error instanceof CommandFailure && error.exitCode === 1)
        assert(fstatSync(fd).size === 0, 'Refusal printed unexpected stdout');
      throw error;
    } finally {
      closeSync(fd);
    }
    return readFileSync(stdout, 'utf8');
  } finally {
    rmSync(directory, { recursive: true });
  }
}

export function assertReleaseReadbackRefused(args, responses, options) {
  assert.throws(
    () => runReleaseReadback(args, responses, options),
    (error) => error instanceof CommandFailure && error.exitCode === 1,
  );
}
