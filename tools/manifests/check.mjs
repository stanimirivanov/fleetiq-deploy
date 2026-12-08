import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { checkWorkloadDatabase } from '../../harness/manifests/workload-database-check.mjs';
import { checkBootstrap } from './bootstrap.mjs';
import { argoNamespaces } from './minimal-demo-argo.mjs';
import { checkMinimalDemoData } from './minimal-demo-data.mjs';
import { checkMinimalDemo } from './minimal-demo-render.mjs';
import { checkMinimalDemoWorkers } from './minimal-demo-workers.mjs';
import { manifestPolicy } from './policy.mjs';
import {
  checkProjectionObserver,
  checkProjectionReaderControls,
  checkProjectionReaderPod,
} from './projection-reader.mjs';
import { fixtureStates, renderFixture, validateSchemas } from './render.mjs';
import { manifestTools, toolsLock } from './toolchain.mjs';

/** All registered positive states must validate with real tools and local schemas. */
export function checkManifests() {
  const tools = manifestTools();
  const bootstrap = checkBootstrap(tools);
  const measurements = [];
  for (const state of [
    ...fixtureStates,
    { analytics: true, maintenance: false, nonlocal: false },
    { analytics: true, maintenance: true, nonlocal: false },
    { analytics: true, maintenance: false, nonlocal: true },
  ]) {
    const rendered = renderFixture(tools, { ...state, lint: true });
    const schemas = validateSchemas(tools, rendered);
    manifestPolicy(rendered, state);
    measurements.push({ ...state, resources: rendered.length, schemas });
  }
  return {
    kubernetes: toolsLock.kubernetes,
    bootstrap,
    minimalDemo: checkMinimalDemo(tools),
    minimalDemoArgo: {
      schemas: validateSchemas(tools, Object.values(argoNamespaces('fleetiq'))),
    },
    minimalDemoData: checkMinimalDemoData(tools, 'fleetiq'),
    minimalDemoWorkers: checkMinimalDemoWorkers(tools, 'fleetiq'),
    projectionReader: {
      observer: checkProjectionObserver(tools, 'qual-projection-apps'),
      reader: checkProjectionReaderPod(tools, 'qual-projection-apps'),
      authorization: checkProjectionReaderControls(tools, 'qual-projection-apps'),
    },
    tools: Object.fromEntries(
      Object.entries(toolsLock.tools).map(([name, tool]) => [name, tool.version]),
    ),
    states: measurements,
    workloadDatabase: checkWorkloadDatabase(tools),
    activation: 'not-performed',
  };
}
if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    console.log(JSON.stringify(checkManifests(), null, 2));
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
