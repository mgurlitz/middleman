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

func TestCommentThreadsIncludesHumanMentionsAndExcludesBotMentions(t *testing.T) {
	t.Parallel()
	assert := assert.New(t)
	require := require.New(t)

	database := openTestDB(t)
	ctx := t.Context()

	repoUUID, err := platform.ParseRepositoryUUID("33333333-4444-4555-8666-777777777777")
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

	t0 := time.Date(2026, 5, 22, 10, 0, 0, 0, time.UTC)

	// Teammate's PR where viewer has not commented.
	pr40 := MergeRequest{
		RepoID:         repoID,
		PlatformID:     40,
		Number:         40,
		URL:            "https://dev.azure.com/AcmeOrg/Payments/_git/Service/pullrequest/40",
		Title:          "Teammate PR with mentions",
		Author:         "grace@example.com",
		State:          "open",
		CreatedAt:      t0,
		UpdatedAt:      t0,
		LastActivityAt: t0,
	}
	mr40ID, err := database.UpsertMergeRequest(ctx, &pr40)
	require.NoError(err)

	// Viewer's own PR (no mentions) to verify scope=mentioned filtering.
	pr41 := MergeRequest{
		RepoID:            repoID,
		PlatformID:        41,
		Number:            41,
		URL:               "https://dev.azure.com/AcmeOrg/Payments/_git/Service/pullrequest/41",
		Title:             "My own PR",
		Author:            "ada@example.com",
		AuthorDisplayName: "Ada Lovelace",
		State:             "open",
		CreatedAt:         t0,
		UpdatedAt:         t0,
		LastActivityAt:    t0,
	}
	mr41ID, err := database.UpsertMergeRequest(ctx, &pr41)
	require.NoError(err)

	tidDisplayName := "401"
	tidAngleDisplay := "402"
	tidLocalPart := "403"
	tidGUID := "404"
	tidBotMention := "405"
	tidBotRootHumanMention := "406"
	tidEmailFalsePositive := "407"
	tidPrefixFalsePositive := "408"
	tidMyPR := "410"

	require.NoError(database.UpsertMREvents(ctx, []MREvent{
		// Human tags viewer by @DisplayName
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "grace@example.com",
			Body:           "Hey @Ada Lovelace, could you review this error path?",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(1 * time.Minute),
			DedupeKey:      "mr40:t401:c1",
			ThreadID:       &tidDisplayName,
			Resolvable:     true,
		},
		// Human tags viewer by @<DisplayName>
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "cc @<Ada Lovelace> for visibility",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(2 * time.Minute),
			DedupeKey:      "mr40:t402:c1",
			ThreadID:       &tidAngleDisplay,
			Resolvable:     true,
		},
		// Human tags viewer by @localpart with punctuation
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "Thoughts on this (@ada)?",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(3 * time.Minute),
			DedupeKey:      "mr40:t403:c1",
			ThreadID:       &tidLocalPart,
			Resolvable:     true,
		},
		// Human tags viewer by ADO @<GUID>
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "grace@example.com",
			Body:           "Looping in @<A1B2C3D4-E5F6-4789-ABCD-0123456789EF> here.",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(4 * time.Minute),
			DedupeKey:      "mr40:t404:c1",
			ThreadID:       &tidGUID,
			Resolvable:     true,
		},
		// Bot tags viewer -> must NOT be included
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "GitOps Deploy",
			Body:           "@<Ada Lovelace> @ada deployment check failed",
			MetadataJSON:   `{"ado_thread_status":"active","author_is_bot":true}`,
			CreatedAt:      t0.Add(5 * time.Minute),
			DedupeKey:      "mr40:t405:c1",
			ThreadID:       &tidBotMention,
			Resolvable:     true,
		},
		// Bot starts thread, human replies tagging viewer -> MUST be included
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "Project Collection Build Service (AcmeOrg)",
			Body:           "Lint warning on line 12",
			MetadataJSON:   `{"ado_thread_status":"active","author_is_bot":true}`,
			CreatedAt:      t0.Add(6 * time.Minute),
			DedupeKey:      "mr40:t406:c1",
			ThreadID:       &tidBotRootHumanMention,
			Resolvable:     true,
		},
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "@ada can you confirm if this lint rule is intentional?",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(7 * time.Minute),
			DedupeKey:      "mr40:t406:c2",
			ThreadID:       &tidBotRootHumanMention,
			Resolvable:     true,
		},
		// Email address containing @ada -> must NOT be included
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "Send logs to ops@ada.example.com please",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(8 * time.Minute),
			DedupeKey:      "mr40:t407:c1",
			ThreadID:       &tidEmailFalsePositive,
			Resolvable:     true,
		},
		// Prefix collision (@adam, @ada.smith, @ada_dev) -> must NOT be included
		{
			MergeRequestID: mr40ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "cc @adam @ada.smith @ada_dev",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(9 * time.Minute),
			DedupeKey:      "mr40:t408:c1",
			ThreadID:       &tidPrefixFalsePositive,
			Resolvable:     true,
		},
		// Thread on viewer's own PR (no mention)
		{
			MergeRequestID: mr41ID,
			EventType:      "issue_comment",
			Author:         "bob@example.com",
			Body:           "Looks clean overall",
			MetadataJSON:   `{"ado_thread_status":"active"}`,
			CreatedAt:      t0.Add(10 * time.Minute),
			DedupeKey:      "mr41:t410:c1",
			ThreadID:       &tidMyPR,
			Resolvable:     true,
		},
	}))

	viewers := []RepoViewerLogin{{
		RepoID:      repoID,
		Login:       "ada@example.com",
		DisplayName: "Ada Lovelace",
		UserID:      "a1b2c3d4-e5f6-4789-abcd-0123456789ef",
	}}

	// Scope=all includes both PR #40's 5 human-mentioned threads and PR #41's own-PR thread.
	allGroups, err := database.ListCommentThreadGroups(ctx, CommentThreadListOptions{
		ViewerLogins: viewers,
		PRState:      "open",
		Scope:        "all",
	})
	require.NoError(err)
	require.Len(allGroups, 2)

	var pr40Threads []string
	for _, g := range allGroups {
		if g.Number == 40 {
			for _, th := range g.Threads {
				pr40Threads = append(pr40Threads, th.ThreadID)
				assert.True(th.ViewerMentioned)
				assert.False(th.ViewerParticipated)
				assert.True(th.NeedsAttention)
			}
		}
	}
	assert.ElementsMatch([]string{
		tidDisplayName,
		tidAngleDisplay,
		tidLocalPart,
		tidGUID,
		tidBotRootHumanMention,
	}, pr40Threads)

	// Scope=mentioned returns only PR #40's mentioned threads, excluding PR #41.
	mentionedGroups, err := database.ListCommentThreadGroups(ctx, CommentThreadListOptions{
		ViewerLogins: viewers,
		PRState:      "open",
		Scope:        "mentioned",
	})
	require.NoError(err)
	require.Len(mentionedGroups, 1)
	assert.Equal(40, mentionedGroups[0].Number)
	assert.Len(mentionedGroups[0].Threads, 5)
}

func TestBodyMentionsAnyTarget(t *testing.T) {
	t.Parallel()
	targets := buildViewerMentionTargets(RepoViewerLogin{
		Login:       "ada@example.com",
		DisplayName: "Ada Lovelace",
		UserID:      "user-guid-123",
	})

	tests := []struct {
		name string
		body string
		want bool
	}{
		{"bare login local part", "PTAL @ada", true},
		{"bare display name", "Hey @Ada Lovelace, thoughts?", true},
		{"angle display name", "cc @<Ada Lovelace>", true},
		{"angle guid case insensitive", "ping @<USER-GUID-123>", true},
		{"angle full email", "cc @<ada@example.com>", true},
		{"trailing period at EOF", "Thanks @ada.", true},
		{"trailing period before space", "Thanks @ada. Next step.", true},
		{"parenthesized mention", "cc (@ada)", true},
		{"possessive mention", "@ada's suggestion", true},
		{"email false positive", "contact team@ada.com", false},
		{"dotted username false positive", "cc @ada.smith", false},
		{"suffix word false positive", "cc @adam", false},
		{"underscore false positive", "cc @ada_bot", false},
		{"hyphen false positive", "cc @ada-dev", false},
		{"other domain email after at", "cc @ada@other.com", false},
		{"empty body", "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, bodyMentionsAnyTarget(tc.body, targets))
		})
	}
}
