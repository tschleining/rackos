
import {
  isMonitoringAddress,
  isMonitoringCheckConfig,

  type MonitoringCheckConfig,
  type MonitoringCheckType,
} from "@rackos/api-client";

export interface MonitoringDraft {
  name: string;
  type: MonitoringCheckType;

  address: string;
  port: string;

  path: string;
  server_name: string;

  interval_seconds: string;
  timeout_seconds: string;
}

export type MonitoringDraftValidation =
  | {
      valid: true;
      config: MonitoringCheckConfig;
    }
  | {
      valid: false;
      errors: string[];
    };

export function createMonitoringDraft(
  config?: MonitoringCheckConfig,
): MonitoringDraft {
  if (config === undefined) {
    return {
      name: "",
      type: "tcp",

      address: "",
      port: "",

      path: "",
      server_name: "",

      interval_seconds: "60",
      timeout_seconds: "5",
    };
  }

  return {
    name: config.name,
    type: config.type,

    address: config.address,
    port: String(config.port),

    path: config.path,
    server_name: config.server_name,

    interval_seconds:
      String(config.interval_seconds),

    timeout_seconds:
      String(config.timeout_seconds),
  };
}

/**
 * Protocol changes remove settings that are
 * not applicable to the selected protocol.
 *
 * Do not silently change the target port.
 */
export function changeMonitoringDraftType(
  draft: MonitoringDraft,
  type: MonitoringCheckType,
): MonitoringDraft {
  return {
    ...draft,

    type,

    path:
      type === "tcp"
        ? ""
        : draft.path || "/",

    server_name:
      type === "https"
        ? draft.server_name
        : "",
  };
}

function parseInteger(
  value: string,
  minimum: number,
  maximum: number,
): number | null {
  const parsed = Number(value);

  if (
    !Number.isSafeInteger(parsed) ||
    String(parsed) !== value ||
    parsed < minimum ||
    parsed > maximum
  ) {
    return null;
  }

  return parsed;
}

export function validateMonitoringDraft(
  draft: MonitoringDraft,
): MonitoringDraftValidation {
  const errors: string[] = [];

  const port = parseInteger(
    draft.port,
    1,
    65535,
  );

  const interval = parseInteger(
    draft.interval_seconds,
    30,
    86400,
  );

  const timeout = parseInteger(
    draft.timeout_seconds,
    1,
    10,
  );

  if (!isMonitoringAddress(draft.address)) {
    errors.push(
      "Target address must be a canonical private IPv4 address.",
    );
  }

  if (port === null) {
    errors.push(
      "Target port must be an integer from 1 through 65535.",
    );
  }

  if (interval === null) {
    errors.push(
      "Execution interval must be an integer from 30 through 86400 seconds.",
    );
  }

  if (timeout === null) {
    errors.push(
      "Execution timeout must be an integer from 1 through 10 seconds.",
    );
  }

  if (
    interval !== null &&
    timeout !== null &&
    timeout >= interval
  ) {
    errors.push(
      "Execution timeout must be shorter than the interval.",
    );
  }

  if (
    errors.length > 0 ||
    port === null ||
    interval === null ||
    timeout === null
  ) {
    return {
      valid: false,
      errors,
    };
  }

  const config: MonitoringCheckConfig = {
    name: draft.name,
    type: draft.type,

    address: draft.address,
    port,

    path: draft.path,
    server_name: draft.server_name,

    interval_seconds: interval,
    timeout_seconds: timeout,
  };

  // The shared API validator remains the
  // authoritative frontend configuration contract.
  if (!isMonitoringCheckConfig(config)) {
    return {
      valid: false,

      errors: [
        "The configuration does not satisfy monitoring requirements. Review the check name, HTTP path, and TLS identity guidance.",
      ],
    };
  }

  return {
    valid: true,
    config,
  };
}
