
import { useState } from "react";

import {
  Pause,
  Play,
  Trash2,
} from "lucide-react";

import type {
  MonitoringCheckID,
  MonitoringCheckStatus,
  MonitoringRevision,
} from "@rackos/api-client";

import {
  StatusNotice,
} from "../../components/StatusNotice";

import {
  useMonitoringMutation,
} from "./MonitoringMutationProvider";

import {
  requiresCreationReview,
} from "./MonitoringMutationNotice";

type LifecycleAction =
  | "enable"
  | "disable"
  | "delete";

interface LifecycleConfirmation {
  action: LifecycleAction;

  checkID: MonitoringCheckID;

  revision: MonitoringRevision;

  enabled: boolean;
}

interface MonitoringLifecycleControlsProps {
  check: MonitoringCheckStatus;

  ready: boolean;

  onDeleted(): void;
}

const actionLabels:
  Record<LifecycleAction, string> = {
    enable: "Enable check",
    disable: "Disable check",
    delete: "Delete check",
  };

const confirmationLabels:
  Record<LifecycleAction, string> = {
    enable: "Confirm enablement",
    disable: "Confirm disablement",
    delete: "Confirm deletion",
  };

const confirmationDescriptions:
  Record<LifecycleAction, string> = {
    enable:
      "Enable scheduled execution of this monitoring check. Outbound connections remain subject to the appliance destination policy.",

    disable:
      "Disable scheduled execution of this monitoring check. Existing configuration and retained execution history will be preserved.",

    delete:
      "Permanently delete this monitoring check and all associated execution history. This operation cannot be undone.",
  };

const buttonClass = [
  "inline-flex min-h-11 items-center gap-2",
  "rounded-lg border px-4 py-2",
  "text-sm font-medium",
  "disabled:cursor-not-allowed",
  "disabled:opacity-50",
].join(" ");

const actionClasses:
  Record<LifecycleAction, string> = {
    enable:
      "border-rack-success/40 text-rack-success hover:border-rack-success",

    disable:
      "border-rack-warning/40 text-rack-warning hover:border-rack-warning",

    delete:
      "border-rack-danger/40 text-rack-danger hover:border-rack-danger",
  };

function actionAllowed(
  action: LifecycleAction,
  check: MonitoringCheckStatus,
): boolean {
  switch (action) {
    case "enable":
      return !check.enabled;

    case "disable":
      return check.enabled;

    case "delete":
      return true;
  }
}

export function MonitoringLifecycleControls({
  check,
  ready,
  onDeleted,
}: MonitoringLifecycleControlsProps) {
  const mutation =
    useMonitoringMutation();

  const [selected, setSelected] =
    useState<
      LifecycleConfirmation | null
    >(null);

  const canSelect =
    ready &&
    !mutation.busy &&
    !mutation.needsRefresh &&
    !requiresCreationReview(
      mutation.outcome,
    );

  const selectionCurrent =
    selected !== null &&
    selected.checkID === check.id &&
    selected.revision === check.revision &&
    selected.enabled === check.enabled &&
    actionAllowed(
      selected.action,
      check,
    );

  function selectAction(
    action: LifecycleAction,
  ): void {
    if (
      !canSelect ||
      !actionAllowed(action, check)
    ) {
      return;
    }

    setSelected({
      action,

      checkID: check.id,

      revision: check.revision,

      enabled: check.enabled,
    });
  }

  async function confirmAction():
    Promise<void> {
    if (
      selected === null ||
      !canSelect ||
      !selectionCurrent
    ) {
      return;
    }

    const confirmation =
      selected;

    // A confirmation is consumed once.
    // Retrying requires a new explicit
    // administrator decision.
    setSelected(null);

    const outcome =
      await mutation.submit({
        action: confirmation.action,

        checkID: confirmation.checkID,

        expectedRevision:
          confirmation.revision,
      });

    if (
      outcome?.kind === "committed" &&
      outcome.action === "delete" &&
      outcome.checkID ===
        confirmation.checkID
    ) {
      onDeleted();
    }
  }

  const executionAction:
    LifecycleAction =
      check.enabled
        ? "disable"
        : "enable";

  const ExecutionIcon =
    check.enabled
      ? Pause
      : Play;

  return (
    <section
      aria-label="Administrative controls"

      className="mt-6 border-t border-rack-border pt-5"
    >
      <h3 className="text-sm font-medium">
        Administrative controls
      </h3>

      <p className="mt-2 text-sm leading-relaxed text-rack-muted">
        Manage scheduled execution or
        permanently remove this monitoring
        check.
      </p>

      {!ready &&
        !mutation.busy &&
        !mutation.needsRefresh && (
          <p className="mt-3 text-sm text-rack-warning">
            Current monitoring information
            must be available before making
            administrative changes.
          </p>
        )}

      <div className="mt-4 flex flex-wrap gap-3">
        <button
          type="button"

          disabled={!canSelect}

          onClick={() => {
            selectAction(
              executionAction,
            );
          }}

          className={`${buttonClass} ${actionClasses[executionAction]}`}
        >
          <ExecutionIcon
            size={17}
            aria-hidden="true"
          />

          {
            actionLabels[
              executionAction
            ]
          }
        </button>

        <button
          type="button"

          disabled={!canSelect}

          onClick={() => {
            selectAction("delete");
          }}

          className={`${buttonClass} ${actionClasses.delete}`}
        >
          <Trash2
            size={17}
            aria-hidden="true"
          />

          Delete check
        </button>
      </div>

      {selected !== null &&
        !selectionCurrent && (
          <div className="mt-5">
            <StatusNotice tone="warning">
              The monitoring configuration
              has changed since confirmation
              was requested. Review the
              current configuration and
              select the operation again.
            </StatusNotice>
          </div>
        )}

      {selected !== null &&
        selectionCurrent && (
          <section
            aria-label={
              confirmationLabels[
                selected.action
              ]
            }

            className={[
              "mt-5 rounded-lg border p-4",
              selected.action === "delete"
                ? "border-rack-danger/40 bg-rack-danger/5"
                : "border-rack-warning/40 bg-rack-warning/5",
            ].join(" ")}
          >
            <h4 className="font-medium">
              {
                confirmationLabels[
                  selected.action
                ]
              }
            </h4>

            <p className="mt-2 text-sm leading-relaxed text-rack-muted">
              {
                confirmationDescriptions[
                  selected.action
                ]
              }
            </p>

            <dl className="mt-4 space-y-2 text-sm">
              <div>
                <dt className="text-xs text-rack-muted">
                  Check
                </dt>

                <dd className="mt-1 break-all">
                  <bdi dir="auto">
                    {check.name}
                  </bdi>
                </dd>
              </div>

              <div>
                <dt className="text-xs text-rack-muted">
                  Expected revision
                </dt>

                <dd className="mt-1 font-mono">
                  {selected.revision}
                </dd>
              </div>
            </dl>

            <div className="mt-5 flex flex-wrap justify-end gap-3">
              <button
                type="button"

                onClick={() => {
                  setSelected(null);
                }}

                className={`${buttonClass} border-rack-border text-rack-muted hover:text-rack-primary`}
              >
                Cancel
              </button>

              <button
                type="button"

                disabled={!canSelect}

                onClick={() => {
                  void confirmAction();
                }}

                className={`${buttonClass} ${actionClasses[selected.action]}`}
              >
                {
                  confirmationLabels[
                    selected.action
                  ]
                }
              </button>
            </div>
          </section>
        )}
    </section>
  );
}
