import type {
  EnrollmentState,
} from "@rackos/api-client";

interface EnrollmentStateBadgeProps {
  state: EnrollmentState;
}

const presentations: Record<
  EnrollmentState,
  {
    label: string;
    classes: string;
    dot: string;
  }
> = {
  pending: {
    label: "Pending",
    classes: "bg-rack-warning/10 text-rack-warning",
    dot: "bg-rack-warning",
  },

  approved: {
    label: "Approved",
    classes: "bg-rack-accent/10 text-rack-accent",
    dot: "bg-rack-accent",
  },

  rejected: {
    label: "Rejected",
    classes: "bg-rack-danger/10 text-rack-danger",
    dot: "bg-rack-danger",
  },

  expired: {
    label: "Expired",
    classes: "bg-rack-border text-rack-muted",
    dot: "bg-rack-muted",
  },

  completed: {
    label: "Completed",
    classes: "bg-rack-success/10 text-rack-success",
    dot: "bg-rack-success",
  },
};

export function EnrollmentStateBadge({
  state,
}: EnrollmentStateBadgeProps) {
  const presentation = presentations[state];

  return (
    <span
      className={[
        "inline-flex w-fit items-center gap-2",
        "rounded-full px-2.5 py-1",
        "text-xs font-medium whitespace-nowrap",
        presentation.classes,
      ].join(" ")}
    >
      <span
        aria-hidden="true"
        className={[
          "h-1.5 w-1.5 rounded-full",
          presentation.dot,
        ].join(" ")}
      />

      {presentation.label}
    </span>
  );
}