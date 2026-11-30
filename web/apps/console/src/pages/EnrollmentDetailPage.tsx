import type { ReactNode } from "react";

import {
  ArrowLeft,
  ShieldCheck,
} from "lucide-react";

import {
  Link,
  useParams,
} from "react-router";

import {
  APIError,
  isEnrollmentID,
  type EnrollmentID,
  type EnrollmentState,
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
  EnrollmentStateBadge,
} from "../features/enrollment/EnrollmentStateBadge";

import {
  EnrollmentMetadata,
} from "../features/enrollment/EnrollmentMetadata";

import {
  EnrollmentDecisionControls,
} from "../features/enrollment/EnrollmentDecisionControls";

import {
  useEnrollment,
} from "../hooks/useEnrollments";

const stateDescriptions: Record<
  EnrollmentState,
  string
> = {
  pending:
    "This request is waiting for an administrator decision. No device has been registered.",

  approved:
    "An administrator approved this request. The agent must complete enrollment before monitoring can begin.",

  rejected:
    "An administrator rejected this request. The agent cannot complete enrollment.",

  expired:
    "The appliance reports that this enrollment deadline has passed. The request is no longer eligible for enrollment.",

  completed:
    "The agent completed enrollment and was assigned a registered device identity.",
};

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

function EnrollmentTime({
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

function BackToEnrollments() {
  return (
    <Link
      to="/enrollments"
      className="mb-6 inline-flex min-h-10 items-center gap-2 rounded-md text-sm font-medium text-rack-accent hover:underline"
    >
      <ArrowLeft
        size={16}
        aria-hidden="true"
      />

      Back to enrollments
    </Link>
  );
}

function EnrollmentDetailContent({
  enrollmentID,
}: {
  enrollmentID: EnrollmentID;
}) {
  const enrollment =
    useEnrollment(enrollmentID);

  const record = enrollment.data;

  const notFound =
    enrollment.error instanceof APIError &&
    enrollment.error.kind === "http" &&
    enrollment.error.status === 404;

  return (
    <>
      <BackToEnrollments />

      <div className="flex flex-wrap items-start justify-between gap-4">
        <PageHeader
          title="Enrollment request"
          description="Inspect the request identity, agent metadata and enrollment lifecycle."
        />

        <RefreshButton
          isFetching={enrollment.isFetching}
          isPaused={enrollment.isPaused}
          onRefresh={() => {
            void enrollment.refetch();
          }}
        />
      </div>

      {notFound ? (
        <PageState
          title="Enrollment request not found"
          description="The requested enrollment is not available on this appliance."
          error
        />
      ) : (
        <>
          <QueryFailureNotice
            query={enrollment}
            resource="enrollment information"
            hasData={record !== undefined}
          />

          {!record ? (
            <PageState
              title={
                enrollment.isPaused
                  ? "Connection paused"
                  : enrollment.isError
                    ? "Enrollment information unavailable"
                    : "Loading enrollment request"
              }
              description="Request details will appear after a successful appliance request."
              loading={
                enrollment.isPending &&
                !enrollment.isPaused
              }
              error={enrollment.isError}
            />
          ) : (
            <>
              <StatusNotice tone="warning">
                <p className="font-medium">
                  Unverified agent metadata
                </p>

                <p className="mt-1">
                  Hostname, operating system, architecture
                  and agent version are supplied by the
                  enrolling agent. Verify the request
                  identity with the intended agent
                  before making a decision.
                </p>
              </StatusNotice>

              <section
                aria-labelledby="enrollment-status-heading"
                className="mb-6 rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6"
              >
                <div className="flex flex-wrap items-center justify-between gap-4">
                  <div className="flex items-center gap-3">
                    <ShieldCheck
                      size={24}
                      aria-hidden="true"
                      className="text-rack-accent"
                    />

                    <h2
                      id="enrollment-status-heading"
                      className="text-lg font-medium"
                    >
                      Enrollment status
                    </h2>
                  </div>

                  <EnrollmentStateBadge
                    state={record.state}
                  />
                </div>

                <p className="mt-4 text-sm leading-relaxed text-rack-muted">
                  {stateDescriptions[record.state]}
                </p>

                <dl className="mt-6 grid gap-5 border-t border-rack-border pt-5 sm:grid-cols-2">
                  <DetailField label="Request ID">
                    <code
                      dir="ltr"
                      className="select-all break-all font-mono"
                    >
                      {record.id}
                    </code>
                  </DetailField>

                  <DetailField label="Submitted">
                    <EnrollmentTime
                      value={record.created_at}
                    />
                  </DetailField>

                  <DetailField label="Enrollment deadline">
                    <EnrollmentTime
                      value={record.expires_at}
                    />
                  </DetailField>
                </dl>

                <EnrollmentDecisionControls
                  record={record}
                  ready={
                    enrollment.isSuccess &&
                    enrollment.isFetchedAfterMount &&
                    !enrollment.isFetching &&
                    !enrollment.isPaused &&
                    !enrollment.isStale
                  }
                  onRefresh={async () => {
                    const result =
                      await enrollment.refetch({
                        cancelRefetch: true,
                        throwOnError: true,
                      });

                    return (
                      result.isSuccess &&
                      result.fetchStatus === "idle" &&
                      result.data?.id === record.id
                    );
                  }}
                />
              </section>

              <section
                aria-labelledby="enrollment-device-heading"
                className="mb-6 rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6"
              >
                <h2
                  id="enrollment-device-heading"
                  className="text-lg font-medium"
                >
                  Agent information
                </h2>

                <dl className="mt-5 grid gap-5 sm:grid-cols-2">
                  <DetailField label="Hostname">
                    <EnrollmentMetadata value={record.hostname} />
                  </DetailField>

                  <DetailField label="Operating system">
                    <EnrollmentMetadata value={record.os} />
                  </DetailField>

                  <DetailField label="Architecture">
                    <EnrollmentMetadata value={record.architecture} />
                  </DetailField>

                  <DetailField label="Agent version">
                    <EnrollmentMetadata value={record.agent_version} />
                  </DetailField>
                </dl>
              </section>

              <section
                aria-labelledby="enrollment-decision-heading"
                className="mb-6 rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6"
              >
                <h2
                  id="enrollment-decision-heading"
                  className="text-lg font-medium"
                >
                  Administrator decision
                </h2>

                {record.decision_by &&
                record.decision_at ? (
                  <dl className="mt-5 grid gap-5 sm:grid-cols-2">
                    <DetailField label="Administrator ID">
                      <code className="font-mono">
                        {record.decision_by}
                      </code>
                    </DetailField>

                    <DetailField label="Decision time">
                      <EnrollmentTime
                        value={record.decision_at}
                      />
                    </DetailField>

                    <DetailField label="Decision">
                      {record.state === "rejected"
                        ? "Rejected"
                        : "Approved"}
                    </DetailField>
                  </dl>
                ) : (
                  <p className="mt-4 text-sm text-rack-muted">
                    No administrator decision has
                    been recorded.
                  </p>
                )}
              </section>

              <section
                aria-labelledby="enrollment-completion-heading"
                className="rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6"
              >
                <h2
                  id="enrollment-completion-heading"
                  className="text-lg font-medium"
                >
                  Device registration
                </h2>

                {record.state === "completed" &&
                record.completed_device_id &&
                record.completed_at ? (
                  <>
                    <dl className="mt-5 grid gap-5 sm:grid-cols-2">
                      <DetailField label="Registered device ID">
                        <Link
                          to={`/devices/${record.completed_device_id}`}
                          className="break-all font-mono text-rack-accent hover:underline"
                        >
                          {record.completed_device_id}
                        </Link>
                      </DetailField>

                      <DetailField label="Completed">
                        <EnrollmentTime
                          value={record.completed_at}
                        />
                      </DetailField>
                    </dl>

                    <p className="mt-5 text-xs leading-relaxed text-rack-muted">
                      The device identity is historical.
                      The associated device may have
                      subsequently been removed.
                    </p>
                  </>
                ) : (
                  <p className="mt-4 text-sm text-rack-muted">
                    No device has been registered
                    through this enrollment request.
                  </p>
                )}
              </section>
            </>
          )}
        </>
      )}

      <footer className="mt-6 flex flex-wrap justify-between gap-3 text-xs text-rack-muted">
        <p>
          Automatically refreshes every five seconds
          while the console is active.
        </p>

        {enrollment.dataUpdatedAt > 0 && (
          <p>
            Last successful refresh:{" "}

            <EnrollmentTime
              value={new Date(
                enrollment.dataUpdatedAt,
              ).toISOString()}
            />
          </p>
        )}
      </footer>
    </>
  );
}

export function EnrollmentDetailPage() {
  const { enrollmentId } =
    useParams<{ enrollmentId: string }>();

  // Invalid route identities must never reach
  // the API or protected query cache.
  if (!isEnrollmentID(enrollmentId)) {
    return (
      <>
        <BackToEnrollments />

        <PageHeader
          title="Enrollment request"
        />

        <PageState
          title="Invalid enrollment request ID"
          description="Return to the enrollment queue and select a valid request."
          error
        />
      </>
    );
  }

  return (
    <EnrollmentDetailContent
      key={enrollmentId}
      enrollmentID={enrollmentId}
    />
  );
}