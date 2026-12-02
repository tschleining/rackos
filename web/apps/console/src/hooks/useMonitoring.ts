
import {
  useInfiniteQuery,
  useQuery,
} from "@tanstack/react-query";

import {
  APIError,
  isMonitoringCheckID,
  DEFAULT_MONITORING_HISTORY_LIMIT,
  type MonitoringCheckID,
  type MonitoringHistoryCursor,
  type MonitoringHistoryQuery,
  type MonitoringHistoryResponse,
  type MonitoringSequence,
} from "@rackos/api-client";

import { api } from "../app/services";

export const MONITORING_LIST_REFRESH_MS =
  15_000;

export const MONITORING_DETAIL_REFRESH_MS =
  5_000;

export const MONITORING_HISTORY_PAGE_SIZE =
  DEFAULT_MONITORING_HISTORY_LIMIT;

export const MAX_MONITORING_HISTORY_RESULTS =
  1024;

/**
 * Monitoring query keys are isolated from device
 * telemetry and administrative enrollment.
 *
 * The authenticated query provider owns session
 * generation isolation.
 */
export const monitoringKeys = {
  all: ["monitoring"] as const,

  lists: ["monitoring", "list"] as const,

  list: () =>
    ["monitoring", "list"] as const,

  details: ["monitoring", "detail"] as const,

  detail: (checkID: MonitoringCheckID) =>
    [
      "monitoring",
      "detail",
      checkID,
    ] as const,

  histories: ["monitoring", "history"] as const,

  history: (checkID: MonitoringCheckID) =>
    [
      "monitoring",
      "history",
      checkID,
    ] as const,
};

/**
 * Retrieve the complete bounded monitoring
 * configuration and status collection.
 */
export function useMonitoringChecks() {
  return useQuery({
    queryKey: monitoringKeys.list(),

    queryFn: ({ signal }) =>
      api.listMonitoringChecks({ signal }),

    staleTime: 10_000,

    refetchInterval:
      MONITORING_LIST_REFRESH_MS,

    refetchIntervalInBackground: false,

    retry: false,
  });
}

/**
 * Retrieve authoritative current configuration
 * and effective health for one check.
 */
export function useMonitoringCheck(
  checkID: MonitoringCheckID,
  enabled = true,
) {
  return useQuery({
    queryKey: monitoringKeys.detail(checkID),

    queryFn: ({ signal }) =>
      api.getMonitoringCheck(
        checkID,
        { signal },
      ),

    enabled:
      enabled &&
      isMonitoringCheckID(checkID),

    staleTime: 0,

    // Administrative workflows must not rely
    // exclusively on a previously cached check.
    refetchOnMount: "always",

    refetchInterval:
      MONITORING_DETAIL_REFRESH_MS,

    refetchIntervalInBackground: false,

    retry: false,
  });
}

/**
 * Client-side pagination metadata.
 *
 * Only the opaque cursor is transmitted to the
 * appliance. Previous sequence boundaries and
 * identities are retained for response validation.
 */
interface MonitoringHistoryPageParam {
  cursor: MonitoringHistoryCursor | null;

  beforeSequence: MonitoringSequence | null;

  seenResultIDs: readonly string[];

  seenCursors: readonly MonitoringHistoryCursor[];
}

const initialHistoryPage:
  MonitoringHistoryPageParam = {
    cursor: null,
    beforeSequence: null,
    seenResultIDs: [],
    seenCursors: [],
  };


function invalidHistoryResponse(
  reason: string,
): APIError {
  return new APIError(
    "invalid-response",
    `Invalid monitoring history pagination response: ${reason}`,
  );
}

function validateHistoryContinuation(
  page: MonitoringHistoryResponse,
  checkID: MonitoringCheckID,
  parameter: MonitoringHistoryPageParam,
): void {
  const seen = new Set(
    parameter.seenResultIDs,
  );

  let previous =
    parameter.beforeSequence === null
      ? null
      : BigInt(parameter.beforeSequence);

  for (const result of page.results) {
    if (result.check_id !== checkID) {
      throw invalidHistoryResponse(
        "incorrect check identity",
      );
    }

    if (seen.has(result.id)) {
      throw invalidHistoryResponse(
        "duplicate execution identity",
      );
    }

    const sequence = BigInt(
      result.sequence,
    );

    if (
      previous !== null &&
      sequence >= previous
    ) {
      throw invalidHistoryResponse(
        "publication sequence is not strictly descending",
      );
    }

    seen.add(result.id);
    previous = sequence;
  }

  if (
    seen.size >
      MAX_MONITORING_HISTORY_RESULTS
  ) {
    throw invalidHistoryResponse(
      "history retention limit exceeded",
    );
  }

  if (page.next_cursor !== null) {
    if (
      page.results.length !==
      MONITORING_HISTORY_PAGE_SIZE
    ) {
      throw invalidHistoryResponse(
        "incomplete continuation page",
      );
    }

    if (
      parameter.seenCursors.includes(
        page.next_cursor,
      )
    ) {
      throw invalidHistoryResponse(
        "repeated continuation cursor",
      );
    }

    if (
      seen.size >=
      MAX_MONITORING_HISTORY_RESULTS
    ) {
      throw invalidHistoryResponse(
        "continuation exceeds history retention limit",
      );
    }
  }
}


function nextMonitoringHistoryPage(
  page: MonitoringHistoryResponse,
  parameter: MonitoringHistoryPageParam,
): MonitoringHistoryPageParam | undefined {
  if (page.next_cursor === null) {
    return undefined;
  }

  const last = page.results.at(-1);

  // The response validator requires a complete
  // nonempty page whenever a cursor is present.
  if (last === undefined) {
    return undefined;
  }

  return {
    cursor: page.next_cursor,

    beforeSequence: last.sequence,

    seenResultIDs: [
      ...parameter.seenResultIDs,

      ...page.results.map(
        (result) => result.id,
      ),
    ],

    seenCursors: [
      ...parameter.seenCursors,
      page.next_cursor,
    ],
  };
}

/**
 * Retrieve retained execution history using opaque
 * appliance-issued continuation cursors.
 *
 * Historical results may belong to earlier check
 * revisions and must not be used to independently
 * calculate current health.
 */
export function useMonitoringHistory(
  checkID: MonitoringCheckID,
  enabled = true,
) {
  return useInfiniteQuery({
    queryKey: monitoringKeys.history(checkID),

    initialPageParam: initialHistoryPage,

    queryFn: async ({
      pageParam,
      signal,
    }) => {
      const query: MonitoringHistoryQuery = {
        limit: MONITORING_HISTORY_PAGE_SIZE,

        ...(pageParam.cursor !== null
          ? { cursor: pageParam.cursor }
          : {}),
      };

      const page =
        await api.getMonitoringHistory(
          checkID,
          query,
          { signal },
        );

      validateHistoryContinuation(
        page,
        checkID,
        pageParam,
      );

      return page;
    },

    getNextPageParam: (
      lastPage,
      _allPages,
      lastPageParam,
    ) =>
      nextMonitoringHistoryPage(
        lastPage,
        lastPageParam,
      ),

    enabled:
      enabled &&
      isMonitoringCheckID(checkID),

    staleTime: 30_000,

    // Do not repeatedly retrieve every loaded
    // historical page during status polling.
    refetchInterval: false,

    refetchOnWindowFocus: false,
    refetchOnReconnect: false,

    retry: false,
  });
}
