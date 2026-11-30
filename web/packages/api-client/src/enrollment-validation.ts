import type {
  Enrollment,
  EnrollmentCursor,
  EnrollmentID,
  EnrollmentListResponse,
  EnrollmentQuery,
  EnrollmentState,
} from "./enrollment";

import {
  isDeviceID,
  timestampMillis,
} from "./validation";

export const DEFAULT_ENROLLMENT_LIMIT = 50;
export const MAX_ENROLLMENT_LIMIT = 100;

const ENROLLMENT_LIFETIME_MS =
  24 * 60 * 60 * 1000;

const enrollmentFields = new Set([
  "id",
  "hostname",
  "os",
  "architecture",
  "agent_version",
  "state",
  "created_at",
  "expires_at",
  "decision_by",
  "decision_at",
  "completed_device_id",
  "completed_at",
]);

function isObject(
  value: unknown,
): value is Record<string, unknown> {
  return (
    typeof value === "object" &&
    value !== null &&
    !Array.isArray(value)
  );
}

export function isEnrollmentID(
  value: unknown,
): value is EnrollmentID {
  return (
    typeof value === "string" &&
    value.length === 32 &&
    /^[0-9a-f]{32}$/.test(value)
  );
}

export function isEnrollmentState(
  value: unknown,
): value is EnrollmentState {
  switch (value) {
    case "pending":
    case "approved":
    case "rejected":
    case "expired":
    case "completed":
      return true;

    default:
      return false;
  }
}

export function isEnrollmentCursor(
  value: unknown,
): value is EnrollmentCursor {
  if (
    typeof value !== "string" ||
    value.length > 52
  ) {
    return false;
  }

  const match =
    /^([1-9][0-9]{0,18})\.([0-9a-f]{32})$/.exec(
      value,
    );

  if (
    !match ||
    match[0] !== value ||
    !match[1] ||
    !match[2]
  ) {
    return false;
  }

  return BigInt(match[1]) <= 9223372036854775807n;
}

function validMetadata(
  value: unknown,
  maxBytes: number,
): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&

    // Match Go's strings.TrimSpace behavior
    // using the Unicode White_Space property.
    !/^\p{White_Space}|\p{White_Space}$/u.test(value) &&

    // Reject control characters and unpaired
    // UTF-16 surrogates before UTF-8 encoding.
    !/[\p{Cc}\p{Cs}]/u.test(value) &&

    new TextEncoder().encode(value).length <= maxBytes
  );
}

function enrollmentTimestamp(
  value: unknown,
): number | null {
  if (
    typeof value !== "string" ||
    !value.endsWith("Z")
  ) {
    return null;
  }

  const millis = timestampMillis(value, true);

  return millis !== null && millis > 0
    ? millis
    : null;
}

function isCanonicalUUID(
  value: unknown,
): value is string {
  return (
    typeof value === "string" &&
    value.length === 36 &&
    isDeviceID(value)
  );
}

export function isEnrollment(
  value: unknown,
): value is Enrollment {
  if (!isObject(value)) {
    return false;
  }

  // Enrollment responses use a strict field allowlist.
  // Unexpected internal fields must not enter the
  // console's application state or query cache.
  if (
    !Object.keys(value).every(
      (key) => enrollmentFields.has(key),
    )
  ) {
    return false;
  }

  if (
    !isEnrollmentID(value.id) ||
    !validMetadata(value.hostname, 255) ||
    !validMetadata(value.os, 64) ||
    !validMetadata(value.architecture, 64) ||
    !validMetadata(value.agent_version, 64) ||
    !isEnrollmentState(value.state)
  ) {
    return false;
  }

  const created = enrollmentTimestamp(
    value.created_at,
  );

  const expires = enrollmentTimestamp(
    value.expires_at,
  );

  if (
    created === null ||
    expires === null ||
    expires - created !== ENROLLMENT_LIFETIME_MS
  ) {
    return false;
  }

  const hasDecision =
    value.decision_by !== undefined ||
    value.decision_at !== undefined;

  let decisionAt: number | null = null;

  if (hasDecision) {
    decisionAt = enrollmentTimestamp(
      value.decision_at,
    );

    if (
      !isCanonicalUUID(value.decision_by) ||
      decisionAt === null ||
      decisionAt < created ||
      decisionAt >= expires
    ) {
      return false;
    }
  }

  const hasCompletion =
    value.completed_device_id !== undefined ||
    value.completed_at !== undefined;

  if (value.state === "pending" && hasDecision) {
    return false;
  }

  if (
    (
      value.state === "approved" ||
      value.state === "rejected" ||
      value.state === "completed"
    ) &&
    !hasDecision
  ) {
    return false;
  }

  if (value.state !== "completed") {
    return !hasCompletion;
  }

  const completedAt = enrollmentTimestamp(
    value.completed_at,
  );

  return (
    isCanonicalUUID(value.completed_device_id) &&
    completedAt !== null &&
    decisionAt !== null &&
    completedAt >= decisionAt &&
    completedAt < expires
  );
}

function recordKey(
  record: Enrollment,
): { millis: bigint; id: string } {
  return {
    millis: BigInt(
      timestampMillis(record.created_at, true)!,
    ),
    id: record.id,
  };
}

function cursorKey(
  cursor: EnrollmentCursor,
): { millis: bigint; id: string } {
  const separator = cursor.indexOf(".");

  return {
    millis: BigInt(cursor.slice(0, separator)),
    id: cursor.slice(separator + 1),
  };
}

function precedes(
  left: { millis: bigint; id: string },
  right: { millis: bigint; id: string },
): boolean {
  return (
    left.millis < right.millis ||
    (
      left.millis === right.millis &&
      left.id < right.id
    )
  );
}

export function isEnrollmentPage(
  value: unknown,
  query: EnrollmentQuery,
): value is EnrollmentListResponse {
  if (
    !isObject(value) ||
    Object.keys(value).length !== 2 ||
    !Object.hasOwn(value, "enrollments") ||
    !Object.hasOwn(value, "next_cursor") ||
    !Array.isArray(value.enrollments)
  ) {
    return false;
  }

  const limit =
    query.limit ?? DEFAULT_ENROLLMENT_LIMIT;

  if (
    value.enrollments.length > limit ||
    value.enrollments.length > MAX_ENROLLMENT_LIMIT
  ) {
    return false;
  }

  const next = value.next_cursor;

  if (
    next !== null &&
    !isEnrollmentCursor(next)
  ) {
    return false;
  }

  if (
    next !== null &&
    value.enrollments.length !== limit
  ) {
    return false;
  }

  if (
    query.cursor !== undefined &&
    !isEnrollmentCursor(query.cursor)
  ) {
    return false;
  }

  let previous =
    query.cursor === undefined
      ? null
      : cursorKey(query.cursor);

  const seen = new Set<string>();

  for (const record of value.enrollments) {
    if (
      !isEnrollment(record) ||
      seen.has(record.id)
    ) {
      return false;
    }

    if (
      query.state !== undefined &&
      record.state !== query.state
    ) {
      return false;
    }

    const key = recordKey(record);

    // The API orders requests newest first, with
    // descending request ID as the tie-breaker.
    if (
      previous !== null &&
      !precedes(key, previous)
    ) {
      return false;
    }

    seen.add(record.id);
    previous = key;
  }

  if (next !== null) {
    const key = cursorKey(next);

    if (
      previous === null ||
      previous.millis !== key.millis ||
      previous.id !== key.id
    ) {
      return false;
    }
  }

  return true;
}