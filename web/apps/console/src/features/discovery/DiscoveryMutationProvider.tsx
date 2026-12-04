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
} from "@rackos/api-client";

import { api } from "../../app/services";
import { discoveryKeys } from "../../hooks/useDiscovery";
import { describeAPIError } from "../../lib/apiErrors";

type Phase =
  | "idle"
  | "working"
  | "refresh-required"
  | "review";

type Operation = (
  signal: AbortSignal,
) => Promise<unknown>;

interface MutationContext {
  phase: Phase;
  message: string | null;

  submit(
    operation: Operation,
    successMessage: string,
  ): Promise<void>;

  refresh(): Promise<void>;

  acknowledge(): void;
}

const DiscoveryMutationContext =
  createContext<MutationContext | null>(
    null,
  );

export function DiscoveryMutationProvider({
  children,
}: PropsWithChildren) {
  const client = useQueryClient();

  const [phase, setPhase] =
    useState<Phase>("idle");

  const [message, setMessage] =
    useState<string | null>(null);

  const lease =
    useRef<object | null>(null);

  const controller =
    useRef<AbortController | null>(null);

  const locked = useRef(false);
  const requiresReview = useRef(false);

  useLayoutEffect(() => {
    const current = {};

    lease.current = current;

    return () => {
      if (lease.current === current) {
        lease.current = null;
        controller.current?.abort();

        controller.current = null;
        locked.current = false;
      }
    };
  }, []);

  async function run(
    operation?: Operation,
    successMessage?: string,
  ): Promise<void> {
    const current = lease.current;

    if (
      current === null ||
      locked.current
    ) {
      return;
    }

    if (!onlineManager.isOnline()) {
      setMessage(
        "The appliance is offline. No request was submitted.",
      );

      return;
    }

    const isActive = () =>
      lease.current === current;

    const request =
      new AbortController();

    locked.current = true;
    controller.current = request;

    setPhase("working");

    if (operation !== undefined) {
      requiresReview.current = false;
      setMessage(null);
    }

    try {
      await client.cancelQueries({
        queryKey: discoveryKeys.all,
      });

      if (!isActive()) {
        return;
      }

      await client.invalidateQueries({
        queryKey: discoveryKeys.all,
        refetchType: "none",
      });

      if (!isActive()) {
        return;
      }

      if (operation !== undefined) {
        try {
          if (!onlineManager.isOnline()) {
            throw new Error(
              "Connection unavailable",
            );
          }

          await operation(request.signal);

          if (!isActive()) {
            return;
          }

          setMessage(
            successMessage ?? null,
          );
        } catch (error) {
          if (!isActive()) {
            return;
          }

          requiresReview.current = true;

          const description =
            error instanceof APIError &&
            error.status === 409
              ? "The job state changed or another discovery job is already running."
              : error instanceof APIError &&
                  error.status === 403
                ? "Discovery access was denied. Verify the appliance network authorization."
                : describeAPIError(error);

          setMessage(
            `${description} Review the current jobs before submitting another request.`,
          );
        }
      }

      // Recover authoritative state without
      // replaying the original mutation.
      const jobs = await api.listDiscoveryJobs({
        signal: request.signal,
      });

      if (!isActive()) {
        return;
      }

      await client.cancelQueries({
        queryKey: discoveryKeys.all,
      });

      if (!isActive()) {
        return;
      }

      client.setQueryData(
        discoveryKeys.list(),
        jobs,
      );

      setPhase(
        requiresReview.current
          ? "review"
          : "idle",
      );
    } catch {
      if (isActive()) {
        setPhase("refresh-required");
      }
    } finally {
      if (isActive()) {
        controller.current = null;
        locked.current = false;
      }
    }
  }

  async function submit(
    operation: Operation,
    successMessage: string,
  ): Promise<void> {
    if (
      phase !== "idle" ||
      requiresReview.current
    ) {
      return;
    }

    await run(
      operation,
      successMessage,
    );
  }

  async function refresh(): Promise<void> {
    if (phase === "refresh-required") {
      await run();
    }
  }

  function acknowledge(): void {
    if (
      phase !== "review" ||
      locked.current ||
      !onlineManager.isOnline()
    ) {
      return;
    }

    const state = client.getQueryState(
      discoveryKeys.list(),
    );

    if (
      state?.status !== "success" ||
      state.fetchStatus !== "idle" ||
      state.isInvalidated
    ) {
      return;
    }

    requiresReview.current = false;

    setMessage(null);
    setPhase("idle");
  }

  return (
    <DiscoveryMutationContext.Provider
      value={{
        phase,
        message,
        submit,
        refresh,
        acknowledge,
      }}
    >
      {children}
    </DiscoveryMutationContext.Provider>
  );
}

export function useDiscoveryMutation() {
  const context = useContext(
    DiscoveryMutationContext,
  );

  if (context === null) {
    throw new Error(
      "Discovery mutation provider is required",
    );
  }

  return context;
}