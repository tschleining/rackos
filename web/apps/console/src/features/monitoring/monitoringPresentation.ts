
import type {
  MonitoringCheckStatus,
  MonitoringHealthState,
  MonitoringResultClassification,
} from "@rackos/api-client";

import { APIError } from "@rackos/api-client";

export const monitoringHealthLabels:
  Record<MonitoringHealthState, string> = {
    healthy: "Healthy",
    unhealthy: "Unhealthy",
    unknown: "Unknown",
    disabled: "Disabled",
  };

export const monitoringResultLabels:
  Record<MonitoringResultClassification, string> = {
    success: "Success",

    connection_refused:
      "Connection refused",

    timeout:
      "Timed out",

    network_failure:
      "Network failure",

    http_status_failure:
      "HTTP status failure",

    tls_verification_failure:
      "TLS verification failure",

    policy_denied:
      "Destination policy denied",

    internal_failure:
      "Internal execution failure",
  };

/**
 * Format the configured destination for display.
 *
 * This is not a navigable URL. The browser must
 * never connect directly to monitoring targets.
 */
export function monitoringDestination(
  check: MonitoringCheckStatus,
): string {
  return `${check.address}:${check.port}${check.path}`;
}

export type MonitoringHealthFilter =
  MonitoringHealthState | "all";

export function selectMonitoringChecks(
  checks: readonly MonitoringCheckStatus[],
  search: string,
  filter: MonitoringHealthFilter,
): MonitoringCheckStatus[] {
  const term = search
    .trim()
    .toLowerCase();

  return checks.filter((check) => {
    if (
      filter !== "all" &&
      check.state !== filter
    ) {
      return false;
    }

    if (term === "") {
      return true;
    }

    return [
      check.name,
      check.id,
      check.type,
      check.address,
      String(check.port),
      check.path,
      check.server_name,
      monitoringDestination(check),
    ].some((value) =>
      value.toLowerCase().includes(term),
    );
  });
}
export function isMonitoringNotFound(
  error: unknown,
): boolean {
  return (
    error instanceof APIError &&
    error.kind === "http" &&
    error.status === 404
  );
}