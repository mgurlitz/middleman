package threadapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"go.kenn.io/forge/internal/db"
	"go.kenn.io/forge/internal/server/itemapi"
)

type Handlers struct {
	DB                               *db.DB
	ResolveAuthenticatedViewerLogins func(ctx context.Context, filters []db.RepoFilter) ([]db.RepoViewerLogin, error)
}

type ListCommentThreadsInput struct {
	Repo           string `query:"repo" doc:"Filter by repository (comma-separated)."`
	PRState        string `query:"pr_state" enum:"open,closed,merged,all" default:"open" doc:"Filter by pull request state."`
	ThreadStatus   string `query:"thread_status" enum:"all,unresolved,resolved" default:"all" doc:"Filter by thread resolution status."`
	Scope          string `query:"scope" enum:"all,my_prs,participated,mentioned" default:"all" doc:"Filter by thread ownership/participation."`
	NeedsAttention bool   `query:"needs_attention" doc:"Only include threads with unread replies or status changes."`
	IncludeDrafts  bool   `query:"include_drafts" doc:"Include draft pull requests."`
	Search         string `query:"search" doc:"Filter by PR title, repository, file path, or comment text."`
	Limit          int    `query:"limit" default:"100" minimum:"1" maximum:"500" doc:"Maximum number of PR groups to return."`
}

type CommentThreadMessageDTO struct {
	EventID           int64  `json:"event_id"`
	Author            string `json:"author"`
	AuthorDisplayName string `json:"author_display_name,omitempty"`
	AuthorIsBot       bool   `json:"author_is_bot,omitempty"`
	Body              string `json:"body"`
	CreatedAt         string `json:"created_at"`
}

type CommentThreadItemDTO struct {
	MergeRequestID          int64                     `json:"merge_request_id"`
	ThreadID                string                    `json:"thread_id"`
	Status                  string                    `json:"status"`
	Resolvable              bool                      `json:"resolvable"`
	Resolved                bool                      `json:"resolved"`
	FilePath                string                    `json:"file_path,omitempty"`
	Line                    int                       `json:"line,omitempty"`
	Side                    string                    `json:"side,omitempty"`
	UpdatedAt               string                    `json:"updated_at"`
	CommentCount            int                       `json:"comment_count"`
	ViewerParticipated      bool                      `json:"viewer_participated"`
	ViewerMentioned         bool                      `json:"viewer_mentioned"`
	LatestAuthor            string                    `json:"latest_author"`
	LatestAuthorDisplayName string                    `json:"latest_author_display_name,omitempty"`
	LatestAuthorIsViewer    bool                      `json:"latest_author_is_viewer"`
	NeedsAttention          bool                      `json:"needs_attention"`
	AttentionReason         string                    `json:"attention_reason,omitempty"`
	PreviousStatus          string                    `json:"previous_status,omitempty"`
	SeenAt                  string                    `json:"seen_at,omitempty"`
	Comments                []CommentThreadMessageDTO `json:"comments"`
}

type CommentThreadPRGroupDTO struct {
	MergeRequestID        int64                  `json:"merge_request_id"`
	Provider              string                 `json:"provider"`
	PlatformHost          string                 `json:"platform_host"`
	Owner                 string                 `json:"owner"`
	Name                  string                 `json:"name"`
	RepoPath              string                 `json:"repo_path,omitempty"`
	Number                int                    `json:"number"`
	Title                 string                 `json:"title"`
	URL                   string                 `json:"url"`
	State                 string                 `json:"state"`
	IsDraft               bool                   `json:"is_draft"`
	Author                string                 `json:"author"`
	AuthorDisplayName     string                 `json:"author_display_name,omitempty"`
	ViewerIsAuthor        bool                   `json:"viewer_is_author"`
	ViewerApproved        bool                   `json:"viewer_approved"`
	LatestThreadUpdatedAt string                 `json:"latest_thread_updated_at"`
	AttentionCount        int                    `json:"attention_count"`
	UnresolvedCount       int                    `json:"unresolved_count"`
	Threads               []CommentThreadItemDTO `json:"threads"`
}

type ListCommentThreadsResponseBody struct {
	Groups         []CommentThreadPRGroupDTO `json:"groups"`
	TotalThreads   int                       `json:"total_threads"`
	AttentionCount int                       `json:"attention_count"`
}

type ListCommentThreadsOutput struct {
	Body ListCommentThreadsResponseBody
}

type MarkThreadSeenTargetDTO struct {
	MergeRequestID int64  `json:"merge_request_id" minimum:"1"`
	ThreadID       string `json:"thread_id,omitempty" doc:"Specific thread ID, or omit to mark all threads on the PR seen."`
}

type MarkCommentThreadsSeenInput struct {
	Body struct {
		Targets []MarkThreadSeenTargetDTO `json:"targets" minItems:"1"`
	}
}

type MarkCommentThreadsSeenResponseBody struct {
	Marked int `json:"marked"`
}

type MarkCommentThreadsSeenOutput struct {
	Body MarkCommentThreadsSeenResponseBody
}

func (h *Handlers) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID:   "list-comment-threads",
		Method:        http.MethodGet,
		Path:          "/threads",
		DefaultStatus: http.StatusOK,
		Summary:       "List PR comment threads involving the authenticated user",
		Tags:          []string{"Threads"},
	}, h.ListCommentThreads)

	huma.Register(api, huma.Operation{
		OperationID:   "mark-comment-threads-seen",
		Method:        http.MethodPost,
		Path:          "/threads/seen",
		DefaultStatus: http.StatusOK,
		Summary:       "Mark one or more PR comment threads as seen",
		Tags:          []string{"Threads"},
	}, h.MarkCommentThreadsSeen)
}

func (h *Handlers) ListCommentThreads(
	ctx context.Context,
	input *ListCommentThreadsInput,
) (*ListCommentThreadsOutput, error) {
	repoFilters := itemapi.ParseRepoFilters(input.Repo)
	var viewerLogins []db.RepoViewerLogin
	if h.ResolveAuthenticatedViewerLogins != nil {
		var err error
		viewerLogins, err = h.ResolveAuthenticatedViewerLogins(ctx, repoFilters)
		if err != nil {
			return nil, huma.Error500InternalServerError("resolve viewer logins: " + err.Error())
		}
	}

	groups, err := h.DB.ListCommentThreadGroups(ctx, db.CommentThreadListOptions{
		ViewerLogins:   viewerLogins,
		RepoFilters:    repoFilters,
		PRState:        input.PRState,
		ThreadStatus:   input.ThreadStatus,
		Scope:          input.Scope,
		NeedsAttention: input.NeedsAttention,
		IncludeDrafts:  input.IncludeDrafts,
		Search:         input.Search,
		Limit:          input.Limit,
	})
	if err != nil {
		return nil, huma.Error500InternalServerError("list comment threads: " + err.Error())
	}

	respGroups := make([]CommentThreadPRGroupDTO, 0, len(groups))
	totalThreads := 0
	totalAttention := 0
	for _, g := range groups {
		threads := make([]CommentThreadItemDTO, 0, len(g.Threads))
		for _, t := range g.Threads {
			comments := make([]CommentThreadMessageDTO, 0, len(t.Comments))
			for _, c := range t.Comments {
				comments = append(comments, CommentThreadMessageDTO{
					EventID:           c.EventID,
					Author:            c.Author,
					AuthorDisplayName: c.AuthorDisplayName,
					AuthorIsBot:       c.AuthorIsBot,
					Body:              c.Body,
					CreatedAt:         c.CreatedAt.UTC().Format(time.RFC3339),
				})
			}
			itemDTO := CommentThreadItemDTO{
				MergeRequestID:          t.MergeRequestID,
				ThreadID:                t.ThreadID,
				Status:                  t.Status,
				Resolvable:              t.Resolvable,
				Resolved:                t.Resolved,
				FilePath:                t.FilePath,
				Line:                    t.Line,
				Side:                    t.Side,
				UpdatedAt:               t.UpdatedAt.UTC().Format(time.RFC3339),
				CommentCount:            t.CommentCount,
				ViewerParticipated:      t.ViewerParticipated,
				ViewerMentioned:         t.ViewerMentioned,
				LatestAuthor:            t.LatestAuthor,
				LatestAuthorDisplayName: t.LatestAuthorDisplayName,
				LatestAuthorIsViewer:    t.LatestAuthorIsViewer,
				NeedsAttention:          t.NeedsAttention,
				AttentionReason:         t.AttentionReason,
				PreviousStatus:          t.PreviousStatus,
				Comments:                comments,
			}
			if t.SeenAt != nil {
				itemDTO.SeenAt = t.SeenAt.UTC().Format(time.RFC3339)
			}
			threads = append(threads, itemDTO)
			totalThreads++
		}
		totalAttention += g.AttentionCount
		respGroups = append(respGroups, CommentThreadPRGroupDTO{
			MergeRequestID:        g.MergeRequestID,
			Provider:              g.Repo.Platform,
			PlatformHost:          g.Repo.PlatformHost,
			Owner:                 g.Repo.Owner,
			Name:                  g.Repo.Name,
			RepoPath:              g.Repo.RepoPath,
			Number:                g.Number,
			Title:                 g.Title,
			URL:                   g.URL,
			State:                 g.State,
			IsDraft:               g.IsDraft,
			Author:                g.Author,
			AuthorDisplayName:     g.AuthorDisplayName,
			ViewerIsAuthor:        g.ViewerIsAuthor,
			ViewerApproved:        g.ViewerApproved,
			LatestThreadUpdatedAt: g.LatestThreadUpdatedAt.UTC().Format(time.RFC3339),
			AttentionCount:        g.AttentionCount,
			UnresolvedCount:       g.UnresolvedCount,
			Threads:               threads,
		})
	}

	return &ListCommentThreadsOutput{
		Body: ListCommentThreadsResponseBody{
			Groups:         respGroups,
			TotalThreads:   totalThreads,
			AttentionCount: totalAttention,
		},
	}, nil
}

func (h *Handlers) MarkCommentThreadsSeen(
	ctx context.Context,
	input *MarkCommentThreadsSeenInput,
) (*MarkCommentThreadsSeenOutput, error) {
	targets := make([]db.CommentThreadSeenTarget, 0, len(input.Body.Targets))
	for _, t := range input.Body.Targets {
		if t.MergeRequestID <= 0 {
			continue
		}
		targets = append(targets, db.CommentThreadSeenTarget{
			MergeRequestID: t.MergeRequestID,
			ThreadID:       strings.TrimSpace(t.ThreadID),
		})
	}
	marked, err := h.DB.MarkCommentThreadsSeen(ctx, targets, time.Now().UTC())
	if err != nil {
		return nil, huma.Error500InternalServerError("mark comment threads seen: " + err.Error())
	}
	return &MarkCommentThreadsSeenOutput{
		Body: MarkCommentThreadsSeenResponseBody{
			Marked: marked,
		},
	}, nil
}
