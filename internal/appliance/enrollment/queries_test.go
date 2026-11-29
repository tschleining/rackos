package enrollment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

func submitEnrollmentQueryFixture(
	t *testing.T,
	db *sql.DB,
	repository *PendingRepository,
	value byte,
) (PendingSubmission, PendingEnrollment) {
	t.Helper()

	ctx := context.Background()

	invitation, err := Issue(
		ctx, db, DefaultTTL,
	)

	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(
		invitation.Token, value,
	)

	result, err := repository.Submit(
		ctx, request,
	)

	if err != nil {
		t.Fatal(err)
	}

	return request, result
}

func TestEnrollmentQueriesEmpty(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository := NewPendingRepository(db)

	page, err := repository.ListEnrollments(
		ctx,
		EnrollmentQuery{},
	)

	if err != nil {
		t.Fatal(err)
	}

	if page.Items == nil ||
		len(page.Items) != 0 ||
		page.NextCursor != nil {
		t.Fatal("incorrect empty enrollment page")
	}
}

func TestEnrollmentQueriesGet(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository := NewPendingRepository(db)

	request, original := submitEnrollmentQueryFixture(
		t, db, repository, 1,
	)

	record, err := repository.GetEnrollment(
		ctx, request.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if record.ID != request.ID ||
		record.Hostname != request.Device.Hostname ||
		record.OS != request.Device.OS ||
		record.Architecture != request.Device.Architecture ||
		record.AgentVersion != request.Device.AgentVersion ||
		record.State != StatePending {
		t.Fatal("incorrect enrollment metadata")
	}

	if !record.CreatedAt.Equal(original.CreatedAt) ||
		!record.ExpiresAt.Equal(original.ExpiresAt) {
		t.Fatal("incorrect enrollment timestamps")
	}

	if record.DecisionBy != "" ||
		record.DecisionAt != nil ||
		record.CompletedDeviceID != "" ||
		record.CompletedAt != nil {
		t.Fatal("pending enrollment contains unexpected decision information")
	}

	_, err = repository.GetEnrollment(
		ctx,
		strings.Repeat("f", 32),
	)

	if !errors.Is(err, ErrEnrollmentNotFound) {
		t.Fatalf("unexpected missing request result: %v", err)
	}

	for _, id := range []string{
		"",
		"invalid",
		strings.Repeat("A", 32),
		strings.Repeat("1", 31),
		strings.Repeat("1", 33),
	} {
		_, err := repository.GetEnrollment(
			ctx, id,
		)

		if !errors.Is(err, ErrInvalidEnrollmentQuery) {
			t.Fatalf("invalid request identity accepted: %v", err)
		}
	}
}

func TestEnrollmentQueriesEffectiveStates(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	repository := NewPendingRepository(db)

	pending, pendingRecord :=
		submitEnrollmentQueryFixture(
			t, db, repository, 1,
		)

	approved, approvedRecord :=
		submitEnrollmentQueryFixture(
			t, db, repository, 2,
		)

	rejected, _ :=
		submitEnrollmentQueryFixture(
			t, db, repository, 3,
		)

	completed, _ :=
		submitEnrollmentQueryFixture(
			t, db, repository, 4,
		)

	for _, decision := range []struct {
		id    string
		state PendingState
	}{
		{approved.ID, StateApproved},
		{rejected.ID, StateRejected},
		{completed.ID, StateApproved},
	} {
		_, err := repository.Decide(
			ctx,
			pendingTestAdministratorID,
			decision.id,
			decision.state,
		)

		if err != nil {
			t.Fatal(err)
		}
	}

	completion, err := repository.Complete(
		ctx,
		completed.ID,
		completed.PendingToken,
		testMonitoringCredential(4),
	)

	if err != nil {
		t.Fatal(err)
	}

	requireState := func(
		value PendingState,
		expectedIDs ...string,
	) {
		t.Helper()

		page, err := repository.ListEnrollments(
			ctx,
			EnrollmentQuery{
				State: value,
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		if len(page.Items) != len(expectedIDs) ||
			page.NextCursor != nil {
			t.Fatalf(
				"incorrect %s enrollment count",
				value,
			)
		}

		actualIDs := make(
			map[string]bool,
			len(page.Items),
		)

		for _, record := range page.Items {
			if record.State != value {
				t.Fatal("query returned incorrect effective state")
			}

			actualIDs[record.ID] = true

			single, err := repository.GetEnrollment(
				ctx, record.ID,
			)

			if err != nil {
				t.Fatal(err)
			}

			if single.State != record.State {
				t.Fatal("list and get state results differ")
			}
		}

		for _, id := range expectedIDs {
			if !actualIDs[id] {
				t.Fatal("expected enrollment missing from query")
			}
		}
	}

	requireState(StatePending, pending.ID)

	requireState(StateApproved, approved.ID)

	requireState(StateRejected, rejected.ID)

	requireState(StateCompleted, completed.ID)

	requireState(StateExpired)

	approvedView, err := repository.GetEnrollment(
		ctx, approved.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if approvedView.DecisionBy !=
		pendingTestAdministratorID ||
		approvedView.DecisionAt == nil ||
		approvedView.CompletedAt != nil {
		t.Fatal("incorrect approved enrollment information")
	}

	completedView, err := repository.GetEnrollment(
		ctx, completed.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if completedView.CompletedDeviceID !=
		completion.CompletedDeviceID ||
		completedView.CompletedAt == nil {
		t.Fatal("incorrect completed enrollment information")
	}

	// Advance the repository clock to the original
	// enrollment deadline.
	deadline := pendingRecord.ExpiresAt

	if approvedRecord.ExpiresAt.After(deadline) {
		deadline = approvedRecord.ExpiresAt
	}

	repository.now = func() time.Time {
		return deadline
	}

	requireState(StatePending)

	requireState(StateApproved)

	requireState(
		StateExpired,
		pending.ID,
		approved.ID,
	)

	requireState(StateRejected, rejected.ID)

	requireState(StateCompleted, completed.ID)

	// Administrative queries must never persist
	// derived expiration or alter enrollment state.
	assertPendingDecisionCount(
		t,
		db,
		1,
		`SELECT COUNT(*)
		 FROM pending_enrollments
		 WHERE id = ?
		   AND state = 'pending'`,
		pending.ID,
	)

	assertPendingDecisionCount(
		t,
		db,
		1,
		`SELECT COUNT(*)
		 FROM pending_enrollments
		 WHERE id = ?
		   AND state = 'approved'`,
		approved.ID,
	)

	assertPendingDecisionCount(
		t, db, 3,
		"SELECT COUNT(*) FROM audit_events",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)
}

func TestEnrollmentQueriesPagination(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository := NewPendingRepository(db)

	var expectedIDs []string
	var createdAt time.Time

	for value := byte(1); value <= 5; value++ {
		request, record :=
			submitEnrollmentQueryFixture(
				t, db, repository, value,
			)

		expectedIDs = append(
			expectedIDs,
			request.ID,
		)

		if value == 1 {
			createdAt = record.CreatedAt
		}
	}

	// Make all creation timestamps identical to verify
	// deterministic ordering by request identity.
	_, err := db.ExecContext(
		ctx,
		`UPDATE pending_enrollments
		 SET created_at = ?,
		     expires_at = ?`,
		createdAt.UnixMilli(),
		createdAt.Add(PendingTTL).UnixMilli(),
	)

	if err != nil {
		t.Fatal(err)
	}

	sort.Sort(
		sort.Reverse(
			sort.StringSlice(expectedIDs),
		),
	)

	var receivedIDs []string

	var cursor *EnrollmentCursor

	for pageNumber := 1; pageNumber <= 3; pageNumber++ {
		page, err := repository.ListEnrollments(
			ctx,
			EnrollmentQuery{
				State: StatePending,
				Limit: 2,
				After: cursor,
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		expectedCount := 2

		if pageNumber == 3 {
			expectedCount = 1
		}

		if len(page.Items) != expectedCount {
			t.Fatal("incorrect enrollment page size")
		}

		for _, record := range page.Items {
			receivedIDs = append(
				receivedIDs,
				record.ID,
			)
		}

		if pageNumber < 3 {
			if page.NextCursor == nil {
				t.Fatal("missing next-page cursor")
			}

			last := page.Items[len(page.Items)-1]

			if page.NextCursor.ID != last.ID ||
				page.NextCursor.CreatedAtMillis !=
					last.CreatedAt.UnixMilli() {
				t.Fatal("incorrect pagination cursor")
			}
		} else if page.NextCursor != nil {
			t.Fatal("unexpected cursor after final page")
		}

		cursor = page.NextCursor
	}

	if strings.Join(receivedIDs, ",") !=
		strings.Join(expectedIDs, ",") {
		t.Fatal("pagination skipped, duplicated, or reordered requests")
	}

	// The last record itself is excluded when used
	// as the next-page cursor.
	empty, err := repository.ListEnrollments(
		ctx,
		EnrollmentQuery{
			State: StatePending,
			Limit: 2,
			After: &EnrollmentCursor{
				CreatedAtMillis: createdAt.UnixMilli(),
				ID:              expectedIDs[len(expectedIDs)-1],
			},
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(empty.Items) != 0 ||
		empty.NextCursor != nil {
		t.Fatal("pagination continued beyond final record")
	}
}

func TestEnrollmentQueriesPageLimits(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository := NewPendingRepository(db)

	for value := 1; value <= MaxEnrollmentPageSize+1; value++ {
		submitEnrollmentQueryFixture(
			t,
			db,
			repository,
			byte(value),
		)
	}

	defaultPage, err := repository.ListEnrollments(
		ctx,
		EnrollmentQuery{},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(defaultPage.Items) !=
		DefaultEnrollmentPageSize ||
		defaultPage.NextCursor == nil {
		t.Fatal("default page limit was not enforced")
	}

	maxPage, err := repository.ListEnrollments(
		ctx,
		EnrollmentQuery{
			Limit: MaxEnrollmentPageSize,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(maxPage.Items) !=
		MaxEnrollmentPageSize ||
		maxPage.NextCursor == nil {
		t.Fatal("maximum page limit was not enforced")
	}

	finalPage, err := repository.ListEnrollments(
		ctx,
		EnrollmentQuery{
			Limit: MaxEnrollmentPageSize,
			After: maxPage.NextCursor,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(finalPage.Items) != 1 ||
		finalPage.NextCursor != nil {
		t.Fatal("incorrect final bounded page")
	}
}

func TestEnrollmentQueriesInvalidOptions(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository := NewPendingRepository(db)

	tests := []EnrollmentQuery{
		{
			Limit: -1,
		},
		{
			Limit: MaxEnrollmentPageSize + 1,
		},
		{
			State: PendingState("unknown"),
		},
		{
			State: PendingState("PENDING"),
		},
		{
			State: PendingState("pending' OR 1=1"),
		},
		{
			After: &EnrollmentCursor{
				CreatedAtMillis: 0,
				ID:              strings.Repeat("1", 32),
			},
		},
		{
			After: &EnrollmentCursor{
				CreatedAtMillis: -1,
				ID:              strings.Repeat("1", 32),
			},
		},
		{
			After: &EnrollmentCursor{
				CreatedAtMillis: 1800000000000,
				ID:              "invalid",
			},
		},
	}

	for _, query := range tests {
		_, err := repository.ListEnrollments(
			ctx, query,
		)

		if !errors.Is(err, ErrInvalidEnrollmentQuery) {
			t.Fatalf("invalid enrollment query accepted: %v", err)
		}
	}
}

func TestEnrollmentQueriesExcludeCredentials(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	repository := NewPendingRepository(db)

	request, original :=
		submitEnrollmentQueryFixture(
			t, db, repository, 1,
		)

	_, err := repository.Decide(
		ctx,
		pendingTestAdministratorID,
		request.ID,
		StateApproved,
	)

	if err != nil {
		t.Fatal(err)
	}

	agentToken := testMonitoringCredential(1)

	_, err = repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	record, err := repository.GetEnrollment(
		ctx, request.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	page, err := repository.ListEnrollments(
		ctx, EnrollmentQuery{},
	)

	if err != nil {
		t.Fatal(err)
	}

	for _, value := range []any{
		record,
		page.Items,
	} {
		data, err := json.Marshal(value)

		if err != nil {
			t.Fatal(err)
		}

		output := string(data)

		for _, forbidden := range []string{
			request.InvitationToken,
			request.PendingToken,
			agentToken,
			original.InvitationID,
			`"invitation_id"`,
			`"invitation_token"`,
			`"pending_token"`,
			`"agent_token"`,
			`"token_hash"`,
			`"pending_token_hash"`,
			`"invitation_hash"`,
			`"credential_hash"`,
		} {
			if strings.Contains(output, forbidden) {
				t.Fatal("administrative query exposed internal enrollment information")
			}
		}
	}
}
