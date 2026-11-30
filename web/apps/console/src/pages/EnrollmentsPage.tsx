import { useState } from "react";

import {
  ChevronLeft,
  ChevronRight,
  ShieldCheck,
} from "lucide-react";

import { Link } from "react-router";

import type {
  EnrollmentCursor,
  EnrollmentQuery,
  EnrollmentState,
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
} from "../components/StatusNotice";

import {
  EnrollmentStateBadge,
} from "../features/enrollment/EnrollmentStateBadge";

import {
  EnrollmentMetadata,
} from "../features/enrollment/EnrollmentMetadata";

import {
  useEnrollments,
} from "../hooks/useEnrollments";

const PAGE_SIZE = 25;

type EnrollmentFilter =
  EnrollmentState | "all";

const filters: {
  value: EnrollmentFilter;
  label: string;
}[] = [
  { value: "pending", label: "Pending" },
  { value: "approved", label: "Approved" },
  { value: "rejected", label: "Rejected" },
  { value: "expired", label: "Expired" },
  { value: "completed", label: "Completed" },
  { value: "all", label: "All states" },
];

const paginationButtonClass = [
  "inline-flex min-h-10 items-center gap-2",
  "rounded-lg border border-rack-border",
  "px-3 py-2 text-sm font-medium text-rack-muted",
  "hover:border-rack-accent hover:text-rack-primary",
  "disabled:cursor-not-allowed disabled:opacity-50",
].join(" ");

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

export function EnrollmentsPage() {
  const [filter, setFilter] =
    useState<EnrollmentFilter>("pending");

  // A null cursor represents the first page.
  // Keep the cursors used to reach previous pages.
  const [cursors, setCursors] = useState<
    (EnrollmentCursor | null)[]
  >([null]);

  const cursor =
    cursors[cursors.length - 1] ?? null;

  const query: EnrollmentQuery = {
    limit: PAGE_SIZE,

    ...(filter !== "all"
      ? { state: filter }
      : {}),

    ...(cursor !== null
      ? { cursor }
      : {}),
  };

  const enrollments = useEnrollments(query);

  const data = enrollments.data;

  const nextCursor =
    data?.next_cursor ?? null;

  function changeFilter(
    nextFilter: EnrollmentFilter,
  ) {
    setFilter(nextFilter);
    setCursors([null]);
  }

  function previousPage() {
    setCursors((previous) =>
      previous.length > 1
        ? previous.slice(0, -1)
        : previous,
    );
  }

  function nextPage() {
    if (
      nextCursor === null ||
      enrollments.isFetching ||
      enrollments.isError ||
      enrollments.isPaused
    ) {
      return;
    }

    setCursors((previous) => {
      const current =
        previous[previous.length - 1] ?? null;

      if (current !== cursor) {
        return previous;
      }

      return [...previous, nextCursor];
    });
  }

  const hasData = data !== undefined;

  return (
    <>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <PageHeader
          title="Enrollments"
          description="Review agent enrollment requests and track registration progress."
        />

        <RefreshButton
          isFetching={enrollments.isFetching}
          isPaused={enrollments.isPaused}
          onRefresh={() => {
            void enrollments.refetch();
          }}
        />
      </div>

      <QueryFailureNotice
        query={enrollments}
        resource="enrollment requests"
        hasData={hasData}
      />

      <section
        aria-labelledby="enrollment-queue-heading"
        className="min-w-0 rounded-xl border border-rack-border bg-rack-surface"
      >
        <div className="flex flex-wrap items-end justify-between gap-4 p-5 sm:p-6">
          <div>
            <h2
              id="enrollment-queue-heading"
              className="text-lg font-medium"
            >
              Enrollment queue
            </h2>

            <p className="mt-1 text-sm text-rack-muted">
              Requests are ordered by submission time,
              newest first. Agent metadata is unverified.
            </p>
          </div>

          <div className="w-full sm:w-48">
            <label
              htmlFor="enrollment-state-filter"
              className="mb-2 block text-xs font-medium text-rack-muted"
            >
              Enrollment state
            </label>

            <select
              id="enrollment-state-filter"
              value={filter}
              onChange={(event) => {
                changeFilter(
                  event.target.value as EnrollmentFilter,
                );
              }}
              className="min-h-11 w-full rounded-lg border border-rack-border bg-rack-background px-3 py-2 text-sm text-rack-primary"
            >
              {filters.map((option) => (
                <option
                  key={option.value}
                  value={option.value}
                >
                  {option.label}
                </option>
              ))}
            </select>
          </div>
        </div>

        {!data ? (
          <div className="border-t border-rack-border p-5">
            <PageState
              title={
                enrollments.isPaused
                  ? "Connection paused"
                  : enrollments.isError
                    ? "Enrollment information unavailable"
                    : "Loading enrollment requests"
              }
              description="Enrollment information will appear after a successful appliance request."
              loading={
                enrollments.isPending &&
                !enrollments.isPaused
              }
              error={enrollments.isError}
            />
          </div>
        ) : data.enrollments.length === 0 ? (
          <div className="border-t border-rack-border px-6 py-14 text-center">
            <ShieldCheck
              size={36}
              aria-hidden="true"
              className="mx-auto mb-4 text-rack-muted"
            />

            <p className="font-medium">
              {filter === "pending"
                ? "No pending enrollment requests"
                : "No matching enrollment requests"}
            </p>

            <p className="mx-auto mt-2 max-w-md text-sm leading-relaxed text-rack-muted">
              {cursors.length > 1
                ? "The enrollment queue may have changed. Return to a previous page."
                : filter === "pending"
                  ? "New requests will appear here when agents submit enrollment invitations."
                  : "Try another enrollment state filter."}
            </p>
          </div>
        ) : (
          <div className="overflow-x-auto border-t border-rack-border">
            <table className="w-full min-w-[760px] text-left text-sm">
              <caption className="sr-only">
                Administrative enrollment requests
              </caption>

              <thead className="bg-rack-background/50 text-xs text-rack-muted">
                <tr>
                  <th
                    scope="col"
                    className="px-5 py-3 font-medium"
                  >
                    Device
                  </th>

                  <th
                    scope="col"
                    className="px-4 py-3 font-medium"
                  >
                    State
                  </th>

                  <th
                    scope="col"
                    className="px-4 py-3 font-medium"
                  >
                    Agent version
                  </th>

                  <th
                    scope="col"
                    className="px-4 py-3 font-medium"
                  >
                    Submitted
                  </th>

                  <th
                    scope="col"
                    className="px-5 py-3 font-medium"
                  >
                    Deadline
                  </th>
                </tr>
              </thead>

              <tbody>
                {data.enrollments.map((record) => (
                  <tr
                    key={record.id}
                    className="border-t border-rack-border hover:bg-rack-background/40"
                  >
                    <td className="max-w-64 px-5 py-4">
                      <Link
                        to={`/enrollments/${record.id}`}
                        className="break-all font-medium text-rack-accent hover:underline"
                      >
                        <EnrollmentMetadata value={record.hostname} />
                      </Link>

                      <p className="mt-1 break-all text-xs text-rack-muted">
                        <EnrollmentMetadata
                          value={record.os}
                        />
                        {" / "}
                        <EnrollmentMetadata
                          value={record.architecture}
                        />
                      </p>

                      <p
                        dir="ltr"
                        className="mt-1 break-all font-mono text-xs text-rack-muted"
                      >
                        {record.id}
                      </p>
                    </td>

                    <td className="px-4 py-4">
                      <EnrollmentStateBadge
                        state={record.state}
                      />
                    </td>

                    <td className="max-w-40 px-4 py-4 break-all text-rack-muted">
                      <EnrollmentMetadata value={record.agent_version} />
                    </td>

                    <td className="px-4 py-4 whitespace-nowrap text-rack-muted">
                      <EnrollmentTime
                        value={record.created_at}
                      />
                    </td>

                    <td className="px-5 py-4 whitespace-nowrap text-rack-muted">
                      <EnrollmentTime
                        value={record.expires_at}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        <footer className="flex flex-wrap items-center justify-between gap-4 border-t border-rack-border px-5 py-4">
          <p
            role="status"
            className="text-xs text-rack-muted"
          >
            {`Page ${cursors.length}`}

            {data
              ? ` · ${data.enrollments.length} requests on this page`
              : " · Request count unavailable"}
          </p>

          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={cursors.length <= 1}
              onClick={previousPage}
              className={paginationButtonClass}
            >
              <ChevronLeft
                size={16}
                aria-hidden="true"
              />

              Previous
            </button>

            <button
              type="button"
              disabled={
                nextCursor === null ||
                enrollments.isFetching ||
                enrollments.isError ||
                enrollments.isPaused
              }
              onClick={nextPage}
              className={paginationButtonClass}
            >
              Next

              <ChevronRight
                size={16}
                aria-hidden="true"
              />
            </button>
          </div>
        </footer>
      </section>

      <footer className="mt-6 flex flex-wrap justify-between gap-3 text-xs text-rack-muted">
        <p>
          Automatically refreshes every 15 seconds
          while the console is active.
        </p>

        <p>
          Timestamps use your browser's local timezone.
        </p>

        {enrollments.dataUpdatedAt > 0 && (
          <p>
            Last successful refresh:{" "}

            <EnrollmentTime
              value={new Date(
                enrollments.dataUpdatedAt,
              ).toISOString()}
            />
          </p>
        )}
      </footer>
    </>
  );
}