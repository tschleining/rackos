import type {
  DeviceID,
  RFC3339Timestamp,
} from "./common";

export type EnrollmentID = string;

/**
 * Opaque continuation cursor returned by the appliance.
 * Clients must not construct or modify cursors.
 */
export type EnrollmentCursor = string;

export type EnrollmentState =
  | "pending"
  | "approved"
  | "rejected"
  | "expired"
  | "completed";

/**
 * Administrative enrollment information.
 *
 * Device metadata is supplied by the enrolling agent
 * and must not be treated as independently verified.
 */
export interface Enrollment {
  id: EnrollmentID;

  hostname: string;
  os: string;
  architecture: string;
  agent_version: string;

  state: EnrollmentState;

  created_at: RFC3339Timestamp;
  expires_at: RFC3339Timestamp;

  decision_by?: string;
  decision_at?: RFC3339Timestamp;

  completed_device_id?: DeviceID;
  completed_at?: RFC3339Timestamp;
}

export interface EnrollmentQuery {
  state?: EnrollmentState;
  limit?: number;
  cursor?: EnrollmentCursor;
}

export interface EnrollmentListResponse {
  enrollments: Enrollment[];
  next_cursor: EnrollmentCursor | null;
}