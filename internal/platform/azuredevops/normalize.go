package azuredevops

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.kenn.io/forge/platform"
)

type projectRefDTO struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Visibility     string `json:"visibility"`
	LastUpdateTime string `json:"lastUpdateTime"`
}

type repositoryDTO struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	WebURL          string        `json:"webUrl"`
	RemoteURL       string        `json:"remoteUrl"`
	DefaultBranch   string        `json:"defaultBranch"`
	Project         projectRefDTO `json:"project"`
	IsDisabled      bool          `json:"isDisabled"`
	IsInMaintenance bool          `json:"isInMaintenance"`
}

type identityDTO struct {
	DisplayName string `json:"displayName"`
	UniqueName  string `json:"uniqueName"`
	ID          string `json:"id"`
	IsContainer bool   `json:"isContainer"`
	Descriptor  string `json:"descriptor"`
}

type commitRefDTO struct {
	CommitID string `json:"commitId"`
	URL      string `json:"url"`
}

type linkHrefDTO struct {
	Href string `json:"href"`
}

type pullRequestLinksDTO struct {
	Web linkHrefDTO `json:"web"`
}

type pullRequestDTO struct {
	PullRequestID         int                 `json:"pullRequestId"`
	CodeReviewID          int                 `json:"codeReviewId"`
	Status                string              `json:"status"`
	Title                 string              `json:"title"`
	Description           string              `json:"description"`
	CreationDate          string              `json:"creationDate"`
	ClosedDate            string              `json:"closedDate"`
	IsDraft               bool                `json:"isDraft"`
	CreatedBy             identityDTO         `json:"createdBy"`
	ClosedBy              identityDTO         `json:"closedBy"`
	SourceRefName         string              `json:"sourceRefName"`
	TargetRefName         string              `json:"targetRefName"`
	MergeStatus           string              `json:"mergeStatus"`
	LastMergeSourceCommit *commitRefDTO       `json:"lastMergeSourceCommit"`
	LastMergeTargetCommit *commitRefDTO       `json:"lastMergeTargetCommit"`
	LastMergeCommit       *commitRefDTO       `json:"lastMergeCommit"`
	Repository            repositoryDTO       `json:"repository"`
	Links                 pullRequestLinksDTO `json:"_links"`
}

type threadPositionDTO struct {
	Line   int `json:"line"`
	Offset int `json:"offset"`
}

type threadContextDTO struct {
	FilePath       string             `json:"filePath"`
	RightFileStart *threadPositionDTO `json:"rightFileStart"`
	RightFileEnd   *threadPositionDTO `json:"rightFileEnd"`
	LeftFileStart  *threadPositionDTO `json:"leftFileStart"`
	LeftFileEnd    *threadPositionDTO `json:"leftFileEnd"`
}

type threadDTO struct {
	ID              int64             `json:"id"`
	Status          string            `json:"status"`
	PublishedDate   string            `json:"publishedDate"`
	LastUpdatedDate string            `json:"lastUpdatedDate"`
	IsDeleted       bool              `json:"isDeleted"`
	ThreadContext   *threadContextDTO `json:"threadContext"`
	Comments        []commentDTO      `json:"comments"`
}

type commentDTO struct {
	ID              int64       `json:"id"`
	ParentCommentID int64       `json:"parentCommentId"`
	Content         string      `json:"content"`
	PublishedDate   string      `json:"publishedDate"`
	LastUpdatedDate string      `json:"lastUpdatedDate"`
	CommentType     string      `json:"commentType"`
	IsDeleted       bool        `json:"isDeleted"`
	Author          identityDTO `json:"author"`
}

type pullRequestIterationDTO struct {
	ID              int           `json:"id"`
	Description     string        `json:"description"`
	Reason          string        `json:"reason"`
	CreatedDate     string        `json:"createdDate"`
	UpdatedDate     string        `json:"updatedDate"`
	Author          identityDTO   `json:"author"`
	SourceRefCommit *commitRefDTO `json:"sourceRefCommit"`
	TargetRefCommit *commitRefDTO `json:"targetRefCommit"`
	CommonRefCommit *commitRefDTO `json:"commonRefCommit"`
}

type repoScope struct {
	Org     string
	Project string
	Repo    string
}

func parseProjectScope(owner string) (repoScope, error) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(owner), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return repoScope{}, &platform.Error{
			Code:     platform.ErrCodeInvalidRepoRef,
			Provider: platform.KindAzureDevOps,
			Field:    "owner",
			Err:      fmt.Errorf("azure_devops owner must be ORG/PROJECT"),
		}
	}
	return repoScope{Org: parts[0], Project: parts[1]}, nil
}

func parseRepoScope(ref platform.RepoRef) (repoScope, error) {
	repoPath := strings.Trim(strings.TrimSpace(ref.RepoPath), "/")
	if repoPath != "" {
		parts := strings.Split(repoPath, "/")
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			return repoScope{}, &platform.Error{
				Code:     platform.ErrCodeInvalidRepoRef,
				Provider: platform.KindAzureDevOps,
				Field:    "repo_path",
				Err:      fmt.Errorf("azure_devops repo_path must be ORG/PROJECT/REPO"),
			}
		}
		return repoScope{Org: parts[0], Project: parts[1], Repo: parts[2]}, nil
	}
	scope, err := parseProjectScope(ref.Owner)
	if err != nil {
		return repoScope{}, err
	}
	repo := strings.Trim(strings.TrimSpace(ref.Name), "/")
	if repo == "" || strings.Contains(repo, "/") {
		return repoScope{}, &platform.Error{
			Code:     platform.ErrCodeInvalidRepoRef,
			Provider: platform.KindAzureDevOps,
			Field:    "name",
			Err:      fmt.Errorf("azure_devops repo name must be a single path segment"),
		}
	}
	scope.Repo = repo
	return scope, nil
}

func NormalizeRepository(host, org, requestedProject string, repo repositoryDTO) platform.Repository {
	project := strings.TrimSpace(repo.Project.Name)
	if project == "" {
		project = strings.TrimSpace(requestedProject)
	}
	name := strings.TrimSpace(repo.Name)
	owner := strings.TrimSpace(org) + "/" + project
	webURL := strings.TrimSpace(repo.WebURL)
	if webURL == "" {
		webURL = strings.TrimSpace(repo.RemoteURL)
	}
	cloneURL := strings.TrimSpace(repo.RemoteURL)
	defaultBranch := trimRefPrefix(repo.DefaultBranch)
	updatedAt := parseAzureTime(repo.Project.LastUpdateTime)
	repositoryUUID, _ := platform.ParseRepositoryUUID(repo.ID)
	ref := platform.RepoRef{
		Key:           platform.RepositoryUUIDKey(repositoryUUID),
		Platform:      platform.KindAzureDevOps,
		Host:          host,
		Owner:         owner,
		Name:          name,
		RepoPath:      owner + "/" + name,
		WebURL:        webURL,
		CloneURL:      cloneURL,
		DefaultBranch: defaultBranch,
	}
	return platform.Repository{
		Ref:           ref,
		Private:       normalizeProjectVisibility(repo.Project.Visibility),
		Archived:      repo.IsDisabled || repo.IsInMaintenance,
		DefaultBranch: defaultBranch,
		WebURL:        webURL,
		CloneURL:      cloneURL,
		UpdatedAt:     updatedAt,
	}
}

func normalizeProjectVisibility(visibility string) *bool {
	switch strings.ToLower(strings.TrimSpace(visibility)) {
	case "private":
		v := true
		return &v
	case "public":
		v := false
		return &v
	default:
		return nil
	}
}

func NormalizePullRequest(host string, scope repoScope, fallback platform.RepoRef, pr pullRequestDTO) platform.MergeRequest {
	repoRef := fallback
	if strings.TrimSpace(pr.Repository.ID) != "" || strings.TrimSpace(pr.Repository.Name) != "" {
		repo := NormalizeRepository(host, scope.Org, scope.Project, pr.Repository)
		repoRef = mergeRepoRefFallback(repo.Ref, fallback)
	}
	createdAt := parseAzureTime(pr.CreationDate)
	closedAt := timePtr(parseAzureTime(pr.ClosedDate))
	updatedAt := createdAt
	if closedAt != nil {
		updatedAt = *closedAt
	}
	author, authorDisplay := normalizeIdentity(pr.CreatedBy)
	state := normalizePullRequestState(pr.Status)
	mr := platform.MergeRequest{
		Repo:               repoRef,
		PlatformID:         int64(pr.PullRequestID),
		PlatformExternalID: strconv.Itoa(pr.PullRequestID),
		Number:             pr.PullRequestID,
		URL:                pullRequestWebURL(host, scope, pr, repoRef),
		Title:              pr.Title,
		Author:             author,
		AuthorDisplayName:  authorDisplay,
		State:              state,
		IsDraft:            pr.IsDraft,
		Body:               pr.Description,
		HeadBranch:         trimRefPrefix(pr.SourceRefName),
		BaseBranch:         trimRefPrefix(pr.TargetRefName),
		HeadSHA:            commitID(pr.LastMergeSourceCommit),
		BaseSHA:            commitID(pr.LastMergeTargetCommit),
		HeadRepoCloneURL:   repoRef.CloneURL,
		MergeableState:     normalizeMergeStatus(pr.MergeStatus),
		CreatedAt:          createdAt,
		UpdatedAt:          updatedAt,
		LastActivityAt:     updatedAt,
	}
	switch state {
	case "merged":
		mr.MergedAt = closedAt
		mr.MergedBy, _ = normalizeIdentity(pr.ClosedBy)
	case "closed":
		mr.ClosedAt = closedAt
	}
	return mr
}

func NormalizeMergeRequestEvents(
	repo platform.RepoRef,
	mrNumber int,
	threads []threadDTO,
) ([]platform.MergeRequestEvent, error) {
	return NormalizeMergeRequestTimelineEvents(repo, mrNumber, threads, nil)
}

func NormalizeMergeRequestTimelineEvents(
	repo platform.RepoRef,
	mrNumber int,
	threads []threadDTO,
	iterations []pullRequestIterationDTO,
) ([]platform.MergeRequestEvent, error) {
	events := make([]platform.MergeRequestEvent, 0, len(iterations))
	for _, thread := range threads {
		for _, comment := range thread.Comments {
			event, ok := normalizeThreadCommentEvent(repo, mrNumber, thread, comment)
			if !ok {
				continue
			}
			events = append(events, event)
		}
	}
	iterationEvents, err := normalizeIterationEvents(repo, mrNumber, iterations)
	if err != nil {
		return nil, err
	}
	events = append(events, iterationEvents...)
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].CreatedAt.Equal(events[j].CreatedAt) {
			return events[i].DedupeKey < events[j].DedupeKey
		}
		return events[i].CreatedAt.Before(events[j].CreatedAt)
	})
	return events, nil
}

type threadCommentMetadata struct {
	ADOThreadStatus   string `json:"ado_thread_status,omitempty"`
	ThreadUpdatedAt   string `json:"thread_updated_at,omitempty"`
	AuthorDisplayName string `json:"author_display_name,omitempty"`
	AuthorIsBot       bool   `json:"author_is_bot,omitempty"`
}

func normalizeThreadCommentEvent(
	repo platform.RepoRef,
	mrNumber int,
	thread threadDTO,
	comment commentDTO,
) (platform.MergeRequestEvent, bool) {
	commentType := strings.ToLower(strings.TrimSpace(comment.CommentType))
	if thread.IsDeleted || comment.IsDeleted {
		return platform.MergeRequestEvent{}, false
	}
	body := strings.TrimSpace(comment.Content)
	author, authorDisplay := normalizeIdentity(comment.Author)
	event := platform.MergeRequestEvent{
		Repo:               repo,
		PlatformID:         comment.ID,
		PlatformExternalID: fmt.Sprintf("%d:%d", thread.ID, comment.ID),
		MergeRequestNumber: mrNumber,
		Author:             author,
		CreatedAt:          commentTime(comment),
		DedupeKey:          fmt.Sprintf("%s:%s:%s:mr:%d:thread:%d:comment:%d", platform.KindAzureDevOps, repo.Host, repo.DisplayName(), mrNumber, thread.ID, comment.ID),
	}
	switch commentType {
	case "", "text":
		if body == "" {
			return platform.MergeRequestEvent{}, false
		}
		event.EventType = "issue_comment"
		event.Body = body
		if thread.ID > 0 {
			event.ThreadID = strconv.FormatInt(thread.ID, 10)
		}
		status := canonicalThreadStatus(thread.Status)
		if status != "" && status != "unknown" {
			event.Resolvable = true
			event.Resolved = isResolvedThreadStatus(status)
		}
		event.PositionJSON = serializeThreadContext(thread.ThreadContext)
		meta := threadCommentMetadata{
			ADOThreadStatus:   status,
			AuthorDisplayName: authorDisplay,
			AuthorIsBot:       isBotIdentity(comment.Author),
		}
		if updatedAt := threadUpdatedTime(thread, comment); !updatedAt.IsZero() {
			meta.ThreadUpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
		}
		if rawMeta, err := json.Marshal(meta); err == nil && string(rawMeta) != "{}" {
			event.MetadataJSON = string(rawMeta)
		}
		return event, true
	case "system":
		eventType, summary, ok := normalizeSystemCommentEvent(body)
		if !ok {
			return platform.MergeRequestEvent{}, false
		}
		event.EventType = eventType
		event.Summary = summary
		event.Body = body
		return event, true
	default:
		return platform.MergeRequestEvent{}, false
	}
}

func canonicalThreadStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "active":
		return "active"
	case "pending":
		return "pending"
	case "fixed":
		return "fixed"
	case "wontfix":
		return "wontFix"
	case "closed":
		return "closed"
	case "bydesign":
		return "byDesign"
	case "unknown":
		return "unknown"
	default:
		return strings.TrimSpace(raw)
	}
}

func isResolvedThreadStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "fixed", "wontfix", "closed", "bydesign":
		return true
	default:
		return false
	}
}

func isBotIdentity(identity identityDTO) bool {
	if identity.IsContainer {
		return true
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(identity.Descriptor)), "svc.") {
		return true
	}
	for _, raw := range []string{identity.UniqueName, identity.DisplayName} {
		normalized := strings.ToLower(strings.TrimSpace(raw))
		if normalized == "" {
			continue
		}
		if normalized == "agency" || normalized == "github copilot" {
			return true
		}
		if strings.Contains(normalized, "build service") ||
			strings.HasPrefix(normalized, "gitops") {
			return true
		}
		if strings.HasSuffix(normalized, "[bot]") ||
			strings.HasSuffix(normalized, "-bot") ||
			strings.HasSuffix(normalized, "bot") {
			return true
		}
	}
	return false
}

func serializeThreadContext(ctx *threadContextDTO) string {
	if ctx == nil {
		return ""
	}
	filePath := strings.TrimPrefix(strings.TrimSpace(ctx.FilePath), "/")
	if filePath == "" {
		return ""
	}
	pos := make(map[string]any, 4)
	if ctx.RightFileStart != nil && ctx.RightFileStart.Line > 0 {
		pos["new_path"] = filePath
		pos["new_line"] = ctx.RightFileStart.Line
	} else if ctx.LeftFileStart != nil && ctx.LeftFileStart.Line > 0 {
		pos["old_path"] = filePath
		pos["old_line"] = ctx.LeftFileStart.Line
	} else {
		pos["new_path"] = filePath
	}
	encoded, err := json.Marshal(pos)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func threadUpdatedTime(thread threadDTO, comment commentDTO) time.Time {
	latest := commentTime(comment)
	for _, candidate := range []time.Time{
		parseAzureTime(thread.PublishedDate),
		parseAzureTime(thread.LastUpdatedDate),
	} {
		if candidate.After(latest) {
			latest = candidate
		}
	}
	return latest
}

var systemCommentTagPattern = regexp.MustCompile(`<[^>]+>`)

func normalizeSystemCommentEvent(body string) (eventType, summary string, ok bool) {
	normalized := normalizeSystemCommentBody(body)
	switch {
	case isApprovalSystemComment(normalized):
		return "approval", approvalSummary(normalized), true
	case isMergedSystemComment(normalized):
		return "merged", "Merged", true
	default:
		return "", "", false
	}
}

func normalizeSystemCommentBody(body string) string {
	unescaped := html.UnescapeString(strings.TrimSpace(body))
	stripped := systemCommentTagPattern.ReplaceAllString(unescaped, " ")
	return strings.Join(strings.Fields(stripped), " ")
}

func isApprovalSystemComment(body string) bool {
	normalized := strings.ToLower(strings.TrimSpace(body))
	if normalized == "" {
		return false
	}
	if strings.Contains(normalized, "not approved") || strings.Contains(normalized, "unapproved") {
		return false
	}
	return strings.Contains(normalized, "approved with suggestions") ||
		strings.Contains(normalized, "approved this pull request") ||
		strings.Contains(normalized, "approved the pull request") ||
		strings.Contains(normalized, "approved")
}

func approvalSummary(body string) string {
	normalized := strings.ToLower(strings.TrimSpace(body))
	if strings.Contains(normalized, "approved with suggestions") {
		return "approved with suggestions"
	}
	return "approved this pull request"
}

func isMergedSystemComment(body string) bool {
	normalized := strings.Trim(strings.ToLower(strings.TrimSpace(body)), ".!?")
	return normalized == "merged" || strings.HasPrefix(normalized, "merged ")
}

type iterationEventMetadata struct {
	IterationID    int    `json:"iteration_id"`
	Reason         string `json:"reason,omitempty"`
	Description    string `json:"description,omitempty"`
	CompareFromSHA string `json:"compare_from_sha,omitempty"`
	CompareToSHA   string `json:"compare_to_sha,omitempty"`
	SourceRefSHA   string `json:"source_ref_sha,omitempty"`
	TargetRefSHA   string `json:"target_ref_sha,omitempty"`
	CommonRefSHA   string `json:"common_ref_sha,omitempty"`
}

func normalizeIterationEvents(
	repo platform.RepoRef,
	mrNumber int,
	iterations []pullRequestIterationDTO,
) ([]platform.MergeRequestEvent, error) {
	if len(iterations) == 0 {
		return nil, nil
	}
	sorted := append([]pullRequestIterationDTO(nil), iterations...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].ID == sorted[j].ID {
			return iterationTime(sorted[i]).Before(iterationTime(sorted[j]))
		}
		return sorted[i].ID < sorted[j].ID
	})
	events := make([]platform.MergeRequestEvent, 0, len(sorted))
	for i, iteration := range sorted {
		toSHA := commitID(iteration.SourceRefCommit)
		if toSHA == "" {
			continue
		}
		fromSHA := ""
		if i > 0 {
			fromSHA = commitID(sorted[i-1].SourceRefCommit)
		}
		if fromSHA == "" {
			fromSHA = commitID(iteration.CommonRefCommit)
		}
		if fromSHA == "" {
			fromSHA = commitID(iteration.TargetRefCommit)
		}
		author, _ := normalizeIdentity(iteration.Author)
		metadata, err := json.Marshal(iterationEventMetadata{
			IterationID:    iteration.ID,
			Reason:         strings.TrimSpace(iteration.Reason),
			Description:    strings.TrimSpace(iteration.Description),
			CompareFromSHA: fromSHA,
			CompareToSHA:   toSHA,
			SourceRefSHA:   toSHA,
			TargetRefSHA:   commitID(iteration.TargetRefCommit),
			CommonRefSHA:   commitID(iteration.CommonRefCommit),
		})
		if err != nil {
			return nil, fmt.Errorf("encode Azure iteration metadata: %w", err)
		}
		body := fmt.Sprintf("Source updated: %s -> %s", shortSHA(fromSHA), shortSHA(toSHA))
		if fromSHA == "" {
			body = fmt.Sprintf("Source updated to %s", shortSHA(toSHA))
		}
		if description := strings.TrimSpace(iteration.Description); description != "" {
			body += "\n" + description
		} else if reason := strings.TrimSpace(iteration.Reason); reason != "" {
			body += "\nReason: " + reason
		}
		events = append(events, platform.MergeRequestEvent{
			Repo:               repo,
			PlatformID:         int64(iteration.ID),
			PlatformExternalID: strconv.Itoa(iteration.ID),
			MergeRequestNumber: mrNumber,
			EventType:          "iteration",
			Author:             author,
			Summary:            fmt.Sprintf("Iteration %d", iteration.ID),
			Body:               body,
			MetadataJSON:       string(metadata),
			CreatedAt:          iterationTime(iteration),
			DedupeKey:          fmt.Sprintf("%s:%s:%s:mr:%d:iteration:%d", platform.KindAzureDevOps, repo.Host, repo.DisplayName(), mrNumber, iteration.ID),
		})
	}
	return events, nil
}

func iterationTime(iteration pullRequestIterationDTO) time.Time {
	if t := parseAzureTime(iteration.UpdatedDate); !t.IsZero() {
		return t
	}
	return parseAzureTime(iteration.CreatedDate)
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func countCommentEvents(events []platform.MergeRequestEvent) int {
	count := 0
	for _, event := range events {
		if event.EventType == "issue_comment" {
			count++
		}
	}
	return count
}

func latestEventTime(events []platform.MergeRequestEvent) time.Time {
	var latest time.Time
	for _, event := range events {
		if event.CreatedAt.After(latest) {
			latest = event.CreatedAt
		}
	}
	return latest
}

func normalizeIdentity(identity identityDTO) (string, string) {
	author := strings.TrimSpace(identity.UniqueName)
	display := strings.TrimSpace(identity.DisplayName)
	if author == "" {
		author = display
	}
	if display == "" || display == author {
		return author, ""
	}
	return author, display
}

func normalizePullRequestState(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		return "open"
	case "completed":
		return "merged"
	case "abandoned":
		return "closed"
	default:
		return strings.TrimSpace(status)
	}
}

func normalizeMergeStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "succeeded":
		return "clean"
	case "conflicts":
		return "dirty"
	case "rejectedbypolicy":
		return "blocked"
	case "queued", "inprogress":
		return "unknown"
	case "failure", "notset":
		return "unknown"
	default:
		return ""
	}
}

func mergeRepoRefFallback(primary, fallback platform.RepoRef) platform.RepoRef {
	if primary.Key.IsZero() {
		primary.Key = fallback.Key
	}
	if primary.Host == "" {
		primary.Host = fallback.Host
	}
	if primary.Name == "" && fallback.Name != "" {
		primary.Name = fallback.Name
		if primary.Owner != "" {
			primary.RepoPath = primary.Owner + "/" + primary.Name
		}
	}
	if primary.WebURL == "" {
		primary.WebURL = fallback.WebURL
	}
	if primary.CloneURL == "" {
		primary.CloneURL = fallback.CloneURL
	}
	if primary.DefaultBranch == "" {
		primary.DefaultBranch = fallback.DefaultBranch
	}
	return primary
}

func pullRequestWebURL(host string, scope repoScope, pr pullRequestDTO, repo platform.RepoRef) string {
	if href := strings.TrimSpace(pr.Links.Web.Href); href != "" {
		return href
	}
	if pr.PullRequestID <= 0 {
		return ""
	}
	webURL := strings.TrimRight(strings.TrimSpace(repo.WebURL), "/")
	if webURL == "" {
		webURL = defaultRepoWebURL(host, scope, repo)
	}
	if webURL == "" {
		return ""
	}
	return webURL + "/pullrequest/" + strconv.Itoa(pr.PullRequestID)
}

func defaultRepoWebURL(host string, scope repoScope, repo platform.RepoRef) string {
	host = strings.TrimRight(strings.TrimSpace(host), "/")
	if host == "" {
		host = strings.TrimRight(strings.TrimSpace(repo.Host), "/")
	}
	org := strings.TrimSpace(scope.Org)
	project := strings.TrimSpace(scope.Project)
	if ownerScope, err := parseProjectScope(repo.Owner); err == nil {
		org = ownerScope.Org
		project = ownerScope.Project
	}
	repoName := strings.TrimSpace(repo.Name)
	if repoName == "" {
		repoName = strings.TrimSpace(scope.Repo)
	}
	if host == "" || org == "" || project == "" || repoName == "" {
		return ""
	}
	return "https://" + host + "/" + url.PathEscape(org) + "/" + url.PathEscape(project) + "/_git/" + url.PathEscape(repoName)
}

func trimRefPrefix(ref string) string {
	return strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/")
}

func commitID(commit *commitRefDTO) string {
	if commit == nil {
		return ""
	}
	return strings.TrimSpace(commit.CommitID)
}

func commentTime(comment commentDTO) time.Time {
	if t := parseAzureTime(comment.PublishedDate); !t.IsZero() {
		return t
	}
	return parseAzureTime(comment.LastUpdatedDate)
}

func parseAzureTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
