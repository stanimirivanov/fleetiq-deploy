import { spawnSync } from 'node:child_process';

// Replace only the remote HTTP transport in a fresh verifier process.
export function runReleaseReadback(args, responses) {
  const preload = [
    "import { readFileSync } from 'node:fs';",
    'const responses = JSON.parse(readFileSync(0, "utf8"));',
    'globalThis.fetch = async (url, { method = "GET" } = {}) => {',
    '  const reply = responses[method + " " + url];',
    '  if (!reply) throw new Error("Unmodeled readback request");',
    '  const { bytes, json, ...metadata } = reply;',
    '  if (json !== undefined) return Response.json(json, metadata);',
    '  return new Response(bytes === undefined ? null : Buffer.from(bytes, "base64"), metadata);',
    '};',
  ].join('\n');
  return spawnSync(
    process.execPath,
    [
      '--import',
      `data:text/javascript,${encodeURIComponent(preload)}`,
      'tools/releases/cli.mjs',
      ...args,
    ],
    {
      input: JSON.stringify(responses),
      env: {
        ...process.env,
        GITHUB_TOKEN: '',
        FLEETIQ_SOURCE_READ_TOKEN: 'fixture-read-token',
        FLEETIQ_REGISTRY_READ_TOKEN: '',
      },
      encoding: 'utf8',
      timeout: 30_000,
    },
  );
}
