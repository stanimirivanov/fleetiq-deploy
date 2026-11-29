ARG NODE_IMAGE
FROM ${NODE_IMAGE} AS dependencies
ARG PNPM_VERSION
WORKDIR /opt/fleetiq-deploy
COPY package.json pnpm-lock.yaml ./
RUN npm install --global "pnpm@${PNPM_VERSION}" --allow-scripts="pnpm@${PNPM_VERSION}" --strict-allow-scripts \
    && pnpm install --frozen-lockfile --ignore-scripts

FROM ${NODE_IMAGE}
WORKDIR /opt/fleetiq-deploy
COPY --chown=65532:65532 --from=dependencies /opt/fleetiq-deploy/node_modules/ ./node_modules/
COPY --chown=65532:65532 contracts/releases/ ./contracts/releases/
COPY --chown=65532:65532 charts/fleetiq-runtime/qualified-edge.json ./charts/fleetiq-runtime/
COPY --chown=65532:65532 tools/git-diagnostics.mjs tools/pnpm-launchers.mjs tools/process.mjs tools/qualified-edge.mjs ./tools/
COPY --chown=65532:65532 tools/manifests/render.mjs tools/manifests/toolchain.mjs tools/manifests/tools.lock.json ./tools/manifests/
COPY --chown=65532:65532 tools/releases/contracts.mjs tools/releases/packages.mjs tools/releases/registry.mjs ./tools/releases/
COPY --chown=65532:65532 tools/releases/drafts/oci-qualification/verify.mjs ./tools/releases/drafts/oci-qualification/
COPY --chown=65532:65532 target/tools/manifests/helm /usr/local/bin/helm
ARG HELM_SHA256
RUN printf '%s  /usr/local/bin/helm\n' "$HELM_SHA256" | sha256sum -c -
USER 65532:65532
ENTRYPOINT ["node", "/opt/fleetiq-deploy/tools/releases/drafts/oci-qualification/verify.mjs"]
