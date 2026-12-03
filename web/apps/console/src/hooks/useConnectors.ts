import {
  useQuery,
} from "@tanstack/react-query";

import {
  isConnectorID,
  type ConnectorID,
} from "@rackos/api-client";

import { api } from "../app/services";

export const CONNECTOR_LIST_REFRESH_MS = 15_000;
export const CONNECTOR_DETAIL_REFRESH_MS = 5_000;
export const CONNECTOR_HISTORY_REFRESH_MS = 15_000;

export const connectorKeys = {
  all: ["connectors"] as const,

  lists: ["connectors", "list"] as const,

  list: () =>
    ["connectors", "list"] as const,

  details: ["connectors", "detail"] as const,

  detail: (id: ConnectorID) =>
    ["connectors", "detail", id] as const,

  histories: ["connectors", "history"] as const,

  history: (id: ConnectorID) =>
    ["connectors", "history", id] as const,
};

export function useConnectors() {
  return useQuery({
    queryKey: connectorKeys.list(),

    queryFn: ({ signal }) =>
      api.listConnectors({ signal }),

    staleTime: 10_000,

    refetchInterval:
      CONNECTOR_LIST_REFRESH_MS,

    refetchIntervalInBackground: false,
    retry: false,
  });
}

export function useConnector(
  id: ConnectorID,
  enabled = true,
) {
  return useQuery({
    queryKey: connectorKeys.detail(id),

    queryFn: ({ signal }) =>
      api.getConnector(id, { signal }),

    enabled:
      enabled && isConnectorID(id),

    staleTime: 0,

    refetchOnMount: "always",

    refetchInterval:
      CONNECTOR_DETAIL_REFRESH_MS,

    refetchIntervalInBackground: false,
    retry: false,
  });
}

export function useConnectorHistory(
  id: ConnectorID,
  enabled = true,
) {
  return useQuery({
    queryKey: connectorKeys.history(id),

    queryFn: ({ signal }) =>
      api.getConnectorHistory(id, { signal }),

    enabled:
      enabled && isConnectorID(id),

    staleTime: 10_000,

    refetchInterval:
      CONNECTOR_HISTORY_REFRESH_MS,

    refetchIntervalInBackground: false,
    retry: false,
  });
}