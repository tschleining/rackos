
import {
  useLayoutEffect,
  useRef,
  type ReactNode,
} from "react";

import {
  ArrowLeft,
  Pencil,
} from "lucide-react";

import {
  Link,
  useNavigate,
  useParams,
} from "react-router";

import {
  isMonitoringCheckID,
  type MonitoringCheckID,
  type MonitoringCheckStatus,
  type MonitoringHealthState,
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
  MonitoringHealthBadge,
} from "../features/monitoring/MonitoringHealthBadge";

import {
  MonitoringHistory,
} from "../features/monitoring/MonitoringHistory";

import {
  isMonitoringNotFound,
  monitoringDestination,
  monitoringResultLabels,
} from "../features/monitoring/monitoringPresentation";

import {
  MonitoringLifecycleControls,
} from "../features/monitoring/MonitoringLifecycleControls";

import {
  MONITORING_DETAIL_REFRESH_MS,
  useMonitoringCheck,
} from "../hooks/useMonitoring";

const healthDescriptions:
  Record<MonitoringHealthState, string> = {
    healthy:
      "The appliance reports a successful current health check.",

    unhealthy:
      "The appliance reports a current execution failure.",

    unknown:
      "The appliance cannot currently establish health. The latest execution may be unavailable, stale, or inconclusive.",

    disabled:
      "This check has been administratively disabled.",
  };

const panelClass = [
  "min-w-0 rounded-xl border",
  "border-rack-border bg-rack-surface",
  "p-5 sm:p-6",
].join(" ");

function BackToMonitoring() {
  return (
    <Link
      to="/monitoring"
      className="mb-6 inline-flex min-h-10 items-center gap-2 rounded-md text-sm font-medium text-rack-accent hover:underline"
    >
      <ArrowLeft
        size={16}
        aria-hidden="true"
      />

      Back to monitoring
    </Link>
  );
}

function DetailField({
  label,
  children,
}: {
  label: string;

  children: ReactNode;
}) {
  return (
    <div className="min-w-0">
      <dt className="text-xs font-medium text-rack-muted">
        {label}
      </dt>

      <dd className="mt-1 break-all text-sm text-rack-primary">
        {children}
      </dd>
    </div>
  );
}

function MonitoringTime({
  value,
}: {
  value: string;
}) {
  return (
    <time dateTime={value}>
      {new Date(value).toLocaleString()}
    </time>
  );
}

function CurrentHealth({
  check,
  ready,
  onDeleted,
}: {
  check: MonitoringCheckStatus;
  ready: boolean;
  onDeleted(): void;
}) {
  return (
    <section
      aria-labelledby="monitoring-health-heading"
      className={`mb-6 ${panelClass}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-4">
        <h2
          id="monitoring-health-heading"
          className="text-lg font-medium"
        >
          Current health
        </h2>

        <MonitoringHealthBadge
          state={check.state}
        />
      </div>

      <p className="mt-4 text-sm leading-relaxed text-rack-muted">
        {
          healthDescriptions[
            check.state
          ]
        }
      </p>

      {check.latest_result?.classification ===
        "policy_denied" && (
        <div className="mt-5">
          <StatusNotice tone="warning">
            The appliance destination policy denied
            the latest execution. Creating or enabling
            a monitoring check does not grant outbound
            network permissions.
          </StatusNotice>
        </div>
      )}

      <dl className="mt-5 grid gap-5 border-t border-rack-border pt-5 sm:grid-cols-3">
        <DetailField label="Administrative state">
          {check.enabled
            ? "Enabled"
            : "Disabled"}
        </DetailField>

        <DetailField label="Configuration revision">
          <code className="font-mono">
            {check.revision}
          </code>
        </DetailField>

        <DetailField label="Check ID">
          <code
            dir="ltr"
            className="select-all font-mono"
          >
            {check.id}
          </code>
        </DetailField>
      </dl>

      <MonitoringLifecycleControls
        check={check}
        ready={ready}
        onDeleted={onDeleted}
      />
    </section>
  );
}

function CheckConfiguration({
  check,
}: {
  check: MonitoringCheckStatus;
}) {
  return (
    <section
      aria-labelledby="monitoring-configuration-heading"
      className={panelClass}
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2
          id="monitoring-configuration-heading"
          className="text-lg font-medium"
        >
          Configuration
        </h2>

        <Link
          to={`/monitoring/${check.id}/edit`}
          className="inline-flex min-h-10 items-center gap-2 rounded-lg border border-rack-border px-3 py-2 text-sm font-medium text-rack-accent hover:border-rack-accent"
        >
          <Pencil
            size={16}
            aria-hidden="true"
          />

          Edit configuration
        </Link>
      </div>

      <dl className="mt-5 grid gap-5 sm:grid-cols-2">
        <DetailField label="Name">
          <bdi dir="auto">
            {check.name}
          </bdi>
        </DetailField>

        <DetailField label="Protocol">
          {check.type.toUpperCase()}
        </DetailField>

        <DetailField label="Target address">
          <code dir="ltr">
            {check.address}
          </code>
        </DetailField>

        <DetailField label="Target port">
          {check.port}
        </DetailField>

        {check.type !== "tcp" && (
          <DetailField label="HTTP request path">
            <code dir="ltr">
              {check.path}
            </code>
          </DetailField>
        )}

        {check.type === "https" && (
          <DetailField label="TLS verification identity">
            <code dir="ltr">
              {check.server_name ||
                check.address}
            </code>

            <p className="mt-1 text-xs text-rack-muted">
              {check.server_name === ""
                ? "Target IP verification"
                : "Configured DNS identity; no DNS destination resolution"}
            </p>
          </DetailField>
        )}

        <DetailField label="Execution interval">
          {check.interval_seconds} seconds
        </DetailField>

        <DetailField label="Execution timeout">
          {check.timeout_seconds} seconds
        </DetailField>

        <DetailField label="Created">
          <MonitoringTime
            value={check.created_at}
          />
        </DetailField>

        <DetailField label="Configuration updated">
          <MonitoringTime
            value={check.updated_at}
          />
        </DetailField>
      </dl>
    </section>
  );
}

function LatestExecution({
  check,
}: {
  check: MonitoringCheckStatus;
}) {
  const result =
    check.latest_result;

  return (
    <section
      aria-labelledby="monitoring-latest-heading"
      className={panelClass}
    >
      <h2
        id="monitoring-latest-heading"
        className="text-lg font-medium"
      >
        Latest execution
      </h2>

      {result === null ? (
        <div className="mt-5">
          <p className="font-medium">
            No current execution result
          </p>

          <p className="mt-2 text-sm leading-relaxed text-rack-muted">
            {check.enabled
              ? "No execution result is currently available for this configuration revision."
              : "Execution is disabled. Earlier results may remain available in history."}
          </p>
        </div>
      ) : (
        <>
          <dl className="mt-5 grid gap-5 sm:grid-cols-2">
            <DetailField label="Outcome">
              {
                monitoringResultLabels[
                  result.classification
                ]
              }
            </DetailField>

            <DetailField label="Duration">
              {result.duration_millis.toLocaleString()} ms
            </DetailField>

            <DetailField label="Started">
              <MonitoringTime
                value={result.started_at}
              />
            </DetailField>

            <DetailField label="Completed">
              <MonitoringTime
                value={result.completed_at}
              />
            </DetailField>

            <DetailField label="HTTP status">
              {result.http_status ??
                "Not available"}
            </DetailField>

            <DetailField label="Result revision">
              <code className="font-mono">
                {result.revision}
              </code>
            </DetailField>

            <DetailField label="Publication sequence">
              <code className="font-mono">
                {result.sequence}
              </code>
            </DetailField>

            <DetailField label="Result ID">
              <code className="font-mono">
                {result.id}
              </code>
            </DetailField>
          </dl>

          <p className="mt-5 border-t border-rack-border pt-5 text-xs leading-relaxed text-rack-muted">
            This is the latest retained result for
            the current configuration revision.
            Its outcome does not necessarily
            represent current effective health.
          </p>
        </>
      )}
    </section>
  );
}

function MonitoringDetailContent({
  checkID,
}: {
  checkID: MonitoringCheckID;
}) {
  const navigate =
    useNavigate();

  const active =
    useRef(false);

  useLayoutEffect(() => {
    active.current = true;

    return () => {
      active.current = false;
    };
  }, []);

  function handleDeleted(): void {
    if (active.current) {
      void navigate(
        "/monitoring",
        {
          replace: true,
        },
      );
    }
  }

  const query =
    useMonitoringCheck(checkID);

  const check =
    query.data;

  const notFound =
    isMonitoringNotFound(
      query.error,
    );

  // Cached information alone must not authorize
  // additional resource retrieval or future
  // administrative operations.
  const ready =
    query.isSuccess &&
    query.isFetchedAfterMount &&
    !query.isPaused &&
    check?.id === checkID;

  return (
    <>
      <BackToMonitoring />

      <div className="flex flex-wrap items-start justify-between gap-4">
        <PageHeader
          title="Monitoring check"
          description="Inspect native health-check configuration and execution results."
        />

        <RefreshButton
          label="Refresh check"
          isFetching={query.isFetching}
          isPaused={query.isPaused}
          onRefresh={() => {
            void query.refetch();
          }}
        />
      </div>

      {notFound ? (
        <PageState
          title="Monitoring check not found"
          description="This check is no longer available on the RackOS appliance."
          error
        />
      ) : (
        <>
          <QueryFailureNotice
            query={query}
            resource="monitoring check information"
            hasData={check !== undefined}
          />

          {check === undefined ? (
            <PageState
              title={
                query.isPaused
                  ? "Connection paused"
                  : query.isError
                    ? "Monitoring check unavailable"
                    : "Loading monitoring check"
              }

              description="Check information will appear after a successful appliance request."

              loading={
                query.isPending &&
                !query.isPaused
              }

              error={query.isError}
            />
          ) : (
            <>
              <header className="mb-6 min-w-0">
                <h2 className="break-all text-2xl font-semibold">
                  <bdi dir="auto">
                    {check.name}
                  </bdi>
                </h2>

                <p className="mt-2 break-all text-sm text-rack-muted">
                  {check.type.toUpperCase()}
                  {" · "}

                  <code dir="ltr">
                    {monitoringDestination(check)}
                  </code>
                </p>
              </header>

                <CurrentHealth
                  check={check}

                  ready={
                    ready &&
                    !query.isFetching
                  }

                  onDeleted={handleDeleted}
                />

              <div className="grid items-start gap-6 xl:grid-cols-2">
                <CheckConfiguration
                  check={check}
                />

                <LatestExecution
                  check={check}
                />
              </div>

              <MonitoringHistory
                check={check}
                ready={ready}
              />
            </>
          )}
        </>
      )}

      <footer className="mt-6 flex flex-wrap justify-between gap-3 text-xs text-rack-muted">
        <p>
          Check status refreshes every{" "}
          {MONITORING_DETAIL_REFRESH_MS / 1000}{" "}
          seconds while the console is active.
          History refreshes independently.
        </p>

        {query.dataUpdatedAt > 0 && (
          <p>
            Last successful check refresh:{" "}

            <MonitoringTime
              value={new Date(
                query.dataUpdatedAt,
              ).toISOString()}
            />
          </p>
        )}
      </footer>
    </>
  );
}

export function MonitoringDetailPage() {
  const { checkId } =
    useParams<{ checkId: string }>();

  if (!isMonitoringCheckID(checkId)) {
    return (
      <>
        <BackToMonitoring />

        <PageHeader
          title="Monitoring check"
        />

        <PageState
          title="Invalid monitoring check ID"
          description="Return to monitoring and select a valid check."
          error
        />
      </>
    );
  }

  return (
    <MonitoringDetailContent
      key={checkId}
      checkID={checkId}
    />
  );
}
