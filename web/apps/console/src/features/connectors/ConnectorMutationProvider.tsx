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
} from "@tanstack/react-query";

import {
  APIError,
  type ConnectorID,
} from "@rackos/api-client";

import { api } from "../../app/services";
import { connectorKeys } from "../../hooks/useConnectors";
import { describeAPIError } from "../../lib/apiErrors";

type MutationPhase =
  | "idle"
  | "working"
  | "refresh-required"
  | "review";

type Operation = (
  signal: AbortSignal,
) => Promise<ConnectorID>;

interface PendingRecovery {
  target: ConnectorID | null;
  review: boolean;
}

interface ConnectorMutationContextValue {
  phase: MutationPhase;
  blocked: boolean;
  message: string | null;

  submit(
    operation: Operation,
    target: ConnectorID | null,
    successMessage: string,
  ): Promise<void>;

  refresh(): Promise<void>;
  acknowledgeReview(): void;
}

const ConnectorMutationContext =
  createContext<ConnectorMutationContextValue | null>(
    null,
  );

export function ConnectorMutationProvider({
  children,
}: PropsWithChildren) {
  const client = useQueryClient();

  const [phase, setPhase] =
    useState<MutationPhase>("idle");

  const [message, setMessage] =
    useState<string | null>(null);

  const lease = useRef<object | null>(null);
  const locked = useRef(false);

  const controller =
    useRef<AbortController | null>(null);

  const pending =
    useRef<PendingRecovery | null>(null);

  useLayoutEffect(() => {
    const activeLease = {};

    lease.current = activeLease;

    return () => {
      if (lease.current === activeLease) {
        lease.current = null;
        controller.current?.abort();

        controller.current = null;
        pending.current = null;
        locked.current = false;
      }
    };
  }, []);

  async function recover(
    recovery: PendingRecovery,
    signal: AbortSignal,
    isActive: () => boolean,
  ): Promise<boolean> {
    const canContinue = () =>
      isActive() &&
      !signal.aborted &&
      onlineManager.isOnline();

    try {
      if (!canContinue()) {
        return false;
      }

      await client.cancelQueries({
        queryKey: connectorKeys.all,
      });

      if (!canContinue()) {
        return false;
      }

      await client.invalidateQueries({
        queryKey: connectorKeys.all,
        refetchType: "none",
      });

      const list = await api.listConnectors({
        signal,
      });

      const target = recovery.target;

      const listed = target === null
        ? undefined
        : list.connectors.find(
            (item) => item.id === target,
          );

      const detail = listed === undefined
        ? null
        : await api.getConnector(
            listed.id,
            { signal },
          );

      if (
        !canContinue() ||
        (
          listed !== undefined &&
          detail?.revision !== listed.revision
        )
      ) {
        return false;
      }

      // Discard reads that may have started
      // before the administrative change.
      await client.cancelQueries({
        queryKey: connectorKeys.all,
      });

      if (!canContinue()) {
        return false;
      }

      client.setQueryData(
        connectorKeys.list(),
        list,
      );

      if (detail !== null) {
        client.setQueryData(
          connectorKeys.detail(detail.id),
          detail,
        );
      } else if (target !== null) {
        client.removeQueries({
          queryKey: connectorKeys.detail(target),
          exact: true,
        });

        client.removeQueries({
          queryKey: connectorKeys.history(target),
          exact: true,
        });
      }

      return true;
    } catch {
      return false;
    }
  }

  function completeRecovery(
    recovery: PendingRecovery,
    refreshed: boolean,
  ): void {
    if (!refreshed) {
      setPhase("refresh-required");
      return;
    }

    if (recovery.review) {
      setPhase("review");
      return;
    }

    pending.current = null;
    setPhase("idle");
  }

  async function submit(
    operation: Operation,
    target: ConnectorID | null,
    successMessage: string,
  ): Promise<void> {
    const activeLease = lease.current;

    if (
      activeLease === null ||
      locked.current ||
      pending.current !== null
    ) {
      return;
    }

    if (!onlineManager.isOnline()) {
      setMessage(
        "The appliance is offline. No change was submitted.",
      );

      return;
    }

    const isActive = () =>
      lease.current === activeLease;

    const request = new AbortController();

    const recovery: PendingRecovery = {
      target,
      review: false,
    };

    locked.current = true;
    pending.current = recovery;
    controller.current = request;

    setPhase("working");
    setMessage(null);

    try {
      try {
        recovery.target =
          await operation(request.signal);

        if (!isActive()) {
          return;
        }

        setMessage(successMessage);
      } catch (error) {
        if (!isActive()) {
          return;
        }

        recovery.review = true;

        setMessage(
          error instanceof APIError &&
          error.status === 409
            ? "The appliance rejected the change. The configuration or credential state may have changed. Review the current connector before trying again."
            : `${describeAPIError(error)} Review the current configuration before submitting another change.`,
        );
      }

      const refreshed = await recover(
        recovery,
        request.signal,
        isActive,
      );

      if (isActive()) {
        completeRecovery(
          recovery,
          refreshed,
        );
      }
    } finally {
      if (isActive()) {
        locked.current = false;
        controller.current = null;
      }
    }
  }

  async function refresh(): Promise<void> {
    const recovery = pending.current;
    const activeLease = lease.current;

    if (
      recovery === null ||
      activeLease === null ||
      locked.current
    ) {
      return;
    }

    const isActive = () =>
      lease.current === activeLease;

    const request = new AbortController();

    locked.current = true;
    controller.current = request;
    setPhase("working");

    try {
      const refreshed = await recover(
        recovery,
        request.signal,
        isActive,
      );

      if (isActive()) {
        completeRecovery(
          recovery,
          refreshed,
        );
      }
    } finally {
      if (isActive()) {
        locked.current = false;
        controller.current = null;
      }
    }
  }

  function acknowledgeReview(): void {
    if (
      locked.current ||
      phase !== "review"
    ) {
      return;
    }

    const list = client.getQueryState(
      connectorKeys.list(),
    );

    if (
      list?.status !== "success" ||
      list.fetchStatus !== "idle" ||
      list.isInvalidated
    ) {
      return;
    }

    pending.current = null;
    setPhase("idle");
    setMessage(null);
  }

  return (
    <ConnectorMutationContext.Provider
      value={{
        phase,
        blocked: phase !== "idle",
        message,
        submit,
        refresh,
        acknowledgeReview,
      }}
    >
      {children}
    </ConnectorMutationContext.Provider>
  );
}

export function useConnectorMutation() {
  const context = useContext(
    ConnectorMutationContext,
  );

  if (context === null) {
    throw new Error(
      "Connector mutation provider is required",
    );
  }

  return context;
}