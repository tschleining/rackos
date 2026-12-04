import { useState } from "react";

import type {
  DiscoveryResult,
  DiscoveryProbeState,
} from "@rackos/api-client";

const probePorts = [
  22, 80, 443, 445, 3389, 8006,
];

const probeLabels: Record<
  DiscoveryProbeState,
  string
> = {
  open: "Open",
  refused: "Refused",
  timeout: "Timeout",
  network_failure: "Network failure",
  policy_denied: "Policy denied",
  internal_failure: "Internal failure",
};

function ProbeStatus({
  state,
}: {
  state?: DiscoveryProbeState;
}) {
  const color =
    state === "open"
      ? "text-rack-success"
      : state === "policy_denied" ||
          state === "internal_failure"
        ? "text-rack-warning"
        : "text-rack-muted";

  return (
    <span className={`text-xs ${color}`}>
      {state === undefined
        ? "Not probed"
        : probeLabels[state]}
    </span>
  );
}

export function DiscoveryResults({
  result,
}: {
  result: DiscoveryResult;
}) {
  const [showAll, setShowAll] =
    useState(false);

  const [search, setSearch] =
    useState("");

  const observed = result.hosts.filter(
    (host) => host.observed,
  );

  const openPorts = result.hosts.reduce(
    (count, host) =>
      count +
      host.ports.filter(
        (probe) => probe.state === "open",
      ).length,
    0,
  );

  const visible = (
    showAll ? result.hosts : observed
  ).filter(
    (host) => host.address.includes(
      search.trim(),
    ),
  );

  const stats = [
    {
      label: "Target addresses",
      value: result.hosts.length,
    },
    {
      label: "Responding addresses",
      value: observed.length,
    },
    {
      label: "Open TCP ports",
      value: openPorts,
    },
  ];

  return (
    <section
      aria-label="Discovery results"
      className="min-w-0 overflow-hidden rounded-xl border border-rack-border bg-rack-surface"
    >
      <header className="p-5 sm:p-6">
        <h3 className="text-lg font-medium">
          Discovery results
        </h3>

        <p className="mt-2 text-sm text-rack-muted">
          Historical observations from{" "}

          <time dateTime={result.completed_at}>
            {new Date(
              result.completed_at,
            ).toLocaleString()}
          </time>
        </p>

        <div className="mt-5 grid gap-3 sm:grid-cols-3">
          {stats.map(({ label, value }) => (
            <div
              key={label}
              className="rounded-lg border border-rack-border bg-rack-background p-4"
            >
              <p className="text-xs text-rack-muted">
                {label}
              </p>

              <p className="mt-2 text-2xl font-semibold tabular-nums">
                {value}
              </p>
            </div>
          ))}
        </div>

        <p className="mt-4 text-xs leading-relaxed text-rack-muted">
          A successful or refused TCP connection
          indicates a response. These observations
          do not establish device identity or
          confirm that a device is currently online.
          Unresponsive addresses may contain devices.
        </p>

        <div className="mt-5 flex flex-wrap items-center gap-4">
          <input
            type="search"
            aria-label="Search IP addresses"
            placeholder="Search IP addresses..."
            value={search}
            onChange={(event) => {
              setSearch(event.target.value);
            }}
            className="min-h-10 min-w-40 flex-1 rounded-lg border border-rack-border bg-rack-background px-3 text-sm"
          />

          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={showAll}
              onChange={(event) => {
                setShowAll(event.target.checked);
              }}
            />

            Show all addresses
          </label>
        </div>

        <p className="mt-3 text-xs text-rack-muted">
          Showing {visible.length} of{" "}
          {result.hosts.length} target addresses
        </p>
      </header>

      {visible.length === 0 ? (
        <div className="border-t border-rack-border p-8 text-center text-sm text-rack-muted">
          {search.trim() !== ""
            ? "No matching addresses."
            : "No responding addresses were observed."}
        </div>
      ) : (
        <div className="overflow-x-auto border-t border-rack-border">
          <table className="w-full min-w-[900px] text-left text-sm">
            <caption className="sr-only">
              TCP discovery observations
            </caption>

            <thead className="bg-rack-background/50 text-xs text-rack-muted">
              <tr>
                <th scope="col" className="p-4">
                  IP address
                </th>

                <th scope="col" className="p-4">
                  Observation
                </th>

                {probePorts.map((port) => (
                  <th
                    key={port}
                    scope="col"
                    className="p-4"
                  >
                    TCP {port}
                  </th>
                ))}
              </tr>
            </thead>

            <tbody>
              {visible.map((host) => (
                <tr
                  key={host.address}
                  className="border-t border-rack-border"
                >
                  <td className="whitespace-nowrap p-4 font-mono text-xs">
                    {host.address}
                  </td>

                  <td className="p-4">
                    <span
                      className={
                        host.observed
                          ? "text-xs text-rack-success"
                          : "text-xs text-rack-muted"
                      }
                    >
                      {host.observed
                        ? "Responded"
                        : "Not observed"}
                    </span>
                  </td>

                  {probePorts.map((port) => (
                    <td
                      key={port}
                      className="p-4"
                    >
                      <ProbeStatus
                        state={
                          host.ports.find(
                            (probe) =>
                              probe.port === port,
                          )?.state
                        }
                      />
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}