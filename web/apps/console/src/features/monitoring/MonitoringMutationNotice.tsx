
import {
  Link,
  useLocation,
} from "react-router";

import {
  APIError,
} from "@rackos/api-client";

import {
  StatusNotice,
} from "../../components/StatusNotice";

import {
  describeAPIError,
} from "../../lib/apiErrors";

import {
  requiresCreationReview,
  useMonitoringMutation,
  type MonitoringMutationOutcome,
} from "./MonitoringMutationProvider";

export {
  requiresCreationReview,
} from "./MonitoringMutationProvider";

const actionLabels = {
  create: "Creation",
  update: "Configuration update",
  enable: "Enable operation",
  disable: "Disable operation",
  delete: "Deletion",
};

function describeFailure(
  outcome: Extract<
    MonitoringMutationOutcome,
    { kind: "failed" }
  >,
): string {
  const error = outcome.error;

  if (
    error instanceof APIError &&
    error.kind === "http" &&
    error.status === 409
  ) {
    return outcome.action === "create"
      ? "The appliance rejected creation because the monitoring configuration limit may have been reached."
      : "The monitoring configuration has changed or the requested operation conflicts with the current appliance state. Review the latest configuration before trying again.";
  }

  return describeAPIError(error);
}

const buttonClass = [
  "mt-3 inline-flex min-h-10",
  "items-center rounded-lg",
  "border border-current px-3 py-2",
  "text-sm font-medium",
  "disabled:cursor-not-allowed",
  "disabled:opacity-50",
].join(" ");

export function MonitoringMutationNotice() {
  const mutation =
    useMonitoringMutation();

  const location =
    useLocation();

  const outcome =
    mutation.outcome;

  const creationReview =
    requiresCreationReview(outcome);

  const reviewingCollection =
    location.pathname === "/monitoring";

  return (
    <>
      {mutation.busy && (
        <StatusNotice>
          {mutation.phase === "submitting"
            ? "Submitting monitoring configuration changes. Please do not repeat the operation."
            : "Retrieving authoritative monitoring information."}
        </StatusNotice>
      )}

      {outcome !== null && (
        <StatusNotice
          tone={
            outcome.kind === "committed"
              ? "info"
              : "warning"
          }
        >
          {outcome.kind === "committed" ? (
            <p className="font-medium">
              {actionLabels[outcome.action]} committed.
            </p>
          ) : outcome.kind === "not-submitted" ? (
            <p>
              The console is offline.
              No monitoring operation was submitted.
            </p>
          ) : (
            <>
              <p className="font-medium">
                {actionLabels[outcome.action]} could not be confirmed.
              </p>

              <p className="mt-1">
                {describeFailure(outcome)}
              </p>

              <p className="mt-1">
                {creationReview
                  ? "A check may have been created. Review the monitoring collection before attempting another creation."
                  : "Review the current appliance state before attempting another operation."}
              </p>
            </>
          )}

          {creationReview &&
            !reviewingCollection && (
              <Link
                to="/monitoring"
                className={buttonClass}
              >
                Review monitoring checks
              </Link>
            )}

            {!mutation.busy &&
              !mutation.needsRefresh &&
              !creationReview && (
                <button
                  type="button"
                  onClick={() => {
                    mutation.clearOutcome();
                  }}
                  className={buttonClass}
                >
                  Dismiss
                </button>
              )}
        </StatusNotice>
      )}

      {mutation.needsRefresh && (
        <StatusNotice tone="warning">
          <p className="font-medium">
            Authoritative refresh required
          </p>

          <p className="mt-1">
            Further monitoring changes are unavailable
            until current appliance information can
            be retrieved successfully.
          </p>

          <button
            type="button"

            onClick={() => {
              void mutation.refresh();
            }}

            className={buttonClass}
          >
            Refresh monitoring state
          </button>
        </StatusNotice>
      )}
    </>
  );
}
