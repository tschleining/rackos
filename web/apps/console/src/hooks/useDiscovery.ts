import {
  useQuery,
} from "@tanstack/react-query";

import {
  isDiscoveryJobID,
} from "@rackos/api-client";

import { api } from "../app/services";

export const discoveryKeys = {
  all: ["discovery"] as const,

  list: () =>
    ["discovery", "list"] as const,

  detail: (id: string) =>
    ["discovery", "detail", id] as const,
};

export function useDiscoveryJobs(
  enabled = true,
) {
  return useQuery({
    queryKey: discoveryKeys.list(),

    queryFn: ({ signal }) =>
      api.listDiscoveryJobs({ signal }),

    enabled,

    staleTime: 0,
    refetchOnMount: "always",
    refetchInterval: 3_000,
    refetchIntervalInBackground: false,
    retry: false,
  });
}

export function useDiscoveryJob(
  id: string,
  enabled = true,
) {
  return useQuery({
    queryKey: discoveryKeys.detail(id),

    queryFn: ({ signal }) =>
      api.getDiscoveryJob(
        id,
        { signal },
      ),

    enabled:
      enabled && isDiscoveryJobID(id),

    staleTime: 0,
    refetchOnMount: "always",
    refetchInterval: 3_000,
    refetchIntervalInBackground: false,
    retry: false,
  });
}