import {
  useMemo,
  useState,
} from "react";

import type {
  ConnectorObservation,
  ConnectorResource,
  ConnectorResourceKind,
} from "@rackos/api-client";

import {
  formatBytes,
  formatCounter,
  formatPercentage,
} from "../../lib/format";

import {
  StatusNotice,
} from "../../components/StatusNotice";

type ResourceFilter =
  | "all"
  | ConnectorResourceKind;

const kindLabels: Record<
  ConnectorResourceKind,
  string
> = {
  node: "Node",
  virtual_machine: "Virtual machine",
  container: "Container",
  storage: "Storage",
};

const filters: {
  value: ResourceFilter;
  label: string;
}[] = [
  { value: "all", label: "All resources" },
  { value: "node", label: "Nodes" },
  { value: "virtual_machine", label: "Virtual machines" },
  { value: "container", label: "Containers" },
  { value: "storage", label: "Storage" },
];

const inputClass =
  "min-h-10 rounded-lg border border-rack-border bg-rack-background px-3 py-2 text-sm text-rack-primary";

const cellClass =
  "px-4 py-4 align-top";

function formatUptime(
  value: string | null,
): string {
  if (value === null) {
    return "—";
  }

  const seconds = BigInt(value);

  const days = seconds / 86400n;
  const hours = (seconds % 86400n) / 3600n;
  const minutes = (seconds % 3600n) / 60n;

  if (days > 0n) {
    return `${days}d ${hours}h`;
  }

  if (hours > 0n) {
    return `${hours}h ${minutes}m`;
  }

  if (minutes > 0n) {
    return `${minutes}m`;
  }

  return `${seconds}s`;
}

function ResourceState({
  state,
}: {
  state: ConnectorResource["state"];
}) {
  const healthy =
    state === "online" ||
    state === "running" ||
    state === "available";

  const unavailable =
    state === "offline" ||
    state === "unavailable";

  const color = healthy
    ? "bg-rack-success/10 text-rack-success"
    : unavailable
      ? "bg-rack-danger/10 text-rack-danger"
      : "bg-rack-background text-rack-muted";

  return (
    <span
      className={`inline-flex rounded-md px-2 py-1 text-xs font-medium capitalize ${color}`}
    >
      {state}
    </span>
  );
}

function Capacity({
  used,
  total,
}: {
  used: string | null;
  total: string | null;
}) {
  const percentage =
    used !== null &&
    total !== null &&
    BigInt(total) > 0n
      ? Number(
          (BigInt(used) * 10000n) /
          BigInt(total),
        ) / 100
      : null;

  if (used === null && total === null) {
    return (
      <span className="text-rack-muted">
        —
      </span>
    );
  }

  return (
    <div className="min-w-32">
      <p className="whitespace-nowrap text-xs tabular-nums">
        {used === null
          ? "Unknown"
          : formatBytes(used)}

        {" / "}

        {total === null
          ? "Unknown"
          : formatBytes(total)}
      </p>

      {percentage !== null && (
        <>
          <div
            aria-hidden="true"
            className="mt-2 h-1.5 overflow-hidden rounded-full bg-rack-background"
          >
            <div
              className={
                percentage >= 90
                  ? "h-full rounded-full bg-rack-warning"
                  : "h-full rounded-full bg-rack-accent"
              }
              style={{
                width: `${Math.min(100, percentage)}%`,
              }}
            />
          </div>

          <p className="mt-1 text-xs tabular-nums text-rack-muted">
            {formatPercentage(percentage)}
          </p>
        </>
      )}
    </div>
  );
}

function ResourceRow({
  resource,
}: {
  resource: ConnectorResource;
}) {
  const measurements =
    resource.measurements;

  return (
    <tr className="border-t border-rack-border hover:bg-rack-background/40">
      <td className={`${cellClass} max-w-56`}>
        <p className="break-all font-medium">
          <bdi>{resource.name}</bdi>
        </p>

        <p className="mt-1 break-all font-mono text-xs text-rack-muted">
          {resource.external_id}
        </p>
      </td>

      <td className={cellClass}>
        <p>
          {kindLabels[resource.kind]}
        </p>

        {resource.kind === "storage" &&
          resource.shared_storage !== null && (
          <p className="mt-1 text-xs text-rack-muted">
            {resource.shared_storage
              ? "Shared"
              : "Non-shared"}
          </p>
        )}
      </td>

      <td className={cellClass}>
        <ResourceState
          state={resource.state}
        />
      </td>

      <td className={`${cellClass} break-all`}>
        {resource.node_id || "—"}
      </td>

      <td className={cellClass}>
        <p className="whitespace-nowrap tabular-nums">
          {
            measurements.cpu_utilization === null
              ? "—"
              : formatPercentage(
                  measurements.cpu_utilization * 100,
                )
          }
        </p>

        {measurements.cpu_count !== null && (
          <p className="mt-1 whitespace-nowrap text-xs text-rack-muted">
            {formatCounter(measurements.cpu_count)}
            {" CPUs"}
          </p>
        )}
      </td>

      <td className={cellClass}>
        <Capacity
          used={measurements.memory_used_bytes}
          total={measurements.memory_total_bytes}
        />
      </td>

      <td className={cellClass}>
        <Capacity
          used={measurements.disk_used_bytes}
          total={measurements.disk_total_bytes}
        />
      </td>

      <td className={`${cellClass} whitespace-nowrap`}>
        {formatUptime(
          measurements.uptime_seconds,
        )}
      </td>
    </tr>
  );
}

export function ConnectorResources({
  connector,
  outdated = false,
}: {
  connector: ConnectorObservation;
  outdated?: boolean;
}) {
  const [filter, setFilter] =
    useState<ResourceFilter>("all");

  const [search, setSearch] =
    useState("");

  const snapshot = connector.snapshot;

  const visible = useMemo(() => {
    const term =
      search.trim().toLowerCase();

    return (snapshot?.resources ?? []).filter(
      (resource) =>
        (
          filter === "all" ||
          resource.kind === filter
        ) &&
        (
          term === "" ||
          resource.name
            .toLowerCase()
            .includes(term) ||
          resource.external_id
            .toLowerCase()
            .includes(term) ||
          resource.node_id
            .toLowerCase()
            .includes(term)
        ),
    );
  }, [snapshot, filter, search]);

  return (
    <section
      aria-label="Connector resources"
      className="min-w-0 overflow-hidden rounded-xl border border-rack-border bg-rack-surface"
    >
      <header className="p-5 sm:p-6">
        <h3 className="text-lg font-medium">
          Resources
        </h3>

        <p className="mt-2 text-sm text-rack-muted">
          Infrastructure observed by this connector.
          Collection is read-only.
        </p>
      </header>

      {snapshot === null ? (
        <div className="border-t border-rack-border p-8 text-center">
          <p className="font-medium">
            No resource snapshot
          </p>

          <p className="mt-2 text-sm text-rack-muted">
            Resources will appear after the first
            successful collection.
          </p>
        </div>
      ) : (
        <>
          <div className="px-5 sm:px-6">
            {(outdated ||
              connector.freshness !== "fresh") && (
              <StatusNotice tone="warning">
                Showing last known resources.
                {" "}
                {outdated
                  ? "The appliance information could not be refreshed."
                  : connector.freshness === "inactive"
                    ? "Collection is disabled."
                    : "This snapshot is not current."}
              </StatusNotice>
            )}

            <p className="mb-4 text-xs text-rack-muted">
              Last successful collection:{" "}

              <time
                dateTime={
                  snapshot.collection.completed_at
                }
              >
                {new Date(
                  snapshot.collection.completed_at,
                ).toLocaleString()}
              </time>
            </p>

            <div className="mb-5 grid grid-cols-2 gap-3 sm:grid-cols-4">
              {filters.slice(1).map(({ value, label }) => (
                <button
                  key={value}
                  type="button"
                  aria-pressed={filter === value}
                  onClick={() => {
                    setFilter(
                      filter === value
                        ? "all"
                        : value,
                    );
                  }}
                  className={[
                    "rounded-lg border p-3 text-left",
                    filter === value
                      ? "border-rack-accent bg-rack-accent/10"
                      : "border-rack-border bg-rack-background",
                  ].join(" ")}
                >
                  <p className="text-xs text-rack-muted">
                    {label}
                  </p>

                  <p className="mt-1 text-2xl font-semibold tabular-nums">
                    {
                      snapshot.resources.filter(
                        (resource) =>
                          resource.kind === value,
                      ).length
                    }
                  </p>
                </button>
              ))}
            </div>

            <div className="mb-5 flex flex-wrap gap-3">
              <input
                type="search"
                aria-label="Search resources"
                placeholder="Search resources..."
                value={search}
                onChange={(event) => {
                  setSearch(event.target.value);
                }}
                className={`${inputClass} min-w-40 flex-1`}
              />

              <select
                aria-label="Resource type"
                value={filter}
                onChange={(event) => {
                  setFilter(
                    event.target.value as ResourceFilter,
                  );
                }}
                className={inputClass}
              >
                {filters.map(({ value, label }) => (
                  <option
                    key={value}
                    value={value}
                  >
                    {label}
                  </option>
                ))}
              </select>
            </div>

            <p className="mb-3 text-xs text-rack-muted">
              Showing {visible.length} of{" "}
              {snapshot.resources.length} resources
            </p>
          </div>

          {visible.length === 0 ? (
            <div className="border-t border-rack-border p-8 text-center text-sm text-rack-muted">
              {snapshot.resources.length === 0
                ? "The last successful collection returned no resources."
                : "No resources match the current filters."}
            </div>
          ) : (
            <div className="overflow-x-auto border-t border-rack-border">
              <table className="w-full min-w-[1000px] text-left text-sm">
                <caption className="sr-only">
                  Collected infrastructure resources
                </caption>

                <thead className="bg-rack-background/50 text-xs text-rack-muted">
                  <tr>
                    {[
                      "Resource",
                      "Type",
                      "State",
                      "Node",
                      "CPU",
                      "Memory",
                      "Disk",
                      "Uptime",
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
                  {visible.map((resource) => (
                    <ResourceRow
                      key={`${resource.kind}:${resource.external_id}`}
                      resource={resource}
                    />
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </section>
  );
}