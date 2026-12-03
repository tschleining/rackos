import {
  APIError,
  type ConnectorID,
} from "@rackos/api-client";

import {
  useConnectorHistory,
} from "../../hooks/useConnectors";

import {
  RefreshButton,
} from "../../components/RefreshButton";

import {
  QueryFailureNotice,
} from "../../components/StatusNotice";

export function ConnectorHistory({
  id,
  enabled = true,
}: {
  id: ConnectorID;
  enabled?: boolean;
}) {
  const history =
    useConnectorHistory(id, enabled);

  const results =
    history.data?.results ?? [];

  const notFound =
    history.error instanceof APIError &&
    history.error.status === 404;

  return (
    <section
      aria-label="Connector collection history"
      className="min-w-0 overflow-hidden rounded-xl border border-rack-border bg-rack-surface"
    >
      <header className="flex flex-wrap items-start justify-between gap-4 p-5 sm:p-6">
        <div>
          <h3 className="text-lg font-medium">
            Collection history
          </h3>

          <p className="mt-2 text-sm text-rack-muted">
            Retained collection results, newest first.
          </p>
        </div>

        <RefreshButton
          label="Refresh history"
          isFetching={history.isFetching}
          isPaused={
            history.isPaused || !enabled
          }
          onRefresh={() => {
            if (enabled) {
              void history.refetch();
            }
          }}
        />
      </header>

      <div className="px-5 sm:px-6">
        <QueryFailureNotice
          query={history}
          resource="collection history"
          hasData={
            history.data !== undefined &&
            !notFound
          }
        />
      </div>

      {notFound ? (
        <div className="border-t border-rack-border p-6 text-center text-sm text-rack-muted">
          This connector no longer exists.
        </div>
      ) : history.data === undefined ? (
        <div className="border-t border-rack-border p-6 text-center text-sm text-rack-muted">
          {!enabled
            ? "Waiting for connector information."
            : history.isPaused
              ? "Connection paused."
              : history.isError
                ? "Collection history unavailable."
                : "Loading collection history..."}
        </div>
      ) : results.length === 0 ? (
        <div className="border-t border-rack-border p-8 text-center">
          <p className="font-medium">
            No collection results yet
          </p>

          <p className="mt-2 text-sm text-rack-muted">
            Results will appear after collection
            attempts are completed.
          </p>
        </div>
      ) : (
        <div className="max-h-[32rem] overflow-auto border-t border-rack-border">
          <table className="w-full min-w-[680px] text-left text-sm">
            <caption className="sr-only">
              Retained connector collection results
            </caption>

            <thead className="sticky top-0 bg-rack-background text-xs text-rack-muted">
              <tr>
                {[
                  "Completed",
                  "Outcome",
                  "Resources",
                  "Duration",
                  "Revision",
                ].map((label) => (
                  <th
                    key={label}
                    scope="col"
                    className="px-4 py-3 font-medium"
                  >
                    {label}
                  </th>
                ))}
              </tr>
            </thead>

            <tbody>
              {results.map((result) => (
                <tr
                  key={result.sequence}
                  className="border-t border-rack-border"
                >
                  <td className="whitespace-nowrap px-4 py-3">
                    <time
                      dateTime={result.completed_at}
                    >
                      {new Date(
                        result.completed_at,
                      ).toLocaleString()}
                    </time>
                  </td>

                  <td className="px-4 py-3">
                    <span
                      className={
                        result.classification === "success"
                          ? "capitalize text-rack-success"
                          : "capitalize text-rack-warning"
                      }
                    >
                      {result.classification.replaceAll(
                        "_",
                        " ",
                      )}
                    </span>
                  </td>

                  <td className="px-4 py-3 tabular-nums">
                    {result.resource_count ?? "—"}
                  </td>

                  <td className="whitespace-nowrap px-4 py-3 tabular-nums">
                    {result.duration_millis.toLocaleString()} ms
                  </td>

                  <td className="px-4 py-3 font-mono text-xs">
                    {result.revision}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {results.length > 0 && !notFound && (
        <footer className="border-t border-rack-border px-5 py-3 text-xs text-rack-muted">
          {results.length} retained collection results
        </footer>
      )}
    </section>
  );
}