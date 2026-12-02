
import {
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import {
  ArrowLeft,
} from "lucide-react";

import {
  Link,
  useNavigate,
  useParams,
} from "react-router";

import {
  isMonitoringCheckID,
  type MonitoringCheckConfig,
  type MonitoringCheckID,
  type MonitoringCheckStatus,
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
  MonitoringCheckForm,
} from "../features/monitoring/MonitoringCheckForm";

import {
  useMonitoringMutation,
} from "../features/monitoring/MonitoringMutationProvider";

import {
  requiresCreationReview,
} from "../features/monitoring/MonitoringMutationNotice";

import {
  isMonitoringNotFound,
} from "../features/monitoring/monitoringPresentation";

import {
  useMonitoringCheck,
} from "../hooks/useMonitoring";

function MonitoringEditContent({
  checkID,
}: {
  checkID: MonitoringCheckID;
}) {
  const navigate =
    useNavigate();

  const mutation =
    useMonitoringMutation();

  const query =
    useMonitoringCheck(checkID);

  const current = query.data;

  /**
   * Capture the configuration originally
   * reviewed by the administrator.
   *
   * Polling must never silently replace
   * this editing baseline.
   */
  const [baseline, setBaseline] =
    useState<
      MonitoringCheckStatus | null
    >(null);

  const [formGeneration, setFormGeneration] =
    useState(0);

  const [reviewRequired, setReviewRequired] =
    useState(false);

  const activeLease =
    useRef<object | null>(null);

  const submissionLock =
    useRef(false);

  useLayoutEffect(() => {
    const lease = {};

    activeLease.current = lease;

    return () => {
      if (
        activeLease.current === lease
      ) {
        activeLease.current = null;
      }
    };
  }, []);

  const authoritativeReady =
    query.isSuccess &&
    query.isFetchedAfterMount &&
    !query.isFetching &&
    !query.isPaused &&
    current?.id === checkID;

  /**
   * Initialize the form only after an
   * authoritative request succeeds.
   *
   * Once initialized, preserve its draft.
   */
  useLayoutEffect(() => {
    if (
      baseline === null &&
      authoritativeReady &&
      current !== undefined
    ) {
      setBaseline(current);
    }
  }, [
    baseline,
    authoritativeReady,
    current,
  ]);

  const notFound =
    isMonitoringNotFound(
      query.error,
    );

  const revisionChanged =
    baseline !== null &&
    current !== undefined &&
    current.revision !==
      baseline.revision;

  const creationReview =
    requiresCreationReview(
      mutation.outcome,
    );

  const canSave =
    baseline !== null &&
    authoritativeReady &&
    !revisionChanged &&
    !reviewRequired &&
    !creationReview &&
    !mutation.busy &&
    !mutation.needsRefresh;

  const canReload =
    authoritativeReady &&
    !mutation.busy &&
    !mutation.needsRefresh &&
    !creationReview;

  /**
   * Explicitly discard the previous draft
   * and establish a new editing baseline.
   */
  function reloadConfiguration(): void {
    if (
      !canReload ||
      submissionLock.current ||
      current === undefined
    ) {
      return;
    }

    setBaseline(current);

    setReviewRequired(false);

    // Remount the form, including when the
    // appliance revision has not changed.
    setFormGeneration(
      (previous) => previous + 1,
    );
  }

  async function saveConfiguration(
    config: MonitoringCheckConfig,
  ): Promise<void> {
    const lease =
      activeLease.current;

    if (
      lease === null ||
      baseline === null ||
      !canSave ||
      submissionLock.current
    ) {
      return;
    }

    submissionLock.current = true;

    try {
      const outcome =
        await mutation.submit({
          action: "update",

          checkID,

          request: {
            ...config,

            // Always use the revision originally
            // reviewed by the administrator.
            expected_revision:
              baseline.revision,
          },
        });

      if (
        activeLease.current !== lease
      ) {
        return;
      }

      if (
        outcome?.kind === "committed" &&
        outcome.action === "update"
      ) {
        void navigate(
          `/monitoring/${checkID}`,

          {
            replace: true,
          },
        );

        return;
      }

      if (
        outcome?.kind === "failed"
      ) {
        // Preserve the draft, but require
        // explicit review before resubmission.
        setReviewRequired(true);
      }
    } catch {
      if (
        activeLease.current === lease
      ) {
        setReviewRequired(true);
      }
    } finally {
      submissionLock.current = false;
    }
  }

  return (
    <>
      <Link
        to={`/monitoring/${checkID}`}
        className="mb-6 inline-flex min-h-10 items-center gap-2 rounded-md text-sm font-medium text-rack-accent hover:underline"
      >
        <ArrowLeft
          size={16}
          aria-hidden="true"
        />

        Back to check details
      </Link>

      <div className="flex flex-wrap items-start justify-between gap-4">
        <PageHeader
          title="Edit monitoring check"
          description="Replace the configuration of an existing appliance-native health check."
        />

        <RefreshButton
          label="Refresh configuration"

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

            resource="monitoring configuration"

            hasData={
              current !== undefined
            }
          />

          {baseline === null ? (
            <PageState
              title={
                query.isPaused
                  ? "Connection paused"
                  : query.isError
                    ? "Monitoring configuration unavailable"
                    : "Loading monitoring configuration"
              }

              description="Current configuration must be retrieved before editing."

              loading={
                query.isFetching &&
                !query.isPaused
              }

              error={query.isError}
            />
          ) : (
            <>
              <section className="mb-6 rounded-xl border border-rack-border bg-rack-surface p-5">
                <h2 className="break-all text-lg font-medium">
                  <bdi dir="auto">
                    {baseline.name}
                  </bdi>
                </h2>

                <p className="mt-2 text-sm text-rack-muted">
                  Editing configuration revision{" "}

                  <code className="font-mono">
                    {baseline.revision}
                  </code>
                </p>

                <p className="mt-2 text-sm text-rack-muted">
                  Administrative state:{" "}

                  {baseline.enabled
                    ? "Enabled"
                    : "Disabled"}
                </p>
              </section>

              {revisionChanged && (
                <StatusNotice tone="warning">
                  <p className="font-medium">
                    Configuration changed on the appliance
                  </p>

                  <p className="mt-1">
                    Your draft is based on revision{" "}
                    {baseline.revision}, but the
                    appliance now reports revision{" "}
                    {current?.revision}.

                    Your unsaved changes have been
                    preserved. Saving is blocked.
                  </p>
                </StatusNotice>
              )}

              {reviewRequired &&
                !revisionChanged && (
                  <StatusNotice tone="warning">
                    <p className="font-medium">
                      Configuration review required
                    </p>

                    <p className="mt-1">
                      The previous update could not be
                      confirmed. Review the current
                      configuration before attempting
                      another update.
                    </p>
                  </StatusNotice>
                )}

              {(revisionChanged ||
                reviewRequired) && (
                <div className="mb-6">
                  <button
                    type="button"

                    disabled={!canReload}

                    onClick={
                      reloadConfiguration
                    }

                    className="min-h-11 rounded-lg border border-rack-warning/50 px-4 py-2 text-sm font-medium text-rack-warning hover:border-rack-warning disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    Discard draft and load current configuration
                  </button>

                  <p className="mt-2 text-xs leading-relaxed text-rack-muted">
                    This replaces all unsaved form
                    values with the latest successfully
                    retrieved configuration.
                  </p>
                </div>
              )}

              <StatusNotice>
                Saving configuration preserves the
                current administrative enabled state.

                Configuration changes establish a new
                revision and invalidate previous
                effective health. Earlier execution
                results remain in history.
              </StatusNotice>

              <div className="max-w-4xl">
                <MonitoringCheckForm
                  key={formGeneration}

                  initialConfig={baseline}

                  submitLabel="Save configuration"

                  cancelTo={`/monitoring/${checkID}`}

                  disabled={!canSave}

                  busy={mutation.busy}

                  onSubmit={
                    saveConfiguration
                  }
                />
              </div>
            </>
          )}
        </>
      )}
    </>
  );
}

export function MonitoringEditPage() {
  const { checkId } =
    useParams<{ checkId: string }>();

  if (!isMonitoringCheckID(checkId)) {
    return (
      <>
        <Link
          to="/monitoring"
          className="mb-6 inline-flex min-h-10 items-center gap-2 text-sm font-medium text-rack-accent hover:underline"
        >
          <ArrowLeft
            size={16}
            aria-hidden="true"
          />

          Back to monitoring
        </Link>

        <PageHeader
          title="Edit monitoring check"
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
    <MonitoringEditContent
      key={checkId}

      checkID={checkId}
    />
  );
}
