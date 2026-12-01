package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/forge/platform"
)

func TestCommentThreadsFiltersBotsTracksStatusChangesAndGroupsByPR(t *testing.T) {
	t.Parallel()
	assert := assert.New(t)
	require := require.New(t)

	database := openTestDB(t)
	ctx := t.Context()

	repoUUID, err := platform.ParseRepositoryUUID("11111111-2222-4333-8444-555555555555")
	require.NoError(err)
	repo, err := database.ObserveRepository(ctx, RepoIdentity{
		Platform:     string(platform.KindAzureDevOps),
		PlatformHost: "dev.azure.com",
		Key:          platform.RepositoryUUIDKey(repoUUID),
		Owner:        "AcmeOrg/Payments",
		Name:         "Service",
		RepoPath:     "AcmeOrg/Payments/Service",
	})
	require.NoError(err)
	repoID := repo.Repository.ID

	t0 := time.Date(2026, 5, 20, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(1 * time.Hour)
	t2 := t0.Add(2 * time.Hour)
	t3 := t0.Add(3 * time.Hour)
	t4 := t0.Add(4 * time.Hour)

	// PR #10: authored by viewer (me@example.com)
	pr10 := MergeRequest{
		RepoID:         repoID,
		PlatformID:     10,
		Number:         10,
		URL:            "https://dev.azure.com/AcmeOrg/Payments/_git/Service/pullrequest/10",
		Title:          "My feature PR",
		Author:         "me@example.com",
		State:          "open",
		CreatedAt:      t0,
		UpdatedAt:      t0,
		LastActivityAt: t0,
	}
	mr10ID, err := database.UpsertMergeRequest(ctx, &pr10)
	require.NoError(err)

	// PR #20: authored by teammate (alice@example.com), older PR but newer thread change
	pr20 := MergeRequest{
		RepoID:         repoID,
		PlatformID:     20,
		Number:         20,
		URL:            "https://dev.azure.com/AcmeOrg/Payments/_git/Service/pullrequest/20",
		Title:          "Teammate refactor",
		Author:         "alice@example.com",
		State:          "open",
		CreatedAt:      t0.Add(-24 * time.Hour),
		UpdatedAt:      t0.Add(-24 * time.Hour),
		LastActivityAt: t0.Add(-24 * time.Hour),
	}
	mr20ID, err := database.UpsertMergeRequest(ctx, &pr20)
	require.NoError(err)

	tid100 := "100"
	tid101 := "101"
	tid102 := "102"
	tid200 := "200"
	tid201 := "201"
	tid300 := "300"

	// PR #30: draft PR authored by viewer -> hidden unless IncludeDrafts is true
	pr30 := MergeRequest{
		RepoID:         repoID,
		PlatformID:     30,
		Number:         30,
		URL:            "https://dev.azure.com/AcmeOrg/Payments/_git/Service/pullrequest/30",
		Title:          "WIP draft PR",
		Author:         "me@example.com",
		State:          "open",
		IsDraft:        true,
		CreatedAt:      t0,
		UpdatedAt:      t0,
		LastActivityAt: t0,
	}
	mr30ID, err := database.UpsertMergeRequest(ctx, &pr30)
	require.NoError(err)

	require.NoError(database.UpsertMREvents(ctx, []MREvent{
		// PR #10, Thread 100: top-level bot comment with no human reply -> must be ignored
		{
			MergeRequestID: mr10ID,
			EventType:      "issue_comment",
			Author:         "Project Collection Build Service (AcmeOrg)",
			Body:           "Coverage report: 91%",
			MetadataJSON:   `{"ado_thread_status":"active","thread_updated_at":"2026-05-20T11:00:00Z","author_is_bot":true}`,
			CreatedAt:      t1,
			DedupeKey:      "mr10:t100:c1",
			ThreadID:       &tid100,
			Resolvable:     true,
		},
		// PR #10, Thread 102: top-level GitOps bot comment (even without author_is_bot flag) -> must be ignored
		{
			MergeRequestID: mr10ID,
			EventType:      "issue_comment",
			Author:         "GitOps Deploy",
			Body:           "Preview environment ready",
			MetadataJSON:   `{"ado_thread_status":"active","thread_updated_at":"2026-05-20T11:30:00Z"}`,
			CreatedAt:      t1,
			DedupeKey:      "mr10:t102:c1",
			ThreadID:       &tid102,
			Resolvable:     true,
		},
		// PR #30, Thread 300: human comment on draft PR -> excluded by default, included with IncludeDrafts
		{
			MergeRequestID: mr30ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "Early feedback on draft",
			MetadataJSON:   `{"ado_thread_status":"active","thread_updated_at":"2026-05-20T12:30:00Z"}`,
			CreatedAt:      t2,
			DedupeKey:      "mr30:t300:c1",
			ThreadID:       &tid300,
			Resolvable:     true,
		},
		// PR #10, Thread 101: human reviewer comment on my PR -> included, needs attention
		{
			MergeRequestID: mr10ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "Please check edge case",
			MetadataJSON:   `{"ado_thread_status":"active","thread_updated_at":"2026-05-20T12:00:00Z","author_display_name":"Bob"}`,
			PositionJSON:   `{"new_path":"internal/pay.go","new_line":42}`,
			CreatedAt:      t2,
			DedupeKey:      "mr10:t101:c1",
			ThreadID:       &tid101,
			Resolvable:     true,
		},
		// PR #20, Thread 200: I commented in this thread -> included, waiting on author (not needs attention yet)
		{
			MergeRequestID: mr20ID,
			EventType:      "issue_comment",
			Author:         "me@example.com",
			Body:           "Could we simplify this helper?",
			MetadataJSON:   `{"ado_thread_status":"active","thread_updated_at":"2026-05-20T13:00:00Z","author_display_name":"Me"}`,
			PositionJSON:   `{"new_path":"pkg/util.go","new_line":12}`,
			CreatedAt:      t3,
			DedupeKey:      "mr20:t200:c1",
			ThreadID:       &tid200,
			Resolvable:     true,
		},
		// PR #20, Thread 201: unrelated thread on teammate's PR -> excluded
		{
			MergeRequestID: mr20ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "Nit: rename variable",
			MetadataJSON:   `{"ado_thread_status":"active","thread_updated_at":"2026-05-20T13:30:00Z"}`,
			CreatedAt:      t3,
			DedupeKey:      "mr20:t201:c1",
			ThreadID:       &tid201,
			Resolvable:     true,
		},
		// Approval event by viewer on PR #20
		{
			MergeRequestID: mr20ID,
			EventType:      "approval",
			Author:         "me@example.com",
			Summary:        "approved this pull request",
			CreatedAt:      t3,
			DedupeKey:      "mr20:approval:me",
		},
	}))

	viewers := []RepoViewerLogin{{RepoID: repoID, Login: "me@example.com"}}
	groups, err := database.ListCommentThreadGroups(ctx, CommentThreadListOptions{
		ViewerLogins: viewers,
		PRState:      "open",
		ThreadStatus: "all",
		Scope:        "all",
	})
	require.NoError(err)
	require.Len(groups, 2)

	// PR #20 sorts first because its matching thread updated at t3 > PR #10's t2.
	assert.Equal(20, groups[0].Number)
	assert.False(groups[0].ViewerIsAuthor)
	assert.True(groups[0].ViewerApproved)
	require.Len(groups[0].Threads, 1)
	assert.Equal("200", groups[0].Threads[0].ThreadID)
	assert.True(groups[0].Threads[0].ViewerParticipated)
	assert.True(groups[0].Threads[0].LatestAuthorIsViewer)
	assert.False(groups[0].Threads[0].NeedsAttention)
	assert.Equal("pkg/util.go", groups[0].Threads[0].FilePath)
	assert.Equal(12, groups[0].Threads[0].Line)

	// PR #10 has only thread 101 (bot thread 100 was filtered out).
	assert.Equal(10, groups[1].Number)
	assert.True(groups[1].ViewerIsAuthor)
	assert.False(groups[1].ViewerApproved)
	require.Len(groups[1].Threads, 1)
	assert.Equal("101", groups[1].Threads[0].ThreadID)
	assert.True(groups[1].Threads[0].NeedsAttention)
	assert.Equal("new_thread", groups[1].Threads[0].AttentionReason)

	// Mark thread 200 seen while status is "active".
	marked, err := database.MarkCommentThreadsSeen(ctx, []CommentThreadSeenTarget{{
		MergeRequestID: mr20ID,
		ThreadID:       "200",
	}}, t3)
	require.NoError(err)
	assert.Equal(1, marked)

	// Now teammate marks thread 200 as wontFix WITHOUT adding a new comment.
	require.NoError(database.UpsertMREvents(ctx, []MREvent{
		{
			MergeRequestID: mr20ID,
			EventType:      "issue_comment",
			Author:         "me@example.com",
			Body:           "Could we simplify this helper?",
			MetadataJSON:   `{"ado_thread_status":"wontFix","thread_updated_at":"2026-05-20T14:00:00Z","author_display_name":"Me"}`,
			PositionJSON:   `{"new_path":"pkg/util.go","new_line":12}`,
			CreatedAt:      t3,
			DedupeKey:      "mr20:t200:c1",
			ThreadID:       &tid200,
			Resolvable:     true,
			Resolved:       true,
		},
	}))

	groups, err = database.ListCommentThreadGroups(ctx, CommentThreadListOptions{
		ViewerLogins:   viewers,
		PRState:        "open",
		ThreadStatus:   "all",
		Scope:          "all",
		NeedsAttention: true,
	})
	require.NoError(err)
	require.Len(groups, 2)
	assert.Equal(20, groups[0].Number)
	require.Len(groups[0].Threads, 1)
	assert.True(groups[0].Threads[0].NeedsAttention)
	assert.Equal("status_changed", groups[0].Threads[0].AttentionReason)
	assert.Equal("active", groups[0].Threads[0].PreviousStatus)
	assert.Equal("wontFix", groups[0].Threads[0].Status)
	assert.Equal(t4, groups[0].Threads[0].UpdatedAt)

	// Mark all threads on PR #20 seen -> no longer needs attention.
	marked, err = database.MarkCommentThreadsSeen(ctx, []CommentThreadSeenTarget{{
		MergeRequestID: mr20ID,
	}}, t4)
	require.NoError(err)
	assert.Equal(2, marked) // both threads on PR #20 snapshotted

	groups, err = database.ListCommentThreadGroups(ctx, CommentThreadListOptions{
		ViewerLogins:   viewers,
		PRState:        "open",
		ThreadStatus:   "all",
		Scope:          "all",
		NeedsAttention: true,
	})
	require.NoError(err)
	require.Len(groups, 1)
	assert.Equal(10, groups[0].Number)

	// Enabling IncludeDrafts surfaces draft PR #30 as well.
	withDrafts, err := database.ListCommentThreadGroups(ctx, CommentThreadListOptions{
		ViewerLogins:  viewers,
		PRState:       "open",
		ThreadStatus:  "all",
		Scope:         "all",
		IncludeDrafts: true,
	})
	require.NoError(err)
	require.Len(withDrafts, 3)
}

func TestMarkCommentThreadsSeenPreservesSubsecondTimestamps(t *testing.T) {
	t.Parallel()
	assert := assert.New(t)
	require := require.New(t)

	database := openTestDB(t)
	ctx := t.Context()

	repoUUID, err := platform.ParseRepositoryUUID("22222222-3333-4444-8555-666666666666")
	require.NoError(err)
	repo, err := database.ObserveRepository(ctx, RepoIdentity{
		Platform:     string(platform.KindAzureDevOps),
		PlatformHost: "dev.azure.com",
		Key:          platform.RepositoryUUIDKey(repoUUID),
		Owner:        "AcmeOrg/Payments",
		Name:         "Service",
		RepoPath:     "AcmeOrg/Payments/Service",
	})
	require.NoError(err)
	repoID := repo.Repository.ID

	subsec := time.Date(2026, 5, 20, 12, 0, 0, 847_000_000, time.UTC)
	pr := MergeRequest{
		RepoID:         repoID,
		PlatformID:     77,
		Number:         77,
		Title:          "Subsecond comment timestamp PR",
		Author:         "me@example.com",
		State:          "open",
		CreatedAt:      subsec,
		UpdatedAt:      subsec,
		LastActivityAt: subsec,
	}
	mrID, err := database.UpsertMergeRequest(ctx, &pr)
	require.NoError(err)

	tid := "901"
	require.NoError(database.UpsertMREvents(ctx, []MREvent{{
		MergeRequestID: mrID,
		EventType:      "issue_comment",
		Author:         "bob@example.com",
		Body:           "Comment with fractional seconds",
		MetadataJSON:   `{"ado_thread_status":"active","thread_updated_at":"2026-05-20T12:00:00Z"}`,
		CreatedAt:      subsec,
		DedupeKey:      "mr77:t901:c1",
		ThreadID:       &tid,
		Resolvable:     true,
	}}))

	viewers := []RepoViewerLogin{{RepoID: repoID, Login: "me@example.com"}}
	marked, err := database.MarkCommentThreadsSeen(ctx, []CommentThreadSeenTarget{{
		MergeRequestID: mrID,
		ThreadID:       tid,
	}}, subsec)
	require.NoError(err)
	assert.Equal(1, marked)

	groups, err := database.ListCommentThreadGroups(ctx, CommentThreadListOptions{
		ViewerLogins:   viewers,
		PRState:        "open",
		NeedsAttention: true,
	})
	require.NoError(err)
	assert.Empty(groups)
}
