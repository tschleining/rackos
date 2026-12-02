
import {
  useLayoutEffect,
  useRef,
} from "react";

import {
  ArrowLeft,
} from "lucide-react";

import {
  Link,
  useNavigate,
} from "react-router";

import type {
  MonitoringCheckConfig,
} from "@rackos/api-client";

import {
  PageHeader,
} from "../components/PageHeader";

import {
  StatusNotice,
} from "../components/StatusNotice";

import {
  MonitoringCheckForm,
} from "../features/monitoring/MonitoringCheckForm";

import {
  requiresCreationReview,
} from "../features/monitoring/MonitoringMutationNotice";

import {
  useMonitoringMutation,
} from "../features/monitoring/MonitoringMutationProvider";

export function MonitoringCreatePage() {
  const navigate =
    useNavigate();

  const mutation =
    useMonitoringMutation();

  const activeLease =
    useRef<object | null>(null);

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

  const reviewRequired =
    requiresCreationReview(
      mutation.outcome,
    );

  async function createCheck(
    config: MonitoringCheckConfig,
  ): Promise<void> {
    const lease =
      activeLease.current;

    if (
      lease === null ||
      mutation.busy ||
      mutation.needsRefresh ||
      reviewRequired
    ) {
      return;
    }

    const outcome =
      await mutation.submit({
        action: "create",

        config,
      });

    // An operation may finish after navigation.
    // Do not redirect an administrator who has
    // already left this page.
    if (
      activeLease.current !== lease
    ) {
      return;
    }

    if (
      outcome?.kind === "committed" &&
      outcome.action === "create"
    ) {
      void navigate(
        `/monitoring/${outcome.checkID}`,

        {
          replace: true,
        },
      );
    }
  }

  return (
    <>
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

      <PageHeader
        title="Create monitoring check"
        description="Configure a new appliance-native health check."
      />

      <StatusNotice>
        <p className="font-medium">
          New checks are created disabled.
        </p>

        <p className="mt-1">
          Creating a check does not initiate
          monitoring connections. Execution
          must be enabled separately.
        </p>
      </StatusNotice>

      <div className="max-w-4xl">
        <MonitoringCheckForm
          submitLabel="Create check"

          cancelTo="/monitoring"

          disabled={
            mutation.needsRefresh ||
            reviewRequired
          }

          busy={mutation.busy}

          onSubmit={createCheck}
        />
      </div>
    </>
  );
}
