export const rootUrl = 'https://localhost:8443/';
export const grafanaVersion = '13.4.1';

function requireMatch(ok) {
  if (!ok) throw Error('Connector admission refused');
}

export function verifyInventory(
  { frontend, plugins, errors },
  { id, control, version },
) {
  requireMatch(
    Array.isArray(plugins) &&
      Array.isArray(errors) &&
      frontend.appUrl === rootUrl &&
      frontend.buildInfo.version === grafanaVersion,
  );
  const matches = plugins.filter((p) => p.id === id);
  if (control) {
    requireMatch(
      !matches.length &&
        errors.length === 1 &&
        errors[0].pluginId === id &&
        errors[0].errorCode === 'signatureMissing' &&
        errors[0].status === 'unsigned',
    );
    return 'unsigned-rejected';
  }
  const [plugin] = matches;
  requireMatch(
    errors.length === 0 &&
      matches.length === 1 &&
      plugin.type === 'datasource' &&
      plugin.signature === 'valid' &&
      plugin.signatureType === 'private' &&
      plugin.info.version === version,
  );
  return 'private-loaded';
}
