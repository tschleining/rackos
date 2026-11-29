import {
  QueryClient,
} from "@tanstack/react-query";

import {
  APIError,
  RackOSAPIClient,
} from "@rackos/api-client";

type UnauthorizedCapture =
  () => (() => void) | undefined;

interface UnauthorizedBinding {
  capture: UnauthorizedCapture;
}

let unauthorizedBinding:
  UnauthorizedBinding | null = null;

/**
 * Connect the management API client to the
 * currently mounted authentication boundary.
 */
export function bindManagementUnauthorized(
  capture: UnauthorizedCapture,
): () => void {
  const binding: UnauthorizedBinding = {
    capture,
  };

  unauthorizedBinding = binding;

  return () => {
    // An obsolete cleanup must not remove
    // a newer authentication binding.
    if (unauthorizedBinding === binding) {
      unauthorizedBinding = null;
    }
  };
}

export function captureManagementUnauthorized():
  (() => void) | undefined {
  return unauthorizedBinding?.capture();
}

/**
 * All RackOS console management requests use
 * the authenticated same-origin API client.
 *
 * There is no unauthenticated console mode.
 */
export const api = new RackOSAPIClient({
  authenticatedManagement: true,

  captureManagementUnauthorized,
});

/**
 * Create an independent management query cache.
 *
 * Authenticated application instances must
 * never reuse another session's query cache.
 */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 10_000,
        gcTime: 5 * 60_000,

        refetchOnWindowFocus: true,
        refetchOnReconnect: true,
        refetchIntervalInBackground: false,

        retry: (failureCount, error) => {
          if (failureCount >= 1) {
            return false;
          }

          if (!(error instanceof APIError)) {
            return false;
          }

          if (
            error.kind === "network" ||
            error.kind === "timeout"
          ) {
            return true;
          }

          return (
            error.kind === "http" &&
            (
              error.status === 502 ||
              error.status === 503 ||
              error.status === 504
            )
          );
        },

        retryDelay: 1_000,
      },

      mutations: {
        retry: false,
      },
    },
  });
}