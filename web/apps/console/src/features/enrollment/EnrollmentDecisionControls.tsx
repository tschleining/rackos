import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import {
  onlineManager,
  useQueryClient,
} from "@tanstack/react-query";

import {
  Check,
  ShieldAlert,
  X,
} from "lucide-react";

import {
  APIError,
  type Enrollment,
} from "@rackos/api-client";

import { api } from "../../app/services";

import {
  EnrollmentMetadata,
} from "./EnrollmentMetadata";

import {
  StatusNotice,
} from "../../components/StatusNotice";

import {
  enrollmentKeys,
} from "../../hooks/useEnrollments";

import {
  describeAPIError,
} from "../../lib/apiErrors";

type DecisionAction = "approve" | "reject";

type DecisionConfirmation = {
  action: DecisionAction;
  identity: string;
};

// Bind administrator confirmation to the exact
// request information that was originally reviewed.
//
// Array serialization avoids ambiguous delimiter
// concatenation between agent-supplied fields.
function confirmationIdentity(
  record: Enrollment,
): string {
  return JSON.stringify([
    record.id,
    record.hostname,
    record.os,
    record.architecture,
    record.agent_version,
    record.created_at,
    record.expires_at,
  ]);
}

type DecisionNotice = {
  tone: "info" | "warning" | "error";
  message: string;
};

interface EnrollmentDecisionControlsProps {
  record: Enrollment;

  // Established by the parent query state.
  ready: boolean;

  // Resolve true only after a successful
  // authoritative enrollment refresh.
  onRefresh: () => Promise<boolean>;
}

interface ConfirmationDialogProps {
  record: Enrollment;
  action: DecisionAction;
  ready: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}

const neutralButtonClass = [
  "inline-flex min-h-11 items-center justify-center",
  "gap-2 rounded-lg border border-rack-border",
  "px-4 py-2 text-sm font-medium",
  "text-rack-muted hover:border-rack-accent",
  "hover:text-rack-primary",
  "disabled:cursor-not-allowed disabled:opacity-50",
].join(" ");

const approveButtonClass = [
  "inline-flex min-h-11 items-center justify-center",
  "gap-2 rounded-lg bg-rack-accent",
  "px-4 py-2 text-sm font-semibold",
  "text-rack-background hover:brightness-110",
  "disabled:cursor-not-allowed disabled:opacity-50",
].join(" ");

const rejectButtonClass = [
  "inline-flex min-h-11 items-center justify-center",
  "gap-2 rounded-lg border border-rack-danger/50",
  "bg-rack-danger/10 px-4 py-2",
  "text-sm font-medium text-rack-danger",
  "hover:bg-rack-danger/20",
  "disabled:cursor-not-allowed disabled:opacity-50",
].join(" ");

function describeDecisionFailure(
  error: unknown,
): DecisionNotice {
  if (
    error instanceof APIError &&
    error.kind === "http"
  ) {
    switch (error.status) {
      case 409:
        return {
          tone: "warning",

          message:
            "This enrollment is no longer eligible for the requested decision. Review the latest enrollment state.",
        };

      case 404:
        return {
          tone: "warning",

          message:
            "The enrollment request is no longer available.",
        };

      case 401:
        return {
          tone: "error",

          message:
            "Your administrator session is no longer valid.",
        };

      case 403:
        return {
          tone: "error",

          message:
            "The appliance denied the enrollment decision.",
        };
    }
  }

  return {
    tone: "warning",

    message:
      "The decision could not be confirmed. " +
      describeAPIError(error) +
      " Review the latest enrollment state before attempting another decision.",
  };
}

function ConfirmationDialog({
  record,
  action,
  ready,
  onCancel,
  onConfirm,
}: ConfirmationDialogProps) {
  const dialogRef =
    useRef<HTMLDialogElement>(null);

  const titleID = useId();
  const descriptionID = useId();

  const approving = action === "approve";

  useLayoutEffect(() => {
    const dialog = dialogRef.current;

    if (!dialog) {
      return;
    }

    // Native modal dialog provides focus trapping
    // and prevents interaction with background UI.
    dialog.showModal();

    return () => {
      if (dialog.open) {
        dialog.close();
      }
    };
  }, []);

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby={titleID}
      aria-describedby={descriptionID}
      onCancel={(event) => {
        event.preventDefault();
        onCancel();
      }}
      className="fixed inset-0 m-auto max-h-[90vh] w-[calc(100%-2rem)] max-w-lg overflow-y-auto rounded-xl border border-rack-border bg-rack-surface p-6 text-rack-primary shadow-2xl backdrop:bg-black/65"
    >
      <header className="flex items-start gap-3">
        <ShieldAlert
          size={26}
          aria-hidden="true"
          className={
            approving
              ? "shrink-0 text-rack-accent"
              : "shrink-0 text-rack-danger"
          }
        />

        <div>
          <h2
            id={titleID}
            className="text-lg font-semibold"
          >
            {approving
              ? "Approve enrollment?"
              : "Reject enrollment?"}
          </h2>

          <p
            id={descriptionID}
            className="mt-2 text-sm leading-relaxed text-rack-muted"
          >
            {approving
              ? "Confirm that this request belongs to the agent you intend to register."
              : "Rejecting this request prevents the agent from completing this enrollment."}
          </p>
        </div>
      </header>

      <dl className="mt-5 grid gap-4 rounded-lg border border-rack-border bg-rack-background p-4 text-sm">
        <div>
          <dt className="text-xs text-rack-muted">
            Hostname
          </dt>

          <dd className="mt-1 break-all font-medium">
            <EnrollmentMetadata value={record.hostname} />
          </dd>
        </div>

        <div>
          <dt className="text-xs text-rack-muted">
            Request ID
          </dt>

          <dd className="mt-1">
            <code
              dir="ltr"
              className="select-all break-all font-mono"
            >
              {record.id}
            </code>
          </dd>
        </div>

        <div>
          <dt className="text-xs text-rack-muted">
            Platform
          </dt>

          <dd className="mt-1 break-all">
            <EnrollmentMetadata value={record.os} />
            {" / "}
            <EnrollmentMetadata value={record.architecture} />
          </dd>
        </div>
        <div>
          <dt className="text-xs text-rack-muted">
            Agent version
          </dt>

          <dd className="mt-1 break-all">
            <EnrollmentMetadata
              value={record.agent_version}
            />
          </dd>
        </div>

        <div>
          <dt className="text-xs text-rack-muted">
            Enrollment deadline
          </dt>

          <dd className="mt-1 break-all">
            <time dateTime={record.expires_at}>
              {new Date(
                record.expires_at,
              ).toLocaleString()}
            </time>
          </dd>
        </div>
      </dl>

      <div className="mt-5 rounded-lg border border-rack-warning/30 bg-rack-warning/5 p-3 text-sm leading-relaxed text-rack-warning">
        Agent metadata is unverified. Compare the
        request ID with the intended enrolling agent
        before making a decision.
      </div>

      <p className="mt-4 text-sm leading-relaxed text-rack-muted">
        {approving
          ? "Approval allows the agent to complete enrollment. A device is not registered until the agent completes that operation."
          : "This rejection is terminal. Another enrollment attempt will require a new invitation and request."}
      </p>

      {!ready && (
        <p
          role="status"
          className="mt-4 text-sm text-rack-warning"
        >
          Waiting for current enrollment information.
          Confirmation is temporarily unavailable.
        </p>
      )}

      <footer className="mt-6 flex flex-wrap justify-end gap-3 border-t border-rack-border pt-5">
        <button
          type="button"
          onClick={onCancel}
          className={neutralButtonClass}
        >
          Cancel
        </button>

        <button
          type="button"
          disabled={!ready}
          onClick={onConfirm}
          className={
            approving
              ? approveButtonClass
              : rejectButtonClass
          }
        >
          {approving
            ? "Approve enrollment"
            : "Reject enrollment"}
        </button>
      </footer>
    </dialog>
  );
}

export function EnrollmentDecisionControls({
  record,
  ready,
  onRefresh,
}: EnrollmentDecisionControlsProps) {
  const queryClient = useQueryClient();

  const [selected, setSelected] =
    useState<DecisionConfirmation | null>(null);

  const [busy, setBusy] =
    useState(false);

  const [needsRefresh, setNeedsRefresh] =
    useState(false);

  const [notice, setNotice] =
    useState<DecisionNotice | null>(null);

  // A synchronous lock prevents duplicate event
  // submissions before React commits state updates.
  const operationLock = useRef(false);

  const active = useRef(false);

  const requestController =
    useRef<AbortController | null>(null);

  const refreshController =
    useRef<AbortController | null>(null);

  useLayoutEffect(() => {
    active.current = true;

    return () => {
      active.current = false;

      // Client cancellation cannot undo a decision
      // already committed by the appliance.
      requestController.current?.abort();
      refreshController.current?.abort();
    };
  }, []);

  const pending =
    record.state === "pending";

  const identity =
    confirmationIdentity(record);

  const matchingConfirmation =
    selected !== null &&
    selected.identity === identity;

  // Permanently retire the previous confirmation
  // when the request changes or leaves pending.
  //
  // A later pending response must not reopen an
  // already invalidated confirmation.
  useLayoutEffect(() => {
    if (
      selected !== null &&
      (!pending || !matchingConfirmation)
    ) {
      setSelected(null);
    }
  }, [
    selected,
    pending,
    matchingConfirmation,
  ]);

  const canDecide =
    pending &&
    ready &&
    !busy &&
    !needsRefresh;

  const canConfirm =
    canDecide &&
    matchingConfirmation;

  async function refreshAuthoritativeState():
    Promise<boolean> {
    if (
      !active.current ||
      !onlineManager.isOnline()
    ) {
      return false;
    }

    try {
      // Cancel reads that may have started before
      // the decision completed.
      await queryClient.cancelQueries({
        queryKey: enrollmentKeys.detail(record.id),
        exact: true,
      });

      if (!active.current) {
        return false;
      }

      // Mark every enrollment view stale without
      // starting additional background requests.
      await queryClient.invalidateQueries({
        queryKey: enrollmentKeys.all,
        refetchType: "none",
      });

      if (
        !active.current ||
        !onlineManager.isOnline()
      ) {
        return false;
      }

      const controller =
        new AbortController();

      refreshController.current = controller;

      const interrupted = new Promise<boolean>(
        (resolve) => {
          controller.signal.addEventListener(
            "abort",
            () => {
              // Resolve the recovery operation even
              // if the query's refetch promise has
              // paused while waiting for connectivity.
              resolve(false);

              if (active.current) {
                // Cancel only the enrollment detail
                // query. Do not affect unrelated
                // management queries or mutations.
                void queryClient.cancelQueries({
                  queryKey: enrollmentKeys.detail(record.id),
                  exact: true,
                }).catch(() => {
                  // Recovery already failed closed.
                });
              }
            },
            { once: true },
          );
        },
      );

      // Subscribe before dispatch so connectivity
      // changes during onRefresh cannot be missed.
      const unsubscribe =
        onlineManager.subscribe((online) => {
          if (!online) {
            controller.abort();
          }
        });

      try {
        if (
          !active.current ||
          !onlineManager.isOnline()
        ) {
          controller.abort();
          return false;
        }

        const refreshed = await Promise.race([
          interrupted,
          onRefresh(),
        ]);

        return (
          refreshed &&
          !controller.signal.aborted &&
          active.current &&
          onlineManager.isOnline()
        );
      } finally {
        unsubscribe();

        if (
          refreshController.current ===
          controller
        ) {
          refreshController.current = null;
        }
      }
    } catch {
      return false;
    }
  }

  async function submitDecision(
    action: DecisionAction,
  ): Promise<void> {
    if (
      !active.current ||
      !canConfirm ||
      selected?.action !== action ||
      operationLock.current
    ) {
      return;
    }

    if (!onlineManager.isOnline()) {
      setSelected(null);
      setNeedsRefresh(true);

      setNotice({
        tone: "warning",

        message:
          "The console is offline. No decision was submitted.",
      });

      return;
    }

    operationLock.current = true;

    setSelected(null);
    setBusy(true);
    setNeedsRefresh(true);
    setNotice(null);

    const controller =
      new AbortController();

    requestController.current = controller;

    // Invalidate existing cached data at dispatch,
    // including when the administrator navigates
    // away before the result arrives.
    void queryClient.invalidateQueries({
      queryKey: enrollmentKeys.all,
      refetchType: "none",
    });

    try {
      try {
        // Execute directly. Do not queue mutations
        // for later delivery or automatic retry.
        if (action === "approve") {
          await api.approveEnrollment(
            record.id,
            { signal: controller.signal },
          );
        } else {
          await api.rejectEnrollment(
            record.id,
            { signal: controller.signal },
          );
        }

        if (active.current) {
          setNotice({
            tone: "info",

            message:
              action === "approve"
                ? "Enrollment approval committed."
                : "Enrollment rejection committed.",
          });
        }
      } catch (error) {
        if (active.current) {
          setNotice(
            describeDecisionFailure(error),
          );
        }
      } finally {
        if (
          requestController.current ===
          controller
        ) {
          requestController.current = null;
        }
      }

      if (!active.current) {
        return;
      }

      // Never substitute the mutation response for
      // the latest appliance state. The agent may
      // already have completed an approved request.
      const refreshed =
        await refreshAuthoritativeState();

      if (active.current) {
        setNeedsRefresh(!refreshed);
      }
    } finally {
      operationLock.current = false;

      if (active.current) {
        setBusy(false);
      }
    }
  }

  async function retryRefresh(): Promise<void> {
    if (
      operationLock.current ||
      !active.current
    ) {
      return;
    }

    operationLock.current = true;
    setBusy(true);

    try {
      const refreshed =
        await refreshAuthoritativeState();

      if (active.current) {
        setNeedsRefresh(!refreshed);
      }
    } finally {
      operationLock.current = false;

      if (active.current) {
        setBusy(false);
      }
    }
  }

  if (
    !pending &&
    !notice &&
    !busy &&
    !needsRefresh
  ) {
    return null;
  }

  return (
    <section
      aria-label="Enrollment decision controls"
      className="mt-6 border-t border-rack-border pt-5"
    >
      {notice && (
        <StatusNotice tone={notice.tone}>
          {notice.message}
        </StatusNotice>
      )}

      {busy && (
        <p
          role="status"
          className="mb-4 text-sm text-rack-muted"
        >
          Submitting or refreshing enrollment
          information. Please do not repeat the
          decision.
        </p>
      )}

      {needsRefresh && !busy && (
        <>
          <StatusNotice tone="warning">
            Current enrollment state could not
            be verified. Further decisions are
            unavailable until a successful refresh.
          </StatusNotice>

          <button
            type="button"
            onClick={() => {
              void retryRefresh();
            }}
            className={`${neutralButtonClass} mb-4`}
          >
            Refresh enrollment state
          </button>
        </>
      )}

      {pending && (
        <>
          <h3 className="text-sm font-medium">
            Review enrollment request
          </h3>

          <p className="mt-2 text-sm leading-relaxed text-rack-muted">
            Verify the agent's request identity
            before approving or rejecting enrollment.
          </p>

          {!ready &&
          !busy &&
          !needsRefresh && (
            <p className="mt-2 text-sm text-rack-warning">
              Current enrollment information must
              be available before making a decision.
            </p>
          )}

          <div className="mt-4 flex flex-wrap gap-3">
            <button
              type="button"
              disabled={!canDecide}
              onClick={() => {
                setSelected({
                  action: "approve",
                  identity,
                });
              }}
              className={approveButtonClass}
            >
              <Check
                size={17}
                aria-hidden="true"
              />

              Approve
            </button>

            <button
              type="button"
              disabled={!canDecide}
              onClick={() => {
                setSelected({
                  action: "reject",
                  identity,
                });
              }}
              className={rejectButtonClass}
            >
              <X
                size={17}
                aria-hidden="true"
              />

              Reject
            </button>
          </div>
        </>
      )}

      {selected !== null &&
        pending &&
        matchingConfirmation && (
        <ConfirmationDialog
          record={record}
          action={selected.action}
          ready={canConfirm}
          onCancel={() => {
            setSelected(null);
          }}
          onConfirm={() => {
            void submitDecision(
              selected.action,
            );
          }}
        />
      )}
    </section>
  );
}