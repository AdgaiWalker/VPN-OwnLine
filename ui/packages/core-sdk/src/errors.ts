import errorCatalogData from "./generated/errors.json";
import type { CloudProviderId, ErrorCatalog, ErrorSpec } from "./types";

const catalog = errorCatalogData as ErrorCatalog;

export interface ResolvedError {
  code: string;
  spec: ErrorSpec;
  cloudHint: string;
}

export function getErrorCatalog(): ErrorCatalog {
  return catalog;
}

export function lookupError(code: string, cloud: CloudProviderId = "generic"): ResolvedError | null {
  const spec = catalog.errors[code];
  if (!spec) {
    return null;
  }
  const cloudHint = spec.cloud_hints[cloud] || spec.cloud_hints.generic;
  return { code, spec, cloudHint };
}
