import { appendFileSync, readFileSync } from 'node:fs';
import { fixtureFetch } from './release-readback-fixture.mjs';

const request = fixtureFetch(JSON.parse(readFileSync(0, 'utf8')));
globalThis.fetch = (url, options) => {
  if (
    process.env.FLEETIQ_TEST_MANIFEST_TRACE &&
    new URL(url).pathname.includes('/manifests/')
  )
    appendFileSync(process.env.FLEETIQ_TEST_MANIFEST_TRACE, `${url}\n`);
  return request(url, options);
};
