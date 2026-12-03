import { useState } from "react";

import {
  MAX_CONNECTORS,
  type ConnectorID,
} from "@rackos/api-client";

import {
  Plus,
  Plug,
} from "lucide-react";

import { api } from "../app/services";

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
  useConnectors,
} from "../hooks/useConnectors";

import {
  ConnectorDetails,
} from "../features/connectors/ConnectorDetails";

import {
  ConnectorForm,
  type ConnectorFormSubmission,
} from "../features/connectors/ConnectorForm";

import {
  useConnectorMutation,
} from "../features/connectors/ConnectorMutationProvider";

const panelClass =
  "rounded-xl border border-rack-border bg-rack-surface";

export function ConnectorsPage() {
  const query = useConnectors();

  const mutation = useConnectorMutation();

  const [selected, setSelected] =
    useState<ConnectorID | null>(null);

  const [creating, setCreating] =
    useState(false);

  const data = query.data;

  const ready =
    query.isSuccess &&
    !query.isFetching &&
    !query.isPaused &&
    !mutation.blocked;

  const atCapacity =
    (data?.total ?? 0) >= MAX_CONNECTORS;

  function create(
    submission: ConnectorFormSubmission,
  ): void {
    if (
      !ready ||
      atCapacity ||
      submission.mode !== "create"
    ) {
      return;
    }

    void mutation.submit(
      async (signal) => {
        const connector =
          await api.createConnector(
            submission.config,
            { signal },
          );

        return connector.id;
      },

      null,
      "Connector created. Configure credentials before enabling collection.",
    );

    setCreating(false);
  }

  function selectConnector(
    id: ConnectorID,
  ): void {
    setCreating(false);
    setSelected(id);
  }

  return (
    <>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <PageHeader
          title="Connectors"
          description="Connect RackOS to external infrastructure platforms using read-only native integrations."
        />

        <div className="flex flex-wrap gap-3">
          <RefreshButton
            isFetching={query.isFetching}
            isPaused={query.isPaused}
            onRefresh={() => {
              void query.refetch();
            }}
          />

          <button
            type="button"
            disabled={
              !ready ||
              atCapacity ||
              creating
            }
            onClick={() => {
              setSelected(null);
              setCreating(true);
            }}
            className="inline-flex min-h-11 items-center gap-2 rounded-lg bg-rack-accent px-4 py-2 text-sm font-semibold text-rack-background disabled:opacity-50"
          >
            <Plus
              size={17}
              aria-hidden="true"
            />

            Add connector
          </button>
        </div>
      </div>

      <QueryFailureNotice
        query={query}
        resource="connectors"
        hasData={data !== undefined}
      />

      {mutation.message !== null && (
        <StatusNotice
          tone={
            mutation.phase === "review" ||
            mutation.phase === "refresh-required"
              ? "warning"
              : "info"
          }
        >
          {mutation.message}
        </StatusNotice>
      )}

      {mutation.phase === "working" && (
        <StatusNotice>
          Updating connector configuration
          and refreshing appliance state.
        </StatusNotice>
      )}

      {mutation.phase === "refresh-required" && (
        <StatusNotice tone="warning">
          <p>
            The appliance state could not be refreshed.
            Further changes are temporarily blocked.
          </p>

          <button
            type="button"
            onClick={() => {
              void mutation.refresh();
            }}
            className="mt-3 rounded-lg border border-current px-3 py-2"
          >
            Refresh appliance state
          </button>
        </StatusNotice>
      )}

      {mutation.phase === "review" && (
        <StatusNotice tone="warning">
          <p>
            Review the refreshed connector inventory
            before submitting another change.
            The previous operation will not be
            automatically repeated.
          </p>

          <button
            type="button"
            disabled={
              !query.isSuccess ||
              query.isFetching ||
              query.isPaused
            }
            onClick={
              mutation.acknowledgeReview
            }
            className="mt-3 rounded-lg border border-current px-3 py-2 disabled:opacity-50"
          >
            Acknowledge and continue
          </button>
        </StatusNotice>
      )}

      {atCapacity && (
        <StatusNotice tone="warning">
          The appliance has reached its connector
          capacity of {MAX_CONNECTORS}.
        </StatusNotice>
      )}

      {data === undefined ? (
        <PageState
          title={
            query.isPending
              ? "Loading connectors"
              : "Connectors unavailable"
          }
          description="Retrieve the appliance connector inventory."
          loading={
            query.isPending &&
            !query.isPaused
          }
          error={query.isError}
          onRetry={() => {
            void query.refetch();
          }}
        />
      ) : (
        <div className="grid items-start gap-6 xl:grid-cols-[20rem_minmax(0,1fr)]">
          <section
            aria-label="Configured connectors"
            className={panelClass}
          >
            <div className="border-b border-rack-border p-5">
              <h2 className="font-medium">
                Configured connectors
              </h2>

              <p className="mt-1 text-sm text-rack-muted">
                {data.total} of {MAX_CONNECTORS}
              </p>
            </div>

            {data.connectors.length === 0 ? (
              <div className="p-6 text-center">
                <Plug
                  size={32}
                  aria-hidden="true"
                  className="mx-auto mb-3 text-rack-muted"
                />

                <p className="font-medium">
                  No connectors configured
                </p>

                <p className="mt-2 text-sm text-rack-muted">
                  Add a Proxmox connector
                  to begin collecting
                  infrastructure information.
                </p>
              </div>
            ) : (
              <div className="divide-y divide-rack-border">
                {data.connectors.map((connector) => (
                  <button
                    key={connector.id}
                    type="button"
                    aria-pressed={
                      selected === connector.id
                    }
                    onClick={() => {
                      selectConnector(
                        connector.id,
                      );
                    }}
                    className={[
                      "block w-full p-5 text-left",
                      selected === connector.id
                        ? "bg-rack-accent/10"
                        : "hover:bg-rack-background/50",
                    ].join(" ")}
                  >
                    <p className="break-all font-medium text-rack-accent">
                      {connector.name}
                    </p>

                    <p className="mt-1 text-xs text-rack-muted">
                      Proxmox VE
                    </p>

                    <p className="mt-2 break-all font-mono text-xs text-rack-muted">
                      {connector.address}:
                      {connector.port}
                    </p>

                    <p className="mt-3 text-xs">
                      {connector.enabled
                        ? "Enabled"
                        : "Disabled"}

                      {" · "}

                      {connector.credentials_provisioned
                        ? "Credentials configured"
                        : "Credentials required"}
                    </p>
                  </button>
                ))}
              </div>
            )}
          </section>

          <div className="min-w-0">
            {creating ? (
              <ConnectorForm
                mode="create"
                initial={null}
                blocked={!ready || atCapacity}
                onSave={create}
                onCancel={() => {
                  setCreating(false);
                }}
              />
            ) : selected !== null ? (
              <ConnectorDetails
                key={selected}
                id={selected}
                onClose={() => {
                  setSelected(null);
                }}
              />
            ) : (
              <PageState
                title="Select a connector"
                description="Select an existing connector to view its configuration, or add a new connector."
                icon={Plug}
              />
            )}
          </div>
        </div>
      )}
    </>
  );
}