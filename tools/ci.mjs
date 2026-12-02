// Reviewed CI authority. Regenerate deliberate changes with: node tools/ci.mjs --write
import { readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { root } from './process.mjs';
export const expectedWorkflow = `name: Deployment verification
run-name: FleetIQ PR \${{ github.event.pull_request.number }} from \${{ github.event.pull_request.head.sha }} to main at \${{ github.sha }}
on:
  pull_request:
permissions:
  contents: read
concurrency:
  group: deploy-\${{ github.event.pull_request.number }}
  cancel-in-progress: true
jobs:
  structural:
    name: Harness (\${{ matrix.os }})
    strategy:
      fail-fast: false
      matrix:
        os: [ubuntu-24.04]
    runs-on: \${{ matrix.os }}
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
          persist-credentials: false
      - uses: actions/setup-node@v7
        with:
          node-version: 24.18.0
      - run: npm install --global pnpm@12.5.1 --allow-scripts=pnpm@12.5.1 --strict-allow-scripts
      - run: pnpm install --frozen-lockfile
      - run: pnpm secrets:install
      - name: Install checksum-verified offline manifest tools and schemas
        run: pnpm manifests:install
      - name: Install checksum-verified Compose
        run: node tools/install-compose.mjs
      - run: pnpm check
        env:
          FLEETIQ_BASE_SHA: \${{ github.event.pull_request.base.sha }}
      - name: Record job verification outcome
        if: always()
        run: node tools/ci-evidence.mjs structural
        env:
          FLEETIQ_CI_STATUS: \${{ job.status }}
      - uses: actions/upload-artifact@v7
        if: always()
        with:
          name: structural-\${{ matrix.os }}
          path: .verification/*.json
          if-no-files-found: error
          include-hidden-files: true
          retention-days: 7
  build:
    name: Build reviewed application images
    runs-on: ubuntu-24.04
    timeout-minutes: 30
    outputs:
      artifact-id: \${{ steps.images.outputs.artifact-id }}
    steps:
      - uses: actions/checkout@v7
        with:
          persist-credentials: false
      - uses: actions/setup-node@v7
        with:
          node-version: 24.18.0
      - run: npm install --global pnpm@12.5.1 --allow-scripts=pnpm@12.5.1 --strict-allow-scripts
      - run: pnpm install --frozen-lockfile
      - name: Install checksum-verified Compose
        run: node tools/install-compose.mjs
      - name: Fetch reviewed application sources
        run: pnpm local sources
        env:
          GH_TOKEN: \${{ secrets.FLEETIQ_SOURCE_READ_TOKEN }}
      - name: Build reviewed application sources (no source credential)
        run: pnpm local build
      - name: Save and fingerprint the two reviewed application images
        run: node tools/ci-images.mjs export
      - uses: actions/upload-artifact@v7
        id: images
        with:
          name: reviewed-application-images-\${{ github.run_attempt }}
          path: |
            \${{ runner.temp }}/reviewed-images/images.tar
            \${{ runner.temp }}/reviewed-images/images.json
          if-no-files-found: error
          compression-level: 1
          retention-days: 7
  qualify:
    name: Qualification (\${{ matrix.group }})
    needs: build
    runs-on: ubuntu-24.04
    timeout-minutes: 60
    strategy:
      fail-fast: false
      matrix:
        include:
          - group: docker
            script: qualify
          - group: product
            script: qualify:product
          - group: simulator
            script: qualify:simulator
          - group: development
            script: qualify:development
    outputs:
      docker: \${{ steps.verified.outputs.docker }}
      product: \${{ steps.verified.outputs.product }}
      simulator: \${{ steps.verified.outputs.simulator }}
      development: \${{ steps.verified.outputs.development }}
    env:
      FLEETIQ_GROUP: \${{ matrix.group }}
      IMAGE_ARTIFACT_ID: \${{ needs.build.outputs.artifact-id }}
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
          persist-credentials: false
      - uses: actions/setup-node@v7
        with:
          node-version: 24.18.0
      - run: npm install --global pnpm@12.5.1 --allow-scripts=pnpm@12.5.1 --strict-allow-scripts
      - run: pnpm install --frozen-lockfile
      - run: pnpm secrets:install
      - name: Install checksum-verified Compose
        run: node tools/install-compose.mjs
      - name: Require the build artifact ID
        shell: bash
        run: '[[ "$IMAGE_ARTIFACT_ID" =~ ^[1-9][0-9]*$ ]]'
      - uses: actions/download-artifact@v7
        with:
          artifact-ids: \${{ needs.build.outputs.artifact-id }}
          path: \${{ runner.temp }}/reviewed-images
      - name: Load and verify reviewed application images
        run: node tools/ci-images.mjs import
      - name: Fetch reviewed development source objects without executing source
        if: matrix.group == 'development'
        run: pnpm development:sources
        env:
          GH_TOKEN: \${{ secrets.FLEETIQ_SOURCE_READ_TOKEN }}
      - name: Run real qualification
        run: pnpm "$FLEETIQ_QUALIFIER"
        env:
          FLEETIQ_QUALIFIER: \${{ matrix.script }}
      - name: Record qualification outcome
        id: receipt
        if: always()
        run: node tools/ci-evidence.mjs "$FLEETIQ_GROUP"
        env:
          FLEETIQ_CI_STATUS: \${{ job.status }}
      - uses: actions/upload-artifact@v7
        if: always()
        with:
          name: \${{ matrix.group }}-installation
          path: .verification/*.json
          if-no-files-found: error
          include-hidden-files: true
          overwrite: true
          retention-days: 7
      - name: Report verified matrix result
        id: verified
        run: printf '%s=%s\\n' "$FLEETIQ_GROUP" "$IMAGE_ARTIFACT_ID" >> "$GITHUB_OUTPUT"
  installation:
    name: Real HTTPS installation
    needs: [build, qualify]
    if: always()
    runs-on: ubuntu-24.04
    timeout-minutes: 5
    steps:
      - name: Require all four qualification receipts for the shared build
        shell: bash
        env:
          BUILD_RESULT: \${{ needs.build.result }}
          QUALIFY_RESULT: \${{ needs.qualify.result }}
          IMAGE_ARTIFACT_ID: \${{ needs.build.outputs.artifact-id }}
          DOCKER_RECEIPT: \${{ needs.qualify.outputs.docker }}
          PRODUCT_RECEIPT: \${{ needs.qualify.outputs.product }}
          SIMULATOR_RECEIPT: \${{ needs.qualify.outputs.simulator }}
          DEVELOPMENT_RECEIPT: \${{ needs.qualify.outputs.development }}
        run: |
          test "$BUILD_RESULT" = success
          test "$QUALIFY_RESULT" = success
          [[ "$IMAGE_ARTIFACT_ID" =~ ^[1-9][0-9]*$ ]]
          test "$DOCKER_RECEIPT" = "$IMAGE_ARTIFACT_ID"
          test "$PRODUCT_RECEIPT" = "$IMAGE_ARTIFACT_ID"
          test "$SIMULATOR_RECEIPT" = "$IMAGE_ARTIFACT_ID"
          test "$DEVELOPMENT_RECEIPT" = "$IMAGE_ARTIFACT_ID"
  packages:
    name: Immutable OCI package round trip
    runs-on: ubuntu-24.04
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
          persist-credentials: false
      - uses: actions/setup-node@v7
        with:
          node-version: 24.18.0
      - run: npm install --global pnpm@12.5.1 --allow-scripts=pnpm@12.5.1 --strict-allow-scripts
      - run: pnpm install --frozen-lockfile
      - run: pnpm secrets:install
      - run: pnpm manifests:install
      - run: pnpm packages:check
        env:
          FLEETIQ_BASE_SHA: \${{ github.event.pull_request.base.sha }}
      - name: Record job verification outcome
        if: always()
        run: node tools/ci-evidence.mjs packages
        env:
          FLEETIQ_CI_STATUS: \${{ job.status }}
      - uses: actions/upload-artifact@v7
        if: always()
        with:
          name: packages
          path: .verification/*.json
          if-no-files-found: error
          include-hidden-files: true
          retention-days: 7
`;
export function verifyWorkflow(
  actual = readFileSync(resolve(root, '.github/workflows/ci.yml'), 'utf8'),
) {
  if (actual.replaceAll('\r\n', '\n') !== expectedWorkflow)
    throw new Error(
      'CI differs from its reviewed authority; inspect tools/ci.mjs before regenerating.',
    );
}
export const expectedPublicationWorkflow =
  // biome-ignore lint/suspicious/noTemplateCurlyInString: GitHub expressions are literal workflow content.
  'name: Publish immutable release packages\non:\n  workflow_dispatch:\n    inputs:\n      source_revision:\n        description: Exact reviewed current main commit\n        required: true\n        type: string\npermissions:\n  contents: read\nconcurrency:\n  group: release-package-publication\n  cancel-in-progress: false\njobs:\n  authorize:\n    runs-on: ubuntu-24.04\n    timeout-minutes: 5\n    permissions:\n      contents: read\n      actions: read\n      pull-requests: read\n    steps:\n      - uses: actions/checkout@v7\n        with:\n          ref: ${{ github.sha }}\n          persist-credentials: false\n      - uses: actions/setup-node@v7\n        with:\n          node-version: 24.18.0\n      - run: npm install --global pnpm@12.5.1 --allow-scripts=pnpm@12.5.1 --strict-allow-scripts\n      - run: pnpm install --frozen-lockfile\n      - run: node tools/releases/cli.mjs authorize\n        env:\n          GITHUB_TOKEN: ${{ github.token }}\n          FLEETIQ_SOURCE_REVISION: ${{ inputs.source_revision }}\n  publish:\n    needs: authorize\n    runs-on: ubuntu-24.04\n    timeout-minutes: 25\n    permissions:\n      contents: read\n      actions: read\n      pull-requests: read\n      packages: write\n    steps:\n      - uses: actions/checkout@v7\n        with:\n          ref: ${{ github.sha }}\n          fetch-depth: 0\n          persist-credentials: false\n      - uses: actions/setup-node@v7\n        with:\n          node-version: 24.18.0\n      - run: npm install --global pnpm@12.5.1 --allow-scripts=pnpm@12.5.1 --strict-allow-scripts\n      - run: pnpm install --frozen-lockfile\n      - run: pnpm secrets:install\n      - run: pnpm manifests:install\n      - name: Install checksum-verified Compose\n        run: node tools/install-compose.mjs\n      - run: pnpm check\n      - run: pnpm packages:check\n      - name: Publish qualified bytes with isolated registry credentials\n        run: node tools/releases/cli.mjs publish\n        env:\n          GITHUB_TOKEN: ${{ github.token }}\n          FLEETIQ_SOURCE_REVISION: ${{ inputs.source_revision }}\n      - uses: actions/upload-artifact@v7\n        with:\n          name: release-package-reports-${{ github.run_id }}-${{ github.run_attempt }}\n          path: target/release-reports/*.json\n          if-no-files-found: error\n          retention-days: 90\n';
export function verifyPublicationWorkflow(
  actual = readFileSync(resolve(root, '.github/workflows/publish-release.yml'), 'utf8'),
) {
  if (actual.replaceAll('\r\n', '\n') !== expectedPublicationWorkflow)
    throw new Error(
      'Publication workflow differs from reviewed authority; no registry or promotion permission expansion.',
    );
}
if (
  process.argv[1] &&
  resolve(process.argv[1]) === fileURLToPath(import.meta.url) &&
  process.argv[2] === '--write'
) {
  writeFileSync(resolve(root, '.github/workflows/ci.yml'), expectedWorkflow);
  writeFileSync(
    resolve(root, '.github/workflows/publish-release.yml'),
    expectedPublicationWorkflow,
  );
}
