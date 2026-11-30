import { useQuery } from "@tanstack/react-query";

import type {
  EnrollmentID,
  EnrollmentQuery,
} from "@rackos/api-client";

import { api } from "../app/services";

export const enrollmentKeys = {
  all: ["enrollments"] as const,

  lists: ["enrollments", "list"] as const,

  list: (query: EnrollmentQuery) =>
    ["enrollments", "list", query] as const,

  details: ["enrollments", "detail"] as const,

  detail: (enrollmentID: EnrollmentID) =>
    ["enrollments", "detail", enrollmentID] as const,
};

export function useEnrollments(
  query: EnrollmentQuery = {},
) {
  const requested = { ...query };

  return useQuery({
    queryKey: enrollmentKeys.list(requested),

    queryFn: ({ signal }) =>
      api.getEnrollments(requested, { signal }),

    refetchInterval: 15_000,
  });
}

export function useEnrollment(
  enrollmentID: EnrollmentID,
) {
  return useQuery({
    queryKey: enrollmentKeys.detail(enrollmentID),

    queryFn: ({ signal }) =>
      api.getEnrollment(enrollmentID, { signal }),

    // Decision eligibility requires an
    // authoritative read after each route mount.
    refetchOnMount: "always",

    // Let each refresh settle independently.
    // Polling, reconnect and explicit refresh
    // provide subsequent read opportunities.
    retry: false,

    refetchInterval: 5_000,
  });
}