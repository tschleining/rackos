
import {
  useMemo,
  useState,
} from "react";

import { Link } from "react-router";

import {
  Activity,
  CircleAlert,
  CircleCheck,
  Pause,
  Plus,
  Search,
  TriangleAlert,
} from "lucide-react";

import type {
  MonitoringCheckStatus,
} from "@rackos/api-client";

import {
  PageHeader,
} from "../components/PageHeader";

import {
  PageState,
} from "../components/PageState";

import {
  RefreshButton,
} from "../components/RefreshButton";

import {
  QueryFailureNotice,
  StatusNotice,
} from "../components/StatusNotice";

import {
  DeviceStatCard,
} from "../features/dashboard/DeviceStatCard";

import {
  MonitoringHealthBadge,
} from "../features/monitoring/MonitoringHealthBadge";

import {
  monitoringDestination,
  monitoringResultLabels,
  selectMonitoringChecks,
  type MonitoringHealthFilter,
} from "../features/monitoring/monitoringPresentation";

import {
  MONITORING_LIST_REFRESH_MS,
  useMonitoringChecks,
} from "../hooks/useMonitoring";

import {
  requiresCreationReview,
  useMonitoringMutation,
} from "../features/monitoring/MonitoringMutationProvider";

const healthFilters: {
  value: MonitoringHealthFilter;
  label: string;
}[] = [
  {
    value: "all",
    label: "All states",
  },
  {
    value: "healthy",
    label: "Healthy",
  },
  {
    value: "unhealthy",
    label: "Unhealthy",
  },
  {
    value: "unknown",
    label: "Unknown",
  },
  {
    value: "disabled",
    label: "Disabled",
  },
];

const inputClass = [
  "min-h-11 w-full rounded-lg",
  "border border-rack-border bg-rack-background",
  "px-3 py-2 text-sm text-rack-primary",
  "placeholder:text-rack-muted",
].join(" ");

function LatestExecution({
  check,
}: {
  check: MonitoringCheckStatus;
}) {
  const result = check.latest_result;

  if (result === null) {
    return (
      <span className="text-rack-muted">
        No current result
      </span>
    );
  }

  return (
    <div>
      <p className="font-medium">
        {
          monitoringResultLabels[
            result.classification
          ]
        }
      </p>

      {result.http_status !== null && (
        <p className="mt-1 text-xs text-rack-muted">
          HTTP {result.http_status}
        </p>
      )}

      <time
        dateTime={result.completed_at}
        className="mt-1 block text-xs text-rack-muted"
      >
        {new Date(
          result.completed_at,
        ).toLocaleString()}
      </time>
    </div>
  );
}

function MonitoringTable({
  checks,
}: {
  checks: MonitoringCheckStatus[];
}) {
  return (
    <div className="overflow-x-auto border-t border-rack-border">
      <table className="w-full min-w-[880px] text-left text-sm">
        <caption className="sr-only">
          Appliance-native monitoring checks
        </caption>

        <thead className="bg-rack-background/50 text-xs text-rack-muted">
          <tr>
            <th
              scope="col"
              className="px-5 py-3 font-medium"
            >
              Check
            </th>

            <th
              scope="col"
              className="px-4 py-3 font-medium"
            >
              Destination
            </th>

            <th
              scope="col"
              className="px-4 py-3 font-medium"
            >
              Health
            </th>

            <th
              scope="col"
              className="px-4 py-3 font-medium"
            >
              Interval
            </th>

            <th
              scope="col"
              className="px-4 py-3 font-medium"
            >
              Latest execution
            </th>

            <th
              scope="col"
              className="px-5 py-3 text-right font-medium"
            >
              Duration
            </th>
          </tr>
        </thead>

        <tbody>
          {checks.map((check) => (
            <tr
              key={check.id}
              className="border-t border-rack-border hover:bg-rack-background/40"
            >
              <td className="max-w-56 px-5 py-4 align-top">
              <Link
                to={`/monitoring/${check.id}`}
                className="break-all font-medium text-rack-accent hover:underline"
              >
                <bdi dir="auto">
                  {check.name}
                </bdi>
              </Link>

                <p className="mt-1 text-xs font-medium uppercase tracking-wide text-rack-muted">
                  {check.type}
                </p>
              </td>

              <td className="max-w-72 px-4 py-4 align-top">
                <code
                  dir="ltr"
                  className="block break-all font-mono text-xs"
                >
                  {monitoringDestination(
                    check,
                  )}
                </code>

                {check.server_name !== "" && (
                  <p className="mt-1 break-all text-xs text-rack-muted">
                    TLS identity:{" "}

                    <bdi dir="ltr">
                      {check.server_name}
                    </bdi>
                  </p>
                )}
              </td>

              <td className="px-4 py-4 align-top">
                <MonitoringHealthBadge
                  state={check.state}
                />
              </td>

              <td className="whitespace-nowrap px-4 py-4 align-top">
                <p className="tabular-nums">
                  {check.interval_seconds} s
                </p>

                <p className="mt-1 text-xs text-rack-muted">
                  {check.timeout_seconds} s timeout
                </p>
              </td>

              <td className="px-4 py-4 align-top">
                <LatestExecution
                  check={check}
                />
              </td>

              <td className="whitespace-nowrap px-5 py-4 text-right align-top tabular-nums">
                {check.latest_result === null
                  ? "—"
                  : `${check.latest_result.duration_millis.toLocaleString()} ms`}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function MonitoringPage() {
  const monitoring =
    useMonitoringChecks();

  const mutation =
  useMonitoringMutation();

  const [search, setSearch] =
    useState("");

  const [filter, setFilter] =
    useState<MonitoringHealthFilter>(
      "all",
    );

  const data = monitoring.data;

  const creationReview =
  requiresCreationReview(
    mutation.outcome,
  );

const completeCollectionVisible =
  search.trim() === "" &&
  filter === "all";

const canAcknowledgeCreation =
  creationReview &&
  !mutation.busy &&
  !mutation.needsRefresh &&
  monitoring.isSuccess &&
  !monitoring.isFetching &&
  !monitoring.isPaused &&
  !monitoring.isStale &&
  data !== undefined &&
  completeCollectionVisible;

  const healthy = data?.checks.filter(
    (check) =>
      check.state === "healthy",
  ).length;

  const unhealthy = data?.checks.filter(
    (check) =>
      check.state === "unhealthy",
  ).length;

  const unknown = data?.checks.filter(
    (check) =>
      check.state === "unknown",
  ).length;

  const disabled = data?.checks.filter(
    (check) =>
      check.state === "disabled",
  ).length;

  const visibleChecks = useMemo(
    () =>
      selectMonitoringChecks(
        data?.checks ?? [],
        search,
        filter,
      ),

    [data, search, filter],
  );

  function clearFilters(): void {
    setSearch("");
    setFilter("all");
  }

  return (
    <>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <PageHeader
          title="Monitoring"
          description="Monitor infrastructure using appliance-native TCP, HTTP, and verified HTTPS health checks."
        />

          <div className="flex flex-wrap items-center gap-3">
            <RefreshButton
              isFetching={
                monitoring.isFetching
              }

              isPaused={
                monitoring.isPaused
              }

              onRefresh={() => {
                void monitoring.refetch();
              }}
            />

            <Link
              to="/monitoring/new"
              className="inline-flex min-h-11 items-center gap-2 rounded-lg bg-rack-accent px-4 py-2 text-sm font-semibold text-rack-background hover:brightness-110"
            >
              <Plus
                size={17}
                aria-hidden="true"
              />

              Create check
            </Link>
          </div>
      </div>

      <QueryFailureNotice
        query={monitoring}
        resource="monitoring checks"
        hasData={data !== undefined}
      />

      <div
        role="region"
        aria-label="Monitoring health summary"
        className="grid grid-cols-2 gap-4 lg:grid-cols-3 2xl:grid-cols-5"
      >
        <DeviceStatCard
          label="Total checks"
          value={data?.total}
          description="All configured health checks"
          icon={Activity}
        />

        <DeviceStatCard
          label="Healthy"
          value={healthy}
          description="Current successful health"
          icon={CircleCheck}
          tone="success"
        />

        <DeviceStatCard
          label="Unhealthy"
          value={unhealthy}
          description="Current execution failures"
          icon={CircleAlert}
          tone="danger"
        />

        <DeviceStatCard
          label="Unknown"
          value={unknown}
          description="Health cannot be established"
          icon={TriangleAlert}
        />

        <DeviceStatCard
          label="Disabled"
          value={disabled}
          description="Execution disabled by an administrator"
          icon={Pause}
        />
      </div>

      <section
        aria-labelledby="monitoring-checks-heading"
        className="mt-6 min-w-0 rounded-xl border border-rack-border bg-rack-surface"
      >
        <div className="p-5 sm:p-6">
          <h2
            id="monitoring-checks-heading"
            className="text-lg font-medium"
          >
            Health checks
          </h2>

          <p className="mt-1 text-sm text-rack-muted">
            Health is evaluated by the appliance
            independently of registered agents.
          </p>

          <div className="mt-5 grid gap-4 sm:grid-cols-[minmax(0,1fr)_12rem_auto] sm:items-end">
            <div className="min-w-0">
              <label
                htmlFor="monitoring-search"
                className="mb-2 block text-xs font-medium text-rack-muted"
              >
                Search checks
              </label>

              <input
                id="monitoring-search"
                type="search"
                value={search}
                placeholder="Name, address, or protocol"
                onChange={(event) => {
                  setSearch(
                    event.target.value,
                  );
                }}
                className={inputClass}
              />
            </div>

            <div>
              <label
                htmlFor="monitoring-state-filter"
                className="mb-2 block text-xs font-medium text-rack-muted"
              >
                Health state
              </label>

              <select
                id="monitoring-state-filter"
                value={filter}
                onChange={(event) => {
                  setFilter(
                    event.target.value as
                      MonitoringHealthFilter,
                  );
                }}
                className={inputClass}
              >
                {healthFilters.map(
                  (option) => (
                    <option
                      key={option.value}
                      value={option.value}
                    >
                      {option.label}
                    </option>
                  ),
                )}
              </select>
            </div>

            <button
              type="button"

              disabled={
                search === "" &&
                filter === "all"
              }

              onClick={clearFilters}

              className="min-h-11 rounded-lg border border-rack-border px-4 py-2 text-sm font-medium text-rack-muted hover:border-rack-accent hover:text-rack-primary disabled:cursor-not-allowed disabled:opacity-50"
            >
              Clear filters
            </button>
          </div>
        </div>

        {data === undefined ? (
          <div className="border-t border-rack-border p-5">
            <PageState
              title={
                monitoring.isPaused
                  ? "Connection paused"
                  : monitoring.isError
                    ? "Monitoring information unavailable"
                    : "Loading monitoring checks"
              }

              description="Monitoring information will appear after a successful appliance request."

              loading={
                monitoring.isPending &&
                !monitoring.isPaused
              }

              error={monitoring.isError}
            />
          </div>
        ) : data.checks.length === 0 ? (
          <div className="border-t border-rack-border px-6 py-14 text-center">
            <Activity
              size={36}
              aria-hidden="true"
              className="mx-auto mb-4 text-rack-muted"
            />

            <p className="font-medium">
              No configured health checks
            </p>

            <p className="mx-auto mt-2 max-w-md text-sm leading-relaxed text-rack-muted">
              No appliance-native monitoring checks
              have been configured.

              Create a check to begin configuring
              appliance-native infrastructure monitoring.
            </p>
          </div>
        ) : visibleChecks.length === 0 ? (
          <div className="border-t border-rack-border px-6 py-14 text-center">
            <Search
              size={36}
              aria-hidden="true"
              className="mx-auto mb-4 text-rack-muted"
            />

            <p className="font-medium">
              No matching health checks
            </p>

            <p className="mt-2 text-sm text-rack-muted">
              Adjust your search or health filter.
            </p>
          </div>
        ) : (
          <MonitoringTable
            checks={visibleChecks}
          />
        )}

        <footer className="flex flex-wrap items-center justify-between gap-3 border-t border-rack-border px-5 py-4 text-xs text-rack-muted sm:px-6">
          <p role="status">
            {data
              ? `Showing ${visibleChecks.length} of ${data.total} checks`
              : "Monitoring check count unavailable"}
          </p>

          {data && (
            <p>
              Execution times use your browser's
              local timezone.
            </p>
          )}
        </footer>
      </section>


{creationReview && (
  <div className="mt-6">
    <StatusNotice tone="warning">
      <p className="font-medium">
        Creation outcome requires review
      </p>

      <p className="mt-2">
        A previous creation request may have
        committed on the appliance.

        Review the complete monitoring
        collection before attempting another
        administrative operation.
      </p>

      {!completeCollectionVisible && (
        <p className="mt-2">
          Clear all search and health filters
          before acknowledging the collection.
        </p>
      )}

      {(
        !monitoring.isSuccess ||
        monitoring.isFetching ||
        monitoring.isPaused ||
        monitoring.isStale
      ) && (
        <p className="mt-2">
          A current, successfully retrieved
          monitoring collection is required.
          Refresh the collection if necessary.
        </p>
      )}

      <button
        type="button"

        disabled={!canAcknowledgeCreation}

        onClick={() => {
          if (canAcknowledgeCreation) {
            mutation.acknowledgeCreationReview();
          }
        }}

        className="mt-4 min-h-11 rounded-lg border border-rack-warning/50 px-4 py-2 text-sm font-medium text-rack-warning hover:border-rack-warning disabled:cursor-not-allowed disabled:opacity-50"
      >
        I reviewed the checks
      </button>
    </StatusNotice>
  </div>
)}


      <footer className="mt-6 flex flex-wrap items-center justify-between gap-2 text-xs text-rack-muted">
        <p>
          Automatically refreshes every{" "}
          {MONITORING_LIST_REFRESH_MS / 1000}{" "}
          seconds while the console is active.
        </p>

        {monitoring.dataUpdatedAt > 0 && (
          <p>
            Last successful refresh:{" "}

            <time
              dateTime={new Date(
                monitoring.dataUpdatedAt,
              ).toISOString()}
            >
              {new Date(
                monitoring.dataUpdatedAt,
              ).toLocaleString()}
            </time>
          </p>
        )}
      </footer>
    </>
  );
}
