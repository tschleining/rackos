import {
  useState,
  type FormEvent,
} from "react";

import {
  isDiscoveryNetwork,
  type DiscoveryJob,
  type DiscoveryJobState,
} from "@rackos/api-client";

import { api } from "../app/services";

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
  useDiscoveryJobs,
  useDiscoveryJob,
} from "../hooks/useDiscovery";

import {
  DiscoveryResults,
} from "../features/discovery/DiscoveryResults";

import {
  useDiscoveryMutation,
} from "../features/discovery/DiscoveryMutationProvider";

const panelClass =
  "rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6";

const buttonClass =
  "rounded-lg border border-rack-border px-4 py-2.5 text-sm font-medium disabled:cursor-not-allowed disabled:opacity-50";

const stateLabels: Record<
  DiscoveryJobState,
  string
> = {
  running: "Running",
  completed: "Completed",
  failed: "Failed",
  cancelled: "Cancelled",
  interrupted: "Interrupted",
};

function JobStatus({
  state,
}: {
  state: DiscoveryJobState;
}) {
  const color =
    state === "completed"
      ? "text-rack-success"
      : state === "running"
        ? "text-rack-accent"
        : state === "failed"
          ? "text-rack-danger"
          : "text-rack-muted";

  return (
    <span className={`text-sm ${color}`}>
      {stateLabels[state]}
    </span>
  );
}

function JobDetails({
  job,
  enabled,
  ready,
}: {
  job: DiscoveryJob;
  enabled: boolean;
  ready: boolean;
}) {
  const query = useDiscoveryJob(
    job.id,
    enabled,
  );

  const mutation = useDiscoveryMutation();

  const detail = query.data;

  function cancel(): void {
    if (
      !ready ||
      job.state !== "running" ||
      detail?.state !== "running" ||
      !query.isSuccess ||
      query.isPaused
    ) {
      return;
    }

    if (!window.confirm(
      "Cancel this discovery job?",
    )) {
      return;
    }

    void mutation.submit(
      (signal) =>
        api.cancelDiscovery(
          job.id,
          { signal },
        ),

      "Cancellation requested. Waiting for the job to stop.",
    );
  }

  return (
    <div className="space-y-6">
      <QueryFailureNotice
        query={query}
        resource="discovery job"
        hasData={detail !== undefined}
      />

      <section className={panelClass}>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="font-mono text-lg font-semibold">
            {job.network}
          </h2>

          <JobStatus state={job.state} />
        </div>

        <dl className="mt-5 grid gap-4 sm:grid-cols-2">
          <div>
            <dt className="text-xs text-rack-muted">
              Started
            </dt>

            <dd className="mt-1 text-sm">
              {new Date(
                job.started_at,
              ).toLocaleString()}
            </dd>
          </div>

          <div>
            <dt className="text-xs text-rack-muted">
              Finished
            </dt>

            <dd className="mt-1 text-sm">
              {job.completed_at === null
                ? "—"
                : new Date(
                    job.completed_at,
                  ).toLocaleString()}
            </dd>
          </div>
        </dl>

        {job.state === "running" && (
          <div className="mt-6">
            <p
              role="status"
              className="text-sm text-rack-muted"
            >
              Discovery is running on the appliance.
              Results will appear after completion.
              You may navigate away without stopping
              the job.
            </p>

            <button
              type="button"
              disabled={
                !ready ||
                !query.isSuccess ||
                query.isPaused ||
                detail?.state !== "running"
              }
              onClick={cancel}
              className={`${buttonClass} mt-4 text-rack-danger`}
            >
              Cancel discovery
            </button>
          </div>
        )}

        {job.state === "failed" && (
          <p
            role="alert"
            className="mt-5 text-sm text-rack-danger"
          >
            {job.failure_reason === "timeout"
              ? "Discovery exceeded its execution deadline."
              : "Discovery failed because of an internal error."}
          </p>
        )}

        {job.state === "cancelled" && (
          <p className="mt-5 text-sm text-rack-muted">
            Discovery was cancelled. Partial results
            were discarded.
          </p>
        )}

        {job.state === "interrupted" && (
          <p className="mt-5 text-sm text-rack-muted">
            Discovery was interrupted by an appliance
            shutdown or restart.
          </p>
        )}
      </section>

      {job.state === "completed" &&
        detail?.state === "completed" &&
        detail.result !== null && (
        <DiscoveryResults
          key={job.id}
          result={detail.result}
        />
      )}

      {job.state === "completed" &&
        detail?.state !== "completed" && (
        <PageState
          title="Retrieving discovery results"
          description="The job has completed. Waiting for its retained results."
          loading={
            enabled &&
            query.isFetching
          }
          error={query.isError}
          retryDisabled={!enabled}
          onRetry={() => {
            if (enabled) {
              void query.refetch();
            }
          }}
        />
      )}
    </div>
  );
}

export function DiscoveryPage() {
  const mutation = useDiscoveryMutation();

  const readsEnabled =
    mutation.phase !== "working" &&
    mutation.phase !== "refresh-required";

  const query = useDiscoveryJobs(
    readsEnabled,
  );

  const [network, setNetwork] =
    useState("");

  const [authorized, setAuthorized] =
    useState(false);

  const [selected, setSelected] =
    useState<string | null>(null);

  const jobs = query.data?.jobs ?? [];

  const active = jobs.find(
    (job) => job.state === "running",
  );

  const selectedJob =
    jobs.find(
      (job) => job.id === selected,
    ) ??
    jobs[0];

  const listReady =
    query.isSuccess &&
    !query.isFetching &&
    !query.isPaused;

  const ready =
    listReady &&
    mutation.phase === "idle";

  function start(
    event: FormEvent<HTMLFormElement>,
  ): void {
    event.preventDefault();

    if (
      !ready ||
      active !== undefined ||
      !authorized ||
      !isDiscoveryNetwork(network)
    ) {
      return;
    }

    const requestedNetwork = network;

    void mutation.submit(
      (signal) =>
        api.startDiscovery(
          requestedNetwork,
          { signal },
        ),

      "Discovery job accepted.",
    );

    setSelected(null);
    setAuthorized(false);
  }

  return (
    <>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <PageHeader
          title="Discovery"
          description="Discover responding infrastructure on explicitly authorized private networks without installing agents."
        />

        <RefreshButton
          isFetching={query.isFetching}
          isPaused={
            query.isPaused ||
            !readsEnabled
          }
          onRefresh={() => {
            if (readsEnabled) {
              void query.refetch();
            }
          }}
        />
      </div>

      <QueryFailureNotice
        query={query}
        resource="discovery jobs"
        hasData={query.data !== undefined}
      />

      {mutation.message !== null && (
        <StatusNotice
          tone={
            mutation.phase === "review" ||
            mutation.phase === "refresh-required"
              ? "warning"
              : "info"
          }
        >
          {mutation.message}
        </StatusNotice>
      )}

      {mutation.phase === "working" && (
        <StatusNotice>
          Submitting discovery request and
          refreshing appliance state.
        </StatusNotice>
      )}

      {mutation.phase === "refresh-required" && (
        <StatusNotice tone="warning">
          <p>
            The current job state could not be
            retrieved. Refresh before attempting
            another operation.
          </p>

          <button
            type="button"
            className={`${buttonClass} mt-3`}
            onClick={() => {
              void mutation.refresh();
            }}
          >
            Refresh appliance state
          </button>
        </StatusNotice>
      )}

      {mutation.phase === "review" && (
        <StatusNotice tone="warning">
          <p>
            Review the current discovery jobs
            before submitting another request.
            The previous request will not be
            automatically repeated.
          </p>

          <button
            type="button"
            disabled={!listReady}
            className={`${buttonClass} mt-3`}
            onClick={mutation.acknowledge}
          >
            Acknowledge and continue
          </button>
        </StatusNotice>
      )}

      <section className={`${panelClass} mb-6`}>
        <h2 className="mb-4 text-lg font-medium">
          Start discovery
        </h2>

        {active !== undefined && (
          <StatusNotice>
            A discovery job is already running
            for {active.network}.
          </StatusNotice>
        )}

        <form
          method="post"
          onSubmit={start}
          aria-label="Start discovery"
        >
          <fieldset
            disabled={
              !ready ||
              active !== undefined
            }
            className="space-y-4"
          >
            <label className="block text-sm font-medium">
              Target network (CIDR)

              <input
                type="text"
                value={network}
                maxLength={18}
                placeholder="192.168.1.0/24"
                autoComplete="off"
                spellCheck={false}
                onChange={(event) => {
                  setNetwork(event.target.value);
                  setAuthorized(false);
                }}
                className="mt-2 block min-h-11 w-full max-w-sm rounded-lg border border-rack-border bg-rack-background px-3 font-mono text-sm"
              />
            </label>

            <p className="text-xs text-rack-muted">
              Enter a canonical private IPv4 network
              between /24 and /32. The network must
              be included in the appliance's
              RACKOS_DISCOVERY_ALLOWED_NETWORKS setting.
            </p>

            {network !== "" &&
              !isDiscoveryNetwork(network) && (
              <p className="text-sm text-rack-warning">
                Enter a valid private IPv4 network.
              </p>
            )}

            <label className="flex items-start gap-3 text-sm">
              <input
                type="checkbox"
                checked={authorized}
                onChange={(event) => {
                  setAuthorized(
                    event.target.checked,
                  );
                }}
                className="mt-1"
              />

              I own or have permission to discover
              infrastructure on this network.
            </label>

            <button
              type="submit"
              disabled={
                !ready ||
                !authorized ||
                !isDiscoveryNetwork(network) ||
                active !== undefined
              }
              className="rounded-lg bg-rack-accent px-4 py-2.5 text-sm font-semibold text-rack-background disabled:opacity-50"
            >
              Start discovery
            </button>
          </fieldset>
        </form>
      </section>

      {query.data === undefined ? (
        <PageState
          title={
            query.isError
              ? "Discovery unavailable"
              : "Loading discovery jobs"
          }
          description="Retrieve retained discovery jobs from the appliance."
          loading={
            readsEnabled &&
            query.isPending &&
            !query.isPaused
          }
          error={query.isError}
          retryDisabled={!readsEnabled}
          onRetry={() => {
            if (readsEnabled) {
              void query.refetch();
            }
          }}
        />
      ) : jobs.length === 0 ? (
        <PageState
          title="No discovery jobs"
          description="Start discovery on an authorized network to see infrastructure observations here."
        />
      ) : (
        <div className="grid items-start gap-6 xl:grid-cols-[18rem_minmax(0,1fr)]">
          <section
            aria-label="Discovery history"
            className="overflow-hidden rounded-xl border border-rack-border bg-rack-surface"
          >
            <header className="p-5">
              <h2 className="font-medium">
                Discovery history
              </h2>

              <p className="mt-1 text-xs text-rack-muted">
                {jobs.length} retained jobs
              </p>
            </header>

            <div className="max-h-[36rem] divide-y divide-rack-border overflow-auto border-t border-rack-border">
              {jobs.map((job) => (
                <button
                  key={job.id}
                  type="button"
                  aria-pressed={
                    selectedJob?.id === job.id
                  }
                  onClick={() => {
                    setSelected(job.id);
                  }}
                  className={[
                    "block w-full p-4 text-left",
                    selectedJob?.id === job.id
                      ? "bg-rack-accent/10"
                      : "hover:bg-rack-background",
                  ].join(" ")}
                >
                  <p className="font-mono text-sm font-medium text-rack-accent">
                    {job.network}
                  </p>

                  <p className="my-2 text-xs text-rack-muted">
                    {new Date(
                      job.started_at,
                    ).toLocaleString()}
                  </p>

                  <JobStatus state={job.state} />
                </button>
              ))}
            </div>
          </section>

          <div className="min-w-0">
            {selectedJob !== undefined && (
              <JobDetails
                key={selectedJob.id}
                job={selectedJob}
                enabled={readsEnabled}
                ready={ready}
              />
            )}
          </div>
        </div>
      )}
    </>
  );
}