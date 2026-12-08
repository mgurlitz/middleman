package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type CommentThreadListOptions struct {
	ViewerLogins   []RepoViewerLogin
	RepoFilters    []RepoFilter
	PRState        string // "open" (default), "closed", "merged", "all"
	ThreadStatus   string // "all" (default), "unresolved", "resolved"
	Scope          string // "all" (default), "my_prs", "participated", "mentioned"
	NeedsAttention bool
	IncludeDrafts  bool
	Search         string
	Limit          int
}

type CommentThreadMessage struct {
	EventID           int64
	Author            string
	AuthorDisplayName string
	AuthorIsBot       bool
	Body              string
	CreatedAt         time.Time
}

type CommentThreadItem struct {
	MergeRequestID          int64
	ThreadID                string
	Status                  string
	Resolvable              bool
	Resolved                bool
	FilePath                string
	Line                    int
	Side                    string
	UpdatedAt               time.Time
	CommentCount            int
	ViewerParticipated      bool
	ViewerMentioned         bool
	LatestAuthor            string
	LatestAuthorDisplayName string
	LatestAuthorIsViewer    bool
	NeedsAttention          bool
	AttentionReason         string // "new_thread", "new_reply", "status_changed", ""
	PreviousStatus          string
	SeenAt                  *time.Time
	Comments                []CommentThreadMessage
}

type CommentThreadPRGroup struct {
	MergeRequestID        int64
	Repo                  Repo
	Number                int
	Title                 string
	URL                   string
	State                 string
	IsDraft               bool
	Author                string
	AuthorDisplayName     string
	ViewerIsAuthor        bool
	ViewerApproved        bool
	LatestThreadUpdatedAt time.Time
	AttentionCount        int
	UnresolvedCount       int
	Threads               []CommentThreadItem
}

type CommentThreadSeenTarget struct {
	MergeRequestID int64
	ThreadID       string
}

type rawThreadEventMetadata struct {
	ADOThreadStatus   string `json:"ado_thread_status"`
	ThreadUpdatedAt   string `json:"thread_updated_at"`
	AuthorDisplayName string `json:"author_display_name"`
	AuthorIsBot       bool   `json:"author_is_bot"`
}

type rawThreadPosition struct {
	NewPath string `json:"new_path"`
	OldPath string `json:"old_path"`
	NewLine int    `json:"new_line"`
	OldLine int    `json:"old_line"`
}

type threadSeenRow struct {
	UpdatedAt    time.Time
	Status       string
	CommentCount int
	SeenAt       time.Time
}

func (d *DB) ListCommentThreadGroups(
	ctx context.Context,
	opts CommentThreadListOptions,
) ([]CommentThreadPRGroup, error) {
	viewerByRepo := make(map[int64]string, len(opts.ViewerLogins))
	viewerInfoByRepo := make(map[int64]RepoViewerLogin, len(opts.ViewerLogins))
	repoIDs := make([]int64, 0, len(opts.ViewerLogins))
	for _, viewer := range opts.ViewerLogins {
		login := strings.TrimSpace(viewer.Login)
		if viewer.RepoID <= 0 || login == "" {
			continue
		}
		if _, exists := viewerByRepo[viewer.RepoID]; !exists {
			repoIDs = append(repoIDs, viewer.RepoID)
		}
		viewerByRepo[viewer.RepoID] = login
		viewerInfoByRepo[viewer.RepoID] = RepoViewerLogin{
			RepoID:      viewer.RepoID,
			Login:       login,
			DisplayName: strings.TrimSpace(viewer.DisplayName),
			UserID:      strings.TrimSpace(viewer.UserID),
		}
	}
	if len(repoIDs) == 0 {
		return []CommentThreadPRGroup{}, nil
	}

	prState := strings.ToLower(strings.TrimSpace(opts.PRState))
	if prState == "" {
		prState = "open"
	}
	threadStatus := strings.ToLower(strings.TrimSpace(opts.ThreadStatus))
	if threadStatus == "" {
		threadStatus = "all"
	}
	scope := strings.ToLower(strings.TrimSpace(opts.Scope))
	if scope == "" {
		scope = "all"
	}
	search := strings.ToLower(strings.TrimSpace(opts.Search))
	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}

	placeholders := make([]string, len(repoIDs))
	args := make([]any, 0, len(repoIDs)+4)
	for i, id := range repoIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}

	where := []string{
		"r.lifecycle_state = 'active'",
		"r.id IN (" + strings.Join(placeholders, ",") + ")",
		"e.thread_id IS NOT NULL",
		"TRIM(e.thread_id) != ''",
		"e.event_type IN ('issue_comment', 'review_comment')",
	}
	if prState != "all" {
		where = append(where, "LOWER(mr.state) = ?")
		args = append(args, prState)
	}
	if !opts.IncludeDrafts {
		where = append(where, "mr.is_draft = 0")
	}

	query := fmt.Sprintf(`
		SELECT
			r.id, r.platform, r.platform_host, r.owner, r.name, r.repo_path,
			r.platform_repo_id, r.bitbucket_repository_uuid, r.web_url,
			mr.id, mr.number, mr.title, mr.url, mr.state, mr.is_draft,
			mr.author, mr.author_display_name,
			e.id, e.thread_id, e.author, e.body, e.metadata_json,
			e.position_json, e.resolvable, e.resolved, e.created_at
		FROM forge_mr_events e
		JOIN forge_merge_requests mr ON mr.id = e.merge_request_id
		JOIN forge_repos r ON r.id = mr.repo_id
		WHERE %s
		ORDER BY e.merge_request_id ASC, e.thread_id ASC, e.created_at ASC, e.id ASC`,
		strings.Join(where, " AND "),
	)

	type rawThreadBucket struct {
		mrID         int64
		threadID     string
		status       string
		resolvable   bool
		resolved     bool
		positionJSON string
		updatedAt    time.Time
		comments     []CommentThreadMessage
	}

	type rawPRBucket struct {
		mrID              int64
		repo              Repo
		number            int
		title             string
		url               string
		state             string
		isDraft           bool
		author            string
		authorDisplayName string
		threads           map[string]*rawThreadBucket
		threadOrder       []string
	}

	prBuckets := make(map[int64]*rawPRBucket)
	mrIDSet := make(map[int64]struct{})
	extraDisplayNamesByRepo := make(map[int64][]string)

	rows, err := d.roQueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list comment thread events: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			repo            Repo
			mrID            int64
			mrNumber        int
			mrTitle         string
			mrURL           string
			mrState         string
			mrIsDraft       bool
			mrAuthor        string
			mrAuthorDisplay string
			eventID         int64
			threadID        string
			eventAuthor     string
			eventBody       string
			metadataJSON    string
			positionJSON    string
			resolvable      bool
			resolved        bool
			createdAtRaw    string
		)
		repoKeyID, repoKeyUUID := repositoryKeyColumns(&repo.Key)
		if err := rows.Scan(
			&repo.ID, &repo.Platform, &repo.PlatformHost, &repo.Owner, &repo.Name, &repo.RepoPath,
			repoKeyID, repoKeyUUID, &repo.WebURL,
			&mrID, &mrNumber, &mrTitle, &mrURL, &mrState, &mrIsDraft,
			&mrAuthor, &mrAuthorDisplay,
			&eventID, &threadID, &eventAuthor, &eventBody, &metadataJSON,
			&positionJSON, &resolvable, &resolved, &createdAtRaw,
		); err != nil {
			return nil, fmt.Errorf("scan comment thread event: %w", err)
		}
		if len(opts.RepoFilters) > 0 && !repoMatchesFilters(repo, opts.RepoFilters) {
			continue
		}

		createdAt, err := parseDBTime(createdAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse comment thread created_at: %w", err)
		}

		var meta rawThreadEventMetadata
		if trimmed := strings.TrimSpace(metadataJSON); trimmed != "" {
			_ = json.Unmarshal([]byte(trimmed), &meta)
		}

		prBucket, ok := prBuckets[mrID]
		if !ok {
			prBucket = &rawPRBucket{
				mrID:              mrID,
				repo:              repo,
				number:            mrNumber,
				title:             mrTitle,
				url:               mrURL,
				state:             mrState,
				isDraft:           mrIsDraft,
				author:            mrAuthor,
				authorDisplayName: mrAuthorDisplay,
				threads:           make(map[string]*rawThreadBucket),
			}
			prBuckets[mrID] = prBucket
			mrIDSet[mrID] = struct{}{}
		}

		tb, ok := prBucket.threads[threadID]
		if !ok {
			tb = &rawThreadBucket{
				mrID:     mrID,
				threadID: threadID,
			}
			prBucket.threads[threadID] = tb
			prBucket.threadOrder = append(prBucket.threadOrder, threadID)
		}

		if resolvable {
			tb.resolvable = true
		}
		tb.resolved = resolved
		if strings.TrimSpace(meta.ADOThreadStatus) != "" {
			tb.status = strings.TrimSpace(meta.ADOThreadStatus)
		}
		if tb.positionJSON == "" && strings.TrimSpace(positionJSON) != "" {
			tb.positionJSON = positionJSON
		}
		if createdAt.After(tb.updatedAt) {
			tb.updatedAt = createdAt
		}
		if meta.ThreadUpdatedAt != "" {
			if parsed, pErr := parseDBTime(meta.ThreadUpdatedAt); pErr == nil && parsed.After(tb.updatedAt) {
				tb.updatedAt = parsed
			}
		}

		if viewerLogin := viewerByRepo[repo.ID]; viewerLogin != "" {
			if strings.EqualFold(strings.TrimSpace(mrAuthor), viewerLogin) && strings.TrimSpace(mrAuthorDisplay) != "" {
				extraDisplayNamesByRepo[repo.ID] = append(extraDisplayNamesByRepo[repo.ID], mrAuthorDisplay)
			}
			if strings.EqualFold(strings.TrimSpace(eventAuthor), viewerLogin) && strings.TrimSpace(meta.AuthorDisplayName) != "" {
				extraDisplayNamesByRepo[repo.ID] = append(extraDisplayNamesByRepo[repo.ID], meta.AuthorDisplayName)
			}
		}

		isBot := meta.AuthorIsBot || isBotAuthorName(eventAuthor) || isBotAuthorName(meta.AuthorDisplayName)
		tb.comments = append(tb.comments, CommentThreadMessage{
			EventID:           eventID,
			Author:            eventAuthor,
			AuthorDisplayName: meta.AuthorDisplayName,
			AuthorIsBot:       isBot,
			Body:              eventBody,
			CreatedAt:         createdAt.UTC(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate comment thread events: %w", err)
	}
	if len(prBuckets) == 0 {
		return []CommentThreadPRGroup{}, nil
	}

	mrIDs := make([]int64, 0, len(mrIDSet))
	for id := range mrIDSet {
		mrIDs = append(mrIDs, id)
	}

	seenMap, err := d.loadThreadSeenRows(ctx, mrIDs)
	if err != nil {
		return nil, err
	}
	approvalsByMR, err := d.loadViewerApprovalsByMR(ctx, mrIDs, viewerByRepo)
	if err != nil {
		return nil, err
	}

	mentionTargetsByRepo := make(map[int64][]string, len(viewerInfoByRepo))
	for repoID, info := range viewerInfoByRepo {
		mentionTargetsByRepo[repoID] = buildViewerMentionTargets(info, extraDisplayNamesByRepo[repoID]...)
	}

	groups := make([]CommentThreadPRGroup, 0, len(prBuckets))
	for _, prBucket := range prBuckets {
		viewerLogin := viewerByRepo[prBucket.repo.ID]
		viewerMentionTargets := mentionTargetsByRepo[prBucket.repo.ID]
		viewerIsPRAuthor := strings.EqualFold(strings.TrimSpace(prBucket.author), viewerLogin)

		threads := make([]CommentThreadItem, 0, len(prBucket.threadOrder))
		var latestUpdated time.Time
		attentionCount := 0
		unresolvedCount := 0

		for _, threadID := range prBucket.threadOrder {
			tb := prBucket.threads[threadID]
			if len(tb.comments) == 0 {
				continue
			}

			viewerParticipated := false
			viewerMentioned := false
			hasHumanReply := false
			for i, msg := range tb.comments {
				isViewer := strings.EqualFold(strings.TrimSpace(msg.Author), viewerLogin)
				if isViewer {
					viewerParticipated = true
				} else if !msg.AuthorIsBot && bodyMentionsAnyTarget(msg.Body, viewerMentionTargets) {
					viewerMentioned = true
				}
				if i > 0 && !msg.AuthorIsBot {
					hasHumanReply = true
				}
			}
			rootIsBot := tb.comments[0].AuthorIsBot

			// Inclusion rule:
			// - Always include threads the viewer commented in.
			// - On PRs the viewer authored, include threads unless started by a bot with no human reply.
			// - Include threads where another non-bot user mentions the viewer (@Name or @<Name>).
			includeForMyPR := viewerIsPRAuthor && (!rootIsBot || hasHumanReply)
			switch scope {
			case "my_prs":
				if !includeForMyPR {
					continue
				}
			case "participated":
				if !viewerParticipated {
					continue
				}
			case "mentioned":
				if !viewerMentioned {
					continue
				}
			default:
				if !viewerParticipated && !includeForMyPR && !viewerMentioned {
					continue
				}
			}

			status := tb.status
			if status == "" {
				if tb.resolved {
					status = "resolved"
				} else {
					status = "active"
				}
			}

			switch threadStatus {
			case "unresolved":
				if tb.resolved {
					continue
				}
			case "resolved":
				if !tb.resolved {
					continue
				}
			}

			filePath, line, side := parseThreadPosition(tb.positionJSON)
			lastMsg := tb.comments[len(tb.comments)-1]
			latestAuthorIsViewer := strings.EqualFold(strings.TrimSpace(lastMsg.Author), viewerLogin)

			seenKey := CommentThreadSeenTarget{MergeRequestID: prBucket.mrID, ThreadID: tb.threadID}
			seen, hasSeen := seenMap[seenKey]
			needsAttention, attentionReason, previousStatus := computeThreadAttention(
				tb.updatedAt.UTC(),
				status,
				tb.resolved,
				len(tb.comments),
				latestAuthorIsViewer,
				hasSeen,
				seen,
			)

			if opts.NeedsAttention && !needsAttention {
				continue
			}

			if search != "" && !threadMatchesSearch(prBucket.repo, prBucket.title, prBucket.number, filePath, tb.comments, search) {
				continue
			}

			item := CommentThreadItem{
				MergeRequestID:          prBucket.mrID,
				ThreadID:                tb.threadID,
				Status:                  status,
				Resolvable:              tb.resolvable,
				Resolved:                tb.resolved,
				FilePath:                filePath,
				Line:                    line,
				Side:                    side,
				UpdatedAt:               tb.updatedAt.UTC(),
				CommentCount:            len(tb.comments),
				ViewerParticipated:      viewerParticipated,
				ViewerMentioned:         viewerMentioned,
				LatestAuthor:            lastMsg.Author,
				LatestAuthorDisplayName: lastMsg.AuthorDisplayName,
				LatestAuthorIsViewer:    latestAuthorIsViewer,
				NeedsAttention:          needsAttention,
				AttentionReason:         attentionReason,
				PreviousStatus:          previousStatus,
				Comments:                tb.comments,
			}
			if hasSeen {
				seenAtUTC := seen.SeenAt.UTC()
				item.SeenAt = &seenAtUTC
			}
			if item.UpdatedAt.After(latestUpdated) {
				latestUpdated = item.UpdatedAt
			}
			if item.NeedsAttention {
				attentionCount++
			}
			if !item.Resolved {
				unresolvedCount++
			}
			threads = append(threads, item)
		}

		if len(threads) == 0 {
			continue
		}

		sort.SliceStable(threads, func(i, j int) bool {
			if !threads[i].UpdatedAt.Equal(threads[j].UpdatedAt) {
				return threads[i].UpdatedAt.After(threads[j].UpdatedAt)
			}
			return threads[i].ThreadID > threads[j].ThreadID
		})

		groups = append(groups, CommentThreadPRGroup{
			MergeRequestID:        prBucket.mrID,
			Repo:                  prBucket.repo,
			Number:                prBucket.number,
			Title:                 prBucket.title,
			URL:                   prBucket.url,
			State:                 prBucket.state,
			IsDraft:               prBucket.isDraft,
			Author:                prBucket.author,
			AuthorDisplayName:     prBucket.authorDisplayName,
			ViewerIsAuthor:        viewerIsPRAuthor,
			ViewerApproved:        approvalsByMR[prBucket.mrID],
			LatestThreadUpdatedAt: latestUpdated.UTC(),
			AttentionCount:        attentionCount,
			UnresolvedCount:       unresolvedCount,
			Threads:               threads,
		})
	}

	sort.SliceStable(groups, func(i, j int) bool {
		if !groups[i].LatestThreadUpdatedAt.Equal(groups[j].LatestThreadUpdatedAt) {
			return groups[i].LatestThreadUpdatedAt.After(groups[j].LatestThreadUpdatedAt)
		}
		return groups[i].MergeRequestID > groups[j].MergeRequestID
	})

	if len(groups) > limit {
		groups = groups[:limit]
	}
	return groups, nil
}

func (d *DB) MarkCommentThreadsSeen(
	ctx context.Context,
	targets []CommentThreadSeenTarget,
	now time.Time,
) (int, error) {
	if len(targets) == 0 {
		return 0, nil
	}
	nowUTC := now.UTC()
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	}
	seenAtStr := nowUTC.Format(time.RFC3339Nano)

	marked := 0
	err := d.Tx(ctx, func(tx *sql.Tx) error {
		for _, target := range targets {
			if target.MergeRequestID <= 0 {
				continue
			}
			threadID := strings.TrimSpace(target.ThreadID)
			var threadIDs []string
			if threadID != "" {
				threadIDs = []string{threadID}
			} else {
				rows, err := tx.QueryContext(ctx, `
					SELECT DISTINCT thread_id
					FROM forge_mr_events
					WHERE merge_request_id = ?
					  AND thread_id IS NOT NULL
					  AND TRIM(thread_id) != ''
					  AND event_type IN ('issue_comment', 'review_comment')`,
					target.MergeRequestID,
				)
				if err != nil {
					return fmt.Errorf("list mr thread ids for seen: %w", err)
				}
				for rows.Next() {
					var id string
					if err := rows.Scan(&id); err != nil {
						rows.Close()
						return fmt.Errorf("scan mr thread id for seen: %w", err)
					}
					threadIDs = append(threadIDs, id)
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					return fmt.Errorf("iterate mr thread ids for seen: %w", err)
				}
				rows.Close()
			}

			for _, tid := range threadIDs {
				updatedAt, status, count, ok, err := snapshotThreadStateTx(ctx, tx, target.MergeRequestID, tid)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO forge_mr_thread_seen (
						merge_request_id, thread_id, seen_updated_at, seen_status, seen_comment_count, seen_at
					) VALUES (?, ?, ?, ?, ?, ?)
					ON CONFLICT(merge_request_id, thread_id) DO UPDATE SET
						seen_updated_at = excluded.seen_updated_at,
						seen_status = excluded.seen_status,
						seen_comment_count = excluded.seen_comment_count,
						seen_at = excluded.seen_at`,
					target.MergeRequestID,
					tid,
					updatedAt.UTC().Format(time.RFC3339Nano),
					status,
					count,
					seenAtStr,
				); err != nil {
					return fmt.Errorf("upsert forge_mr_thread_seen: %w", err)
				}
				marked++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return marked, nil
}

func snapshotThreadStateTx(
	ctx context.Context,
	tx *sql.Tx,
	mrID int64,
	threadID string,
) (time.Time, string, int, bool, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT metadata_json, resolved, created_at
		FROM forge_mr_events
		WHERE merge_request_id = ?
		  AND thread_id = ?
		  AND event_type IN ('issue_comment', 'review_comment')
		ORDER BY created_at ASC, id ASC`,
		mrID, threadID,
	)
	if err != nil {
		return time.Time{}, "", 0, false, fmt.Errorf("load thread snapshot: %w", err)
	}
	defer rows.Close()

	var (
		latest   time.Time
		status   string
		resolved bool
		count    int
	)
	for rows.Next() {
		var (
			metadataJSON string
			evResolved   bool
			createdAtRaw string
		)
		if err := rows.Scan(&metadataJSON, &evResolved, &createdAtRaw); err != nil {
			return time.Time{}, "", 0, false, fmt.Errorf("scan thread snapshot: %w", err)
		}
		count++
		resolved = evResolved
		if createdAt, err := parseDBTime(createdAtRaw); err == nil && createdAt.After(latest) {
			latest = createdAt
		}
		if trimmed := strings.TrimSpace(metadataJSON); trimmed != "" {
			var meta rawThreadEventMetadata
			if json.Unmarshal([]byte(trimmed), &meta) == nil {
				if strings.TrimSpace(meta.ADOThreadStatus) != "" {
					status = strings.TrimSpace(meta.ADOThreadStatus)
				}
				if meta.ThreadUpdatedAt != "" {
					if parsed, err := parseDBTime(meta.ThreadUpdatedAt); err == nil && parsed.After(latest) {
						latest = parsed
					}
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, "", 0, false, fmt.Errorf("iterate thread snapshot: %w", err)
	}
	if count == 0 {
		return time.Time{}, "", 0, false, nil
	}
	if status == "" {
		if resolved {
			status = "resolved"
		} else {
			status = "active"
		}
	}
	return latest.UTC(), status, count, true, nil
}

func (d *DB) loadThreadSeenRows(
	ctx context.Context,
	mrIDs []int64,
) (map[CommentThreadSeenTarget]threadSeenRow, error) {
	out := make(map[CommentThreadSeenTarget]threadSeenRow)
	if len(mrIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(mrIDs))
	args := make([]any, len(mrIDs))
	for i, id := range mrIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT merge_request_id, thread_id, seen_updated_at, seen_status, seen_comment_count, seen_at
		FROM forge_mr_thread_seen
		WHERE merge_request_id IN (%s)`, strings.Join(placeholders, ","))
	rows, err := d.roQueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load forge_mr_thread_seen: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			mrID         int64
			threadID     string
			updatedAtRaw string
			status       string
			commentCount int
			seenAtRaw    string
		)
		if err := rows.Scan(&mrID, &threadID, &updatedAtRaw, &status, &commentCount, &seenAtRaw); err != nil {
			return nil, fmt.Errorf("scan forge_mr_thread_seen: %w", err)
		}
		updatedAt, err := parseDBTime(updatedAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse seen_updated_at: %w", err)
		}
		seenAt, err := parseDBTime(seenAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse seen_at: %w", err)
		}
		out[CommentThreadSeenTarget{MergeRequestID: mrID, ThreadID: threadID}] = threadSeenRow{
			UpdatedAt:    updatedAt.UTC(),
			Status:       strings.TrimSpace(status),
			CommentCount: commentCount,
			SeenAt:       seenAt.UTC(),
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate forge_mr_thread_seen: %w", err)
	}
	return out, nil
}

func (d *DB) loadViewerApprovalsByMR(
	ctx context.Context,
	mrIDs []int64,
	viewerByRepo map[int64]string,
) (map[int64]bool, error) {
	out := make(map[int64]bool)
	if len(mrIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(mrIDs))
	args := make([]any, len(mrIDs))
	for i, id := range mrIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT e.merge_request_id, mr.repo_id, e.author
		FROM forge_mr_events e
		JOIN forge_merge_requests mr ON mr.id = e.merge_request_id
		WHERE e.merge_request_id IN (%s)
		  AND e.event_type IN ('approval', 'review')
		  AND (
			e.event_type = 'approval'
			OR LOWER(e.summary) LIKE '%%approved%%'
		  )`, strings.Join(placeholders, ","))
	rows, err := d.roQueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load viewer approvals: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			mrID   int64
			repoID int64
			author string
		)
		if err := rows.Scan(&mrID, &repoID, &author); err != nil {
			return nil, fmt.Errorf("scan viewer approval: %w", err)
		}
		if viewer, ok := viewerByRepo[repoID]; ok && strings.EqualFold(strings.TrimSpace(author), viewer) {
			out[mrID] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate viewer approvals: %w", err)
	}
	return out, nil
}

func computeThreadAttention(
	updatedAt time.Time,
	status string,
	resolved bool,
	commentCount int,
	latestAuthorIsViewer bool,
	hasSeen bool,
	seen threadSeenRow,
) (needsAttention bool, reason string, previousStatus string) {
	if !hasSeen {
		if latestAuthorIsViewer {
			if resolved {
				// Viewer wrote the last comment, and the thread was subsequently resolved/wontFix/closed.
				return true, "status_changed", ""
			}
			// Viewer wrote the last comment on an active thread: waiting on others.
			return false, "", ""
		}
		return true, "new_thread", ""
	}

	statusChanged := seen.Status != "" && !strings.EqualFold(seen.Status, status)
	hasNewReply := commentCount > seen.CommentCount && !latestAuthorIsViewer
	hasTimestampUpdate := updatedAt.After(seen.UpdatedAt) && !latestAuthorIsViewer

	if statusChanged {
		return true, "status_changed", seen.Status
	}
	if hasNewReply || hasTimestampUpdate {
		return true, "new_reply", ""
	}
	return false, "", ""
}

func parseThreadPosition(positionJSON string) (filePath string, line int, side string) {
	trimmed := strings.TrimSpace(positionJSON)
	if trimmed == "" {
		return "", 0, ""
	}
	var pos rawThreadPosition
	if err := json.Unmarshal([]byte(trimmed), &pos); err != nil {
		return "", 0, ""
	}
	if pos.NewPath != "" {
		return strings.TrimPrefix(pos.NewPath, "/"), pos.NewLine, "right"
	}
	if pos.OldPath != "" {
		return strings.TrimPrefix(pos.OldPath, "/"), pos.OldLine, "left"
	}
	return "", 0, ""
}

func isBotAuthorName(author string) bool {
	normalized := strings.ToLower(strings.TrimSpace(author))
	if normalized == "" {
		return false
	}
	if normalized == "agency" || normalized == "github copilot" {
		return true
	}
	if strings.Contains(normalized, "build service") ||
		strings.HasPrefix(normalized, "gitops") {
		return true
	}
	return strings.HasSuffix(normalized, "[bot]") ||
		strings.HasSuffix(normalized, "-bot") ||
		strings.HasSuffix(normalized, "bot")
}

func repoMatchesFilters(repo Repo, filters []RepoFilter) bool {
	for _, f := range filters {
		if f.Platform != "" && !strings.EqualFold(repo.Platform, f.Platform) {
			continue
		}
		if f.PlatformHost != "" && !strings.EqualFold(repo.PlatformHost, f.PlatformHost) {
			continue
		}
		if f.RepoPath != "" {
			if strings.EqualFold(strings.Trim(repo.RepoPath, "/"), strings.Trim(f.RepoPath, "/")) {
				return true
			}
			continue
		}
		if f.RepoOwner != "" && f.RepoName != "" &&
			strings.EqualFold(repo.Owner, f.RepoOwner) &&
			strings.EqualFold(repo.Name, f.RepoName) {
			return true
		}
	}
	return false
}

func threadMatchesSearch(
	repo Repo,
	prTitle string,
	prNumber int,
	filePath string,
	comments []CommentThreadMessage,
	search string,
) bool {
	if strings.Contains(strings.ToLower(prTitle), search) ||
		strings.Contains(strings.ToLower(repo.Name), search) ||
		strings.Contains(strings.ToLower(repo.Owner), search) ||
		strings.Contains(strings.ToLower(filePath), search) ||
		strings.Contains(fmt.Sprintf("#%d", prNumber), search) {
		return true
	}
	for _, c := range comments {
		if strings.Contains(strings.ToLower(c.Body), search) ||
			strings.Contains(strings.ToLower(c.Author), search) ||
			strings.Contains(strings.ToLower(c.AuthorDisplayName), search) {
			return true
		}
	}
	return false
}

func buildViewerMentionTargets(viewer RepoViewerLogin, extraDisplayNames ...string) []string {
	seen := make(map[string]struct{}, 4+len(extraDisplayNames))
	out := make([]string, 0, 4+len(extraDisplayNames))
	add := func(raw string) {
		normalized := strings.ToLower(strings.TrimSpace(raw))
		if normalized == "" {
			return
		}
		if _, exists := seen[normalized]; exists {
			return
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}

	add(viewer.Login)
	if local, _, hasAt := strings.Cut(strings.TrimSpace(viewer.Login), "@"); hasAt {
		add(local)
	}
	add(viewer.DisplayName)
	add(viewer.UserID)
	for _, name := range extraDisplayNames {
		add(name)
	}
	return out
}

func bodyMentionsAnyTarget(body string, lowerTargets []string) bool {
	if len(lowerTargets) == 0 || !strings.Contains(body, "@") {
		return false
	}
	lowerBody := strings.ToLower(body)
	for offset := 0; offset < len(lowerBody); {
		rel := strings.IndexByte(lowerBody[offset:], '@')
		if rel < 0 {
			return false
		}
		idx := offset + rel
		offset = idx + 1

		if idx > 0 {
			prev, _ := utf8.DecodeLastRuneInString(lowerBody[:idx])
			if isMentionLeadingBlocker(prev) {
				continue
			}
		}

		rest := lowerBody[idx+1:]
		if strings.HasPrefix(rest, "<") {
			if closeIdx := strings.IndexByte(rest, '>'); closeIdx > 1 {
				inner := strings.TrimSpace(rest[1:closeIdx])
				for _, target := range lowerTargets {
					if inner == target {
						return true
					}
				}
			}
			continue
		}

		for _, target := range lowerTargets {
			if !strings.HasPrefix(rest, target) {
				continue
			}
			after := rest[len(target):]
			if isMentionTrailingBoundary(after) {
				return true
			}
		}
	}
	return false
}

func isMentionLeadingBlocker(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) ||
		r == '_' || r == '.' || r == '-' || r == '+' || r == '%'
}

func isMentionTrailingBoundary(after string) bool {
	if after == "" {
		return true
	}
	next, nextSize := utf8.DecodeRuneInString(after)
	if unicode.IsLetter(next) || unicode.IsDigit(next) || next == '_' || next == '-' || next == '@' {
		return false
	}
	if next == '.' && len(after) > nextSize {
		afterDot, _ := utf8.DecodeRuneInString(after[nextSize:])
		if unicode.IsLetter(afterDot) || unicode.IsDigit(afterDot) {
			return false
		}
	}
	return true
}
