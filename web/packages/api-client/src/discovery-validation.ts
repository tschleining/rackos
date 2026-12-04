import type {
  DiscoveryCancellation,
  DiscoveryJob,
  DiscoveryJobDetail,
  DiscoveryJobList,
  DiscoveryProbeState,
  DiscoveryResult,
} from "./discovery";

import {
  timestampMillis,
} from "./validation";

export const MAX_DISCOVERY_JOBS = 32;

const ports = [
  22, 80, 443, 445, 3389, 8006,
] as const;

const probeStates: readonly string[] = [
  "open",
  "refused",
  "timeout",
  "network_failure",
  "policy_denied",
  "internal_failure",
];

const jobStates: readonly string[] = [
  "running",
  "completed",
  "failed",
  "cancelled",
  "interrupted",
];

const jobFields = [
  "id",
  "network",
  "state",
  "started_at",
  "completed_at",
  "failure_reason",
] as const;

function object(
  value: unknown,
): value is Record<string, unknown> {
  return (
    typeof value === "object" &&
    value !== null &&
    !Array.isArray(value)
  );
}

function exactFields(
  value: Record<string, unknown>,
  fields: readonly string[],
): boolean {
  return (
    Object.keys(value).length === fields.length &&
    fields.every((field) =>
      Object.hasOwn(value, field),
    )
  );
}

export function isDiscoveryJobID(
  value: unknown,
): value is string {
  return (
    typeof value === "string" &&
    value.length === 36 &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(
      value,
    )
  );
}

function ipv4Number(
  value: unknown,
): number | null {
  if (
    typeof value !== "string" ||
    !/^(?:0|[1-9][0-9]{0,2})(?:\.(?:0|[1-9][0-9]{0,2})){3}$/.test(
      value,
    )
  ) {
    return null;
  }

  const octets = value.split(".").map(Number);

  if (
    octets.some((octet) => octet > 255) ||
    octets.join(".") !== value
  ) {
    return null;
  }

  return octets.reduce(
    (result, octet) => result * 256 + octet,
    0,
  );
}

interface NetworkRange {
  first: number;
  count: number;
}

function networkRange(
  value: unknown,
): NetworkRange | null {
  if (typeof value !== "string") {
    return null;
  }

  const parts = value.split("/");

  if (parts.length !== 2) {
    return null;
  }

  const address = ipv4Number(parts[0]);
  const bits = Number(parts[1]);

  if (
    address === null ||
    !Number.isInteger(bits) ||
    bits < 24 ||
    bits > 32 ||
    String(bits) !== parts[1]
  ) {
    return null;
  }

  const firstOctet = Math.floor(
    address / 16777216,
  );

  const secondOctet = Math.floor(
    address / 65536,
  ) % 256;

  const privateAddress =
    firstOctet === 10 ||
    (
      firstOctet === 172 &&
      secondOctet >= 16 &&
      secondOctet <= 31
    ) ||
    (
      firstOctet === 192 &&
      secondOctet === 168
    );

  const size = 2 ** (32 - bits);

  if (
    !privateAddress ||
    address % size !== 0
  ) {
    return null;
  }

  return {
    first: bits >= 31
      ? address
      : address + 1,

    count: bits >= 31
      ? size
      : size - 2,
  };
}

export function isDiscoveryNetwork(
  value: unknown,
): value is string {
  return networkRange(value) !== null;
}

function timestamp(
  value: unknown,
): number | null {
  if (
    typeof value !== "string" ||
    !value.endsWith("Z")
  ) {
    return null;
  }

  const millis = timestampMillis(
    value,
    true,
  );

  return millis !== null && millis > 0
    ? millis
    : null;
}

function validJobFields(
  value: Record<string, unknown>,
): boolean {
  if (
    !isDiscoveryJobID(value.id) ||
    !isDiscoveryNetwork(value.network) ||
    typeof value.state !== "string" ||
    !jobStates.includes(value.state)
  ) {
    return false;
  }

  const started = timestamp(
    value.started_at,
  );

  if (started === null) {
    return false;
  }

  if (value.state === "running") {
    return (
      value.completed_at === null &&
      value.failure_reason === ""
    );
  }

  const completed = timestamp(
    value.completed_at,
  );

  if (
    completed === null ||
    completed < started
  ) {
    return false;
  }

  if (value.state === "failed") {
    return (
      value.failure_reason === "timeout" ||
      value.failure_reason === "internal_failure"
    );
  }

  return value.failure_reason === "";
}

export function isDiscoveryJob(
  value: unknown,
): value is DiscoveryJob {
  return (
    object(value) &&
    exactFields(value, jobFields) &&
    validJobFields(value)
  );
}

export function isDiscoveryJobList(
  value: unknown,
): value is DiscoveryJobList {
  if (
    !object(value) ||
    !exactFields(value, ["jobs", "total"]) ||
    !Array.isArray(value.jobs) ||
    value.jobs.length > MAX_DISCOVERY_JOBS ||
    value.total !== value.jobs.length
  ) {
    return false;
  }

  if (!value.jobs.every(isDiscoveryJob)) {
    return false;
  }

  return (
    new Set(
      value.jobs.map((job) => job.id),
    ).size === value.jobs.length &&
    value.jobs.filter(
      (job) => job.state === "running",
    ).length <= 1
  );
}

function validHost(
  value: unknown,
  expectedAddress: number,
): boolean {
  if (
    !object(value) ||
    !exactFields(
      value,
      ["address", "observed", "ports"],
    ) ||
    ipv4Number(value.address) !== expectedAddress ||
    typeof value.observed !== "boolean" ||
    !Array.isArray(value.ports) ||
    value.ports.length === 0 ||
    value.ports.length > ports.length
  ) {
    return false;
  }

  let observed = false;
  let stopped = false;

  for (const [index, probe] of value.ports.entries()) {
    if (
      stopped ||
      !object(probe) ||
      !exactFields(probe, ["port", "state"]) ||
      probe.port !== ports[index] ||
      typeof probe.state !== "string" ||
      !probeStates.includes(probe.state)
    ) {
      return false;
    }

    const state =
      probe.state as DiscoveryProbeState;

    if (
      state === "open" ||
      state === "refused"
    ) {
      observed = true;
    }

    if (
      state === "policy_denied" ||
      state === "internal_failure"
    ) {
      stopped = true;
    }
  }

  return (
    observed === value.observed &&
    (
      stopped ||
      value.ports.length === ports.length
    )
  );
}

export function isDiscoveryResult(
  value: unknown,
): value is DiscoveryResult {
  if (
    !object(value) ||
    !exactFields(value, [
      "network",
      "started_at",
      "completed_at",
      "hosts",
    ]) ||
    !Array.isArray(value.hosts)
  ) {
    return false;
  }

  const range = networkRange(
    value.network,
  );

  const started = timestamp(
    value.started_at,
  );

  const completed = timestamp(
    value.completed_at,
  );

  if (
    range === null ||
    started === null ||
    completed === null ||
    completed < started ||
    value.hosts.length !== range.count
  ) {
    return false;
  }

  return value.hosts.every(
    (host, index) =>
      validHost(
        host,
        range.first + index,
      ),
  );
}

export function isDiscoveryJobDetail(
  value: unknown,
): value is DiscoveryJobDetail {
  if (
    !object(value) ||
    !exactFields(value, [
      ...jobFields,
      "result",
    ]) ||
    !validJobFields(value)
  ) {
    return false;
  }

  if (value.state !== "completed") {
    return value.result === null;
  }

  return (
    isDiscoveryResult(value.result) &&
    value.result.network === value.network
  );
}

export function isDiscoveryCancellation(
  value: unknown,
): value is DiscoveryCancellation {
  return (
    object(value) &&
    exactFields(value, ["status"]) &&
    value.status === "cancellation_requested"
  );
}