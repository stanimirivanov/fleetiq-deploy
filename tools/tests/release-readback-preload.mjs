import { readFileSync } from 'node:fs';
import { fixtureFetch } from './release-readback-fixture.mjs';

globalThis.fetch = fixtureFetch(JSON.parse(readFileSync(0, 'utf8')));
