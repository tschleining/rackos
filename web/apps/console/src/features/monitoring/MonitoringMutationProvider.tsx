
import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type PropsWithChildren,
} from "react";

import {
  onlineManager,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";

import {
  APIError,
  type MonitoringCheckID,
  type MonitoringCreateRequest,
  type MonitoringRevision,
  type MonitoringUpdateRequest,
} from "@rackos/api-client";

import { api } from "../../app/services";

import {
  monitoringKeys,
} from "../../hooks/useMonitoring";

export type MonitoringMutationCommand =
  | {
      action: "create";
      config: MonitoringCreateRequest;
    }
  | {
      action: "update";
      checkID: MonitoringCheckID;
      request: MonitoringUpdateRequest;
    }
  | {
      action: "enable" | "disable" | "delete";
      checkID: MonitoringCheckID;
      expectedRevision: MonitoringRevision;
    };

export type MonitoringMutationPhase =
  | "idle"
  | "submitting"
  | "refreshing"
  | "refresh-required";

export type MonitoringMutationOutcome =
  | {
      kind: "committed";

      action:
        MonitoringMutationCommand["action"];

      checkID: MonitoringCheckID;
    }
  | {
      kind: "failed";

      action:
        MonitoringMutationCommand["action"];

      error: unknown;
    }
  | {
      kind: "not-submitted";

      action:
        MonitoringMutationCommand["action"];

      reason: "offline";
    };

/**
 * A failed creation may have committed even
 * when no successful response was received.
 */
export function requiresCreationReview(
  outcome: MonitoringMutationOutcome | null,
): boolean {
  if (
    outcome?.kind !== "failed" ||
    outcome.action !== "create"
  ) {
    return false;
  }

  const error = outcome.error;

  if (error instanceof APIError) {
    if (
      error.kind === "invalid-request"
    ) {
      return false;
    }

    if (
      error.kind === "http" &&
      error.status !== null &&
      [
        400,
        401,
        403,
        404,
        409,
        413,
        415,
      ].includes(error.status)
    ) {
      return false;
    }
  }

  return true;
}

interface MonitoringMutationContextValue {
  phase: MonitoringMutationPhase;

  busy: boolean;
  needsRefresh: boolean;

  outcome:
    MonitoringMutationOutcome | null;

  submit(
    command: MonitoringMutationCommand,
  ): Promise<MonitoringMutationOutcome | null>;

  refresh(): Promise<boolean>;

  acknowledgeCreationReview(): boolean;

  clearOutcome(): void;
}

const MonitoringMutationContext =
  createContext<
    MonitoringMutationContextValue | null
  >(null);

/**
 * Undefined means that no recovery is required.
 *
 * Null means a collection refresh is required,
 * but a specific resource identity is unavailable.
 * This occurs following uncertain creation.
 */
type RecoveryTarget =
  MonitoringCheckID | null | undefined;

function snapshotCommand(
  command: MonitoringMutationCommand,
): MonitoringMutationCommand {
  switch (command.action) {
    case "create":
      return {
        ...command,
        config: {
          ...command.config,
        },
      };

    case "update":
      return {
        ...command,
        request: {
          ...command.request,
        },
      };

    default:
      return {
        ...command,
      };
  }
}

/**
 * Execute directly rather than queueing an
 * administrative mutation for later delivery.
 */
async function executeMutation(
  command: MonitoringMutationCommand,
  signal: AbortSignal,
): Promise<MonitoringCheckID> {
  const options = { signal };

  switch (command.action) {
    case "create": {
      const created =
        await api.createMonitoringCheck(
          command.config,
          options,
        );

      return created.id;
    }

    case "update": {
      const updated =
        await api.updateMonitoringCheck(
          command.checkID,
          command.request,
          options,
        );

      return updated.id;
    }

    case "enable": {
      const enabled =
        await api.enableMonitoringCheck(
          command.checkID,
          command.expectedRevision,
          options,
        );

      return enabled.id;
    }

    case "disable": {
      const disabled =
        await api.disableMonitoringCheck(
          command.checkID,
          command.expectedRevision,
          options,
        );

      return disabled.id;
    }

    case "delete":
      await api.deleteMonitoringCheck(
        command.checkID,
        command.expectedRevision,
        options,
      );

      return command.checkID;
  }
}

function isMissingCheck(
  error: unknown,
): boolean {
  return (
    error instanceof APIError &&
    error.kind === "http" &&
    error.status === 404
  );
}

/**
 * Cancel outstanding monitoring reads and
 * invalidate the existing namespace without
 * automatically refetching accumulated history.
 */
async function invalidateMonitoringReads(
  client: QueryClient,
  isActive: () => boolean,
): Promise<void> {
  await client.cancelQueries({
    queryKey: monitoringKeys.all,
  });

  if (!isActive()) {
    return;
  }

  await client.invalidateQueries({
    queryKey: monitoringKeys.all,

    refetchType: "none",
  });
}

/**
 * Recover authoritative monitoring information.
 *
 * Recovery never replays the original mutation.
 */
async function refreshMonitoringCache(
  client: QueryClient,
  checkID: MonitoringCheckID | null,
  signal: AbortSignal,
  isActive: () => boolean,
): Promise<boolean> {
  let interrupted = false;

  function canContinue(): boolean {
    return (
      !interrupted &&
      !signal.aborted &&
      isActive() &&
      onlineManager.isOnline()
    );
  }

  function interrupt(): void {
    interrupted = true;

    // Cancel recovery reads even if a query
    // has paused while waiting for connectivity.
    void client.cancelQueries({
      queryKey: monitoringKeys.list(),
      exact: true,
    }).catch(() => {
      // Recovery already failed closed.
    });

    if (checkID !== null) {
      void client.cancelQueries({
        queryKey: monitoringKeys.detail(
          checkID,
        ),

        exact: true,
      }).catch(() => {
        // Recovery already failed closed.
      });
    }
  }

  if (!canContinue()) {
    return false;
  }

  signal.addEventListener(
    "abort",
    interrupt,
    { once: true },
  );

  const unsubscribe =
    onlineManager.subscribe((online) => {
      if (!online) {
        interrupt();
      }
    });

  try {
    // Cancel reads that may have started
    // before the mutation committed.
    await invalidateMonitoringReads(
      client,
      isActive,
    );

    if (!canContinue()) {
      return false;
    }

    const collection =
      await client.fetchQuery({
        queryKey: monitoringKeys.list(),

        queryFn: ({ signal }) =>
          api.listMonitoringChecks({
            signal,
          }),

        staleTime: 0,

        retry: false,

        // Do not queue recovery while offline.
        // Connectivity is checked independently.
        networkMode: "always",
      });

    if (!canContinue()) {
      return false;
    }

    if (checkID === null) {
      return true;
    }

    const listedCheck =
      collection.checks.find(
        (check) => check.id === checkID,
      );

    try {
      const detail =
        await client.fetchQuery({
          queryKey: monitoringKeys.detail(
            checkID,
          ),

          queryFn: ({ signal }) =>
            api.getMonitoringCheck(
              checkID,
              { signal },
            ),

          staleTime: 0,

          retry: false,

          networkMode: "always",
        });

      if (!canContinue()) {
        return false;
      }

      // Separate reads do not share a
      // database snapshot. If configuration
      // changed between them, require
      // another authoritative refresh.
      return (
        listedCheck !== undefined &&
        detail.id === checkID &&
        detail.revision ===
          listedCheck.revision
      );
    } catch (error) {
      if (
        !canContinue() ||
        !isMissingCheck(error) ||
        listedCheck !== undefined
      ) {
        return false;
      }

      // Both authoritative reads agree that
      // this resource is no longer present.
      //
      // Retained execution history is no
      // longer accessible after deletion.
      client.removeQueries({
        queryKey: monitoringKeys.history(
          checkID,
        ),

        exact: true,
      });

      return true;
    }
  } catch {
    return false;
  } finally {
    unsubscribe();

    signal.removeEventListener(
      "abort",
      interrupt,
    );
  }
}

export function MonitoringMutationProvider({
  children,
}: PropsWithChildren) {
  const client = useQueryClient();

  const [phase, setPhase] =
    useState<MonitoringMutationPhase>(
      "idle",
    );

  const [outcome, setOutcome] =
    useState<
      MonitoringMutationOutcome | null
    >(null);

  /**
   * Synchronous refs enforce submission
   * locking before React state updates.
   */
  const operationLock =
    useRef(false);

  const recoveryTarget =
    useRef<RecoveryTarget>(undefined);

  const creationReviewRequired =
  useRef(false);

  const activeLease =
    useRef<object | null>(null);

  const requestController =
    useRef<AbortController | null>(null);

  useLayoutEffect(() => {
    const lease = {};

    activeLease.current = lease;

    return () => {
      if (
        activeLease.current !== lease
      ) {
        return;
      }

      activeLease.current = null;

      requestController.current?.abort();

      requestController.current = null;

      operationLock.current = false;

      recoveryTarget.current = undefined;

      creationReviewRequired.current = false;
    };
  }, []);

  async function submit(
    command: MonitoringMutationCommand,
  ): Promise<
    MonitoringMutationOutcome | null
  > {
    const lease =
      activeLease.current;

    if (
      lease === null ||
      operationLock.current ||
      recoveryTarget.current !== undefined ||
      creationReviewRequired.current
    ) {
      return null;
    }

    const requested =
      snapshotCommand(command);

    if (!onlineManager.isOnline()) {
      const unavailable:
        MonitoringMutationOutcome = {
          kind: "not-submitted",

          action: requested.action,

          reason: "offline",
        };

      setOutcome(unavailable);

      return unavailable;
    }

    const isActive = () =>
      activeLease.current === lease;

    operationLock.current = true;

    recoveryTarget.current =
      requested.action === "create"
        ? null
        : requested.checkID;

    const controller =
      new AbortController();

    requestController.current =
      controller;

    setOutcome(null);
    setPhase("submitting");

    try {
      let result:
        MonitoringMutationOutcome;

      try {
        await invalidateMonitoringReads(
          client,
          isActive,
        );

        if (!isActive()) {
          return null;
        }

        if (!onlineManager.isOnline()) {
          result = {
            kind: "not-submitted",

            action: requested.action,

            reason: "offline",
          };
        } else {
          const checkID =
            await executeMutation(
              requested,
              controller.signal,
            );

          if (!isActive()) {
            return null;
          }

          recoveryTarget.current =
            checkID;

          result = {
            kind: "committed",

            action: requested.action,

            checkID,
          };
        }
      } catch (error) {
        result = {
          kind: "failed",

          action: requested.action,

          error,
        };
      }

      if (!isActive()) {
        return null;
      }

      creationReviewRequired.current =
      requiresCreationReview(result);

      setOutcome(result);
      setPhase("refreshing");

      const refreshed =
        await refreshMonitoringCache(
          client,

          recoveryTarget.current ?? null,

          controller.signal,

          isActive,
        );

      if (!isActive()) {
        return null;
      }

      if (refreshed) {
        recoveryTarget.current =
          undefined;

        setPhase("idle");
      } else {
        setPhase("refresh-required");
      }

      return result;
    } finally {
      if (isActive()) {
        operationLock.current = false;

        if (
          requestController.current ===
          controller
        ) {
          requestController.current = null;
        }
      }
    }
  }

  /**
   * Retry only the authoritative read operation.
   *
   * The previously attempted mutation is never
   * automatically submitted again.
   */
  async function refresh():
    Promise<boolean> {
    const lease =
      activeLease.current;

    const target =
      recoveryTarget.current;

    if (
      lease === null ||
      operationLock.current ||
      target === undefined ||
      !onlineManager.isOnline()
    ) {
      return false;
    }

    const isActive = () =>
      activeLease.current === lease;

    operationLock.current = true;

    const controller =
      new AbortController();

    requestController.current =
      controller;

    setPhase("refreshing");

    try {
      const refreshed =
        await refreshMonitoringCache(
          client,

          target,

          controller.signal,

          isActive,
        );

      if (!isActive()) {
        return false;
      }

      if (refreshed) {
        recoveryTarget.current =
          undefined;

        setPhase("idle");
      } else {
        setPhase("refresh-required");
      }

      return refreshed;
    } finally {
      if (isActive()) {
        operationLock.current = false;

        if (
          requestController.current ===
          controller
        ) {
          requestController.current = null;
        }
      }
    }
  }


function acknowledgeCreationReview():
  boolean {
  if (
    activeLease.current === null ||
    operationLock.current ||
    recoveryTarget.current !== undefined ||
    !creationReviewRequired.current ||
    !onlineManager.isOnline()
  ) {
    return false;
  }

  const collection =
    client.getQueryState(
      monitoringKeys.list(),
    );

  // Acknowledgment requires a successful
  // collection read, not merely cached data
  // remaining from a failed request.
  if (
    collection === undefined ||
    collection.data === undefined ||
    collection.status !== "success" ||
    collection.fetchStatus !== "idle" ||
    collection.isInvalidated
  ) {
    return false;
  }

  creationReviewRequired.current = false;

  setOutcome(null);

  return true;
}

function clearOutcome(): void {
  if (
    activeLease.current !== null &&
    !operationLock.current &&
    !creationReviewRequired.current
  ) {
    setOutcome(null);
  }
}


  return (
    <MonitoringMutationContext.Provider
      value={{
        phase,

        busy:
          phase === "submitting" ||
          phase === "refreshing",

        needsRefresh:
          phase === "refresh-required",

        outcome,

        submit,
        refresh,
        acknowledgeCreationReview,
        clearOutcome,
      }}
    >
      {children}
    </MonitoringMutationContext.Provider>
  );
}

export function useMonitoringMutation():
  MonitoringMutationContextValue {
  const context = useContext(
    MonitoringMutationContext,
  );

  if (context === null) {
    throw new Error(
      "useMonitoringMutation must be used within MonitoringMutationProvider",
    );
  }

  return context;
}
