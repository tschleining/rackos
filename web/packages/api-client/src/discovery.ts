export type DiscoveryJobID = string;

export type DiscoveryJobState =
  | "running"
  | "completed"
  | "failed"
  | "cancelled"
  | "interrupted";

export type DiscoveryFailureReason =
  | ""
  | "timeout"
  | "internal_failure";

export type DiscoveryProbeState =
  | "open"
  | "refused"
  | "timeout"
  | "network_failure"
  | "policy_denied"
  | "internal_failure";

export interface DiscoveryPortResult {
  port: number;
  state: DiscoveryProbeState;
}

export interface DiscoveryHostResult {
  address: string;
  observed: boolean;
  ports: DiscoveryPortResult[];
}

export interface DiscoveryResult {
  network: string;
  started_at: string;
  completed_at: string;
  hosts: DiscoveryHostResult[];
}

export interface DiscoveryJob {
  id: DiscoveryJobID;
  network: string;
  state: DiscoveryJobState;
  started_at: string;
  completed_at: string | null;
  failure_reason: DiscoveryFailureReason;
}

export interface DiscoveryJobDetail
  extends DiscoveryJob {
  result: DiscoveryResult | null;
}

export interface DiscoveryJobList {
  jobs: DiscoveryJob[];
  total: number;
}

export interface DiscoveryCancellation {
  status: "cancellation_requested";
}