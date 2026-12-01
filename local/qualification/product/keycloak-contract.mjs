import { issuerOrigin } from './oidc-contract.mjs';

export const keycloakRealm = 'fleetiq-qualification';
export const keycloakIssuer = `${issuerOrigin}/realms/${keycloakRealm}`;
export const keycloakClient = 'fleetiq-qualification';
export const keycloakSubject = '00000000-0000-4000-8000-000000000170';

// Reuse the synthetic exact-property data from the disposable lifecycle fixture.
export const reviewedProperty = {
  tenant: 'tenant-lifecycle',
  asset: 'asset',
  id: 'electrical.voltage',
  version: 1,
};
export const propertyPath = `/api/v1/tenants/${reviewedProperty.tenant}/assets/${reviewedProperty.asset}/properties/${reviewedProperty.id}/versions/${reviewedProperty.version}/current`;
