import { useEffect } from "react";

import {
  useQueryClient,
} from "@tanstack/react-query";

import type {
  MonitoringCheckStatus,
} from "@rackos/api-client";

import {
  History,
} from "lucide-react";

import {
  PageState,
} from "../../components/PageState";

import {
  RefreshButton,
} from "../../components/RefreshButton";

import {
  QueryFailureNotice,
} from "../../components/StatusNotice";

import {
  monitoringKeys,
  useMonitoringHistory,
  MAX_MONITORING_HISTORY_RESULTS,
} from "../../hooks/useMonitoring";

import {
  isMonitoringNotFound,
  monitoringResultLabels,
} from "./monitoringPresentation";

interface MonitoringHistoryProps {
  check: MonitoringCheckStatus;

  ready: boolean;
}

export function MonitoringHistory({
  check,
  ready,
}: MonitoringHistoryProps) {
const queryClient =
  useQueryClient();

const history =
  useMonitoringHistory(
    check.id,
    ready,
  );

/**
 * An active history observer may recreate its
 * query after mutation recovery removes it.
 *
 * Perform final cleanup when the observer
 * unmounts following authoritative deletion.
 */
useEffect(() => {
  const checkID = check.id;

  return () => {
    const detailState =
      queryClient.getQueryState(
        monitoringKeys.detail(checkID),
      );

    if (
      isMonitoringNotFound(
        detailState?.error,
      )
    ) {
      queryClient.removeQueries({
        queryKey:
          monitoringKeys.history(checkID),

        exact: true,
      });
    }
  };
}, [queryClient, check.id]);

  const results =
    history.data?.pages.flatMap(
      (page) => page.results,
    ) ?? [];

  const notFound =
    isMonitoringNotFound(
      history.error,
    );

  const hasData =
    history.data !== undefined;

  const canLoadMore =
    ready &&
    !notFound &&
    history.hasNextPage &&
    !history.isFetching &&
    !history.isPaused &&
    (
      !history.isError ||
      history.isFetchNextPageError
    );

  function loadMore(): void {
    if (!canLoadMore) {
      return;
    }

    void history.fetchNextPage({
      cancelRefetch: false,
    });
  }

  return (
    <section
      aria-labelledby="monitoring-history-heading"
      className="mt-6 min-w-0 rounded-xl border border-rack-border bg-rack-surface"
    >
      <header className="flex flex-wrap items-start justify-between gap-4 p-5 sm:p-6">
        <div>
          <h2
            id="monitoring-history-heading"
            className="text-lg font-medium"
          >
            Execution history
          </h2>

          <p className="mt-2 max-w-xl text-sm leading-relaxed text-rack-muted">
            Retained executions are ordered by
            publication sequence, newest first.
            Earlier configuration revisions remain
            visible for historical reference.
          </p>
        </div>

        <RefreshButton
          label="Refresh history"

          isFetching={
            history.isFetching
          }

          isPaused={
            history.isPaused ||
            !ready
          }

          onRefresh={() => {
            if (ready) {
              void history.refetch({
                cancelRefetch: false,
              });
            }
          }}
        />
      </header>

      {notFound ? (
        <div className="px-5 pb-5">
          <PageState
            title="Execution history unavailable"
            description="The requested monitoring check no longer exists on the appliance."
            error
          />
        </div>
      ) : (
        <>
          <div className="px-5 sm:px-6">
            <QueryFailureNotice
              query={history}
              resource="monitoring execution history"
              hasData={hasData}
            />
          </div>

          {!hasData ? (
            <div className="px-5 pb-5">
              <PageState
                title={
                  !ready
                    ? "Waiting for check information"
                    : history.isPaused
                      ? "Connection paused"
                      : history.isError
                        ? "Execution history unavailable"
                        : "Loading execution history"
                }

                description="Execution history will appear after a successful appliance request."

                loading={
                  ready &&
                  history.isPending &&
                  !history.isPaused
                }

                error={history.isError}
              />
            </div>
          ) : results.length === 0 ? (
            <div className="border-t border-rack-border px-6 py-12 text-center">
              <History
                size={32}
                aria-hidden="true"
                className="mx-auto mb-4 text-rack-muted"
              />

              <p className="font-medium">
                No retained executions
              </p>

              <p className="mx-auto mt-2 max-w-md text-sm text-rack-muted">
                Results will appear after the
                appliance completes and persists
                monitoring executions.
              </p>
            </div>
          ) : (
            <div className="overflow-x-auto border-t border-rack-border">
              <table className="w-full min-w-[800px] text-left text-sm">
                <caption className="sr-only">
                  Monitoring execution history
                </caption>

                <thead className="bg-rack-background/50 text-xs text-rack-muted">
                  <tr>
                    <th scope="col" className="px-5 py-3">
                      Completed
                    </th>

                    <th scope="col" className="px-4 py-3">
                      Outcome
                    </th>

                    <th scope="col" className="px-4 py-3">
                      HTTP status
                    </th>

                    <th scope="col" className="px-4 py-3">
                      Revision
                    </th>

                    <th scope="col" className="px-4 py-3">
                      Sequence
                    </th>

                    <th scope="col" className="px-5 py-3 text-right">
                      Duration
                    </th>
                  </tr>
                </thead>

                <tbody>
                  {results.map((result) => (
                    <tr
                      key={result.id}
                      className="border-t border-rack-border"
                    >
                      <td className="whitespace-nowrap px-5 py-4">
                        <time
                          dateTime={
                            result.completed_at
                          }
                        >
                          {new Date(
                            result.completed_at,
                          ).toLocaleString()}
                        </time>
                      </td>

                      <td className="px-4 py-4">
                        {
                          monitoringResultLabels[
                            result.classification
                          ]
                        }
                      </td>

                      <td className="px-4 py-4 tabular-nums">
                        {result.http_status ?? "—"}
                      </td>

                      <td className="px-4 py-4">
                        <code className="font-mono text-xs">
                          {result.revision}
                        </code>

                        <p className="mt-1 text-xs text-rack-muted">
                          {result.revision ===
                          check.revision
                            ? "Current revision"
                            : "Other revision"}
                        </p>
                      </td>

                      <td className="px-4 py-4">
                        <code className="font-mono text-xs">
                          {result.sequence}
                        </code>
                      </td>

                      <td className="whitespace-nowrap px-5 py-4 text-right tabular-nums">
                        {result.duration_millis.toLocaleString()} ms
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <footer className="flex flex-wrap items-center justify-between gap-4 border-t border-rack-border p-5 sm:px-6">
            <div>
              <p
                role="status"
                className="text-sm text-rack-muted"
              >
                {hasData
                  ? `${results.length} retained executions loaded`
                  : "Execution history count unavailable"}
              </p>

              <p className="mt-1 text-xs text-rack-muted">
                Up to {MAX_MONITORING_HISTORY_RESULTS.toLocaleString()} retained results per check.
              </p>
            </div>

            {history.hasNextPage && (
              <button
                type="button"
                disabled={!canLoadMore}
                onClick={loadMore}
                className="min-h-11 rounded-lg border border-rack-border px-4 py-2 text-sm font-medium text-rack-accent hover:border-rack-accent disabled:cursor-not-allowed disabled:opacity-50"
              >
                {history.isFetchingNextPage
                  ? "Loading more..."
                  : history.isFetchNextPageError
                    ? "Retry loading more"
                    : "Load more executions"}
              </button>
            )}

            {hasData &&
              !history.hasNextPage &&
              results.length > 0 && (
                <p className="text-xs text-rack-muted">
                  End of retained history
                </p>
              )}
          </footer>
        </>
      )}
    </section>
  );
}
