<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { EmptyState, formatRelativeTime, hashColor } from "@kenn-io/kit-ui";
  import ArrowUpRightIcon from "@lucide/svelte/icons/arrow-up-right";
  import CheckIcon from "@lucide/svelte/icons/check";
  import CheckCheckIcon from "@lucide/svelte/icons/check-check";
  import ChevronDownIcon from "@lucide/svelte/icons/chevron-down";
  import ChevronRightIcon from "@lucide/svelte/icons/chevron-right";
  import MessageSquareIcon from "@lucide/svelte/icons/message-square";
  import RefreshCwIcon from "@lucide/svelte/icons/refresh-cw";
  import SearchIcon from "@lucide/svelte/icons/search";
  import {
    listCommentThreads,
    markCommentThreadsSeen,
  } from "../../api/generated/threads/threads.js";
  import type {
    CommentThreadItemDTO,
    CommentThreadPRGroupDTO,
    ListCommentThreadsParams,
  } from "../../api/generated/models/index.js";
  import { getNavigate, getStores } from "../../context.js";
  import { buildPullRequestRoute } from "../../routes.js";
  import { getGlobalRepo } from "../../stores/filter.svelte.js";

  type PRStateFilter = "open" | "merged" | "closed" | "all";
  type ThreadStatusFilter = "all" | "unresolved" | "resolved";
  type ScopeFilter = "all" | "my_prs" | "participated" | "mentioned";

  const navigate = getNavigate();
  const { events } = getStores();

  let prState = $state<PRStateFilter>("open");
  let threadStatus = $state<ThreadStatusFilter>("all");
  let scope = $state<ScopeFilter>("all");
  let needsAttentionOnly = $state(false);
  let includeDrafts = $state(false);
  let searchInput = $state("");
  let searchQuery = $state("");

  let groups = $state<CommentThreadPRGroupDTO[]>([]);
  let totalThreads = $state(0);
  let attentionCount = $state(0);
  let loading = $state(true);
  let errorMessage = $state<string | null>(null);
  let expandedThreads = $state<Record<string, boolean>>({});
  let markingKeys = $state<Record<string, boolean>>({});

  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let requestSeq = 0;

  const globalRepo = $derived(getGlobalRepo());

  function threadKey(mrID: number, threadID: string): string {
    return `${mrID}:${threadID}`;
  }

  function statusLabel(status: string): string {
    switch (status.toLowerCase()) {
      case "wontfix":
        return "won't fix";
      case "bydesign":
        return "by design";
      case "fixed":
        return "fixed";
      case "closed":
        return "closed";
      case "pending":
        return "pending";
      case "active":
        return "active";
      default:
        return status || "active";
    }
  }

  function attentionBadgeLabel(thread: CommentThreadItemDTO): string {
    if (thread.previous_status) {
      return `${statusLabel(thread.previous_status)} → ${statusLabel(thread.status)}`;
    }
    if (thread.attention_reason === "status_changed") {
      return `Status: ${statusLabel(thread.status)}`;
    }
    if (thread.attention_reason === "new_reply") {
      return "New reply";
    }
    return "New thread";
  }

  function locationLabel(thread: CommentThreadItemDTO): string {
    if (!thread.file_path) return "General";
    return thread.line ? `${thread.file_path}:${thread.line}` : thread.file_path;
  }

  function threadExternalURL(group: CommentThreadPRGroupDTO, thread: CommentThreadItemDTO): string {
    if (!group.url) return "";
    if (group.provider === "azure_devops" && thread.thread_id) {
      try {
        const url = new URL(group.url);
        url.searchParams.set("_a", "overview");
        url.searchParams.set("discussionId", thread.thread_id);
        return url.toString();
      } catch {
        const sep = group.url.includes("?") ? "&" : "?";
        return `${group.url}${sep}_a=overview&discussionId=${encodeURIComponent(thread.thread_id)}`;
      }
    }
    return group.url;
  }

  function displayAuthor(author: string, displayName?: string): string {
    return displayName?.trim() || author;
  }

  function toggleExpanded(mrID: number, threadID: string): void {
    const key = threadKey(mrID, threadID);
    expandedThreads = {
      ...expandedThreads,
      [key]: !expandedThreads[key],
    };
  }

  function openPullRequest(group: CommentThreadPRGroupDTO): void {
    navigate(
      buildPullRequestRoute({
        provider: group.provider,
        platformHost: group.platform_host,
        owner: group.owner,
        name: group.name,
        repoPath: group.repo_path || `${group.owner}/${group.name}`,
        number: group.number,
      }),
    );
  }

  async function loadThreads(): Promise<void> {
    const seq = ++requestSeq;
    loading = true;
    errorMessage = null;
    try {
      const trimmedSearch = searchQuery.trim();
      const params: ListCommentThreadsParams = {
        pr_state: prState,
        thread_status: threadStatus,
        scope,
        ...(needsAttentionOnly ? { needs_attention: true } : {}),
        ...(includeDrafts ? { include_drafts: true } : {}),
        ...(globalRepo ? { repo: globalRepo } : {}),
        ...(trimmedSearch ? { search: trimmedSearch } : {}),
      };
      const resp = await listCommentThreads(params);
      if (seq !== requestSeq) return;
      groups = resp.groups ?? [];
      totalThreads = resp.total_threads ?? 0;
      attentionCount = resp.attention_count ?? 0;
    } catch (err) {
      if (seq !== requestSeq) return;
      errorMessage = err instanceof Error ? err.message : "Failed to load comment threads";
    } finally {
      if (seq === requestSeq) {
        loading = false;
      }
    }
  }

  async function markThreadSeen(mrID: number, threadID: string): Promise<void> {
    const key = threadKey(mrID, threadID);
    if (markingKeys[key]) return;
    markingKeys = { ...markingKeys, [key]: true };
    try {
      await markCommentThreadsSeen({
        targets: [{ merge_request_id: mrID, thread_id: threadID }],
      });
      await loadThreads();
    } catch (err) {
      errorMessage = err instanceof Error ? err.message : "Failed to mark thread seen";
    } finally {
      const next = { ...markingKeys };
      delete next[key];
      markingKeys = next;
    }
  }

  async function markPRSeen(mrID: number): Promise<void> {
    const key = `pr:${mrID}`;
    if (markingKeys[key]) return;
    markingKeys = { ...markingKeys, [key]: true };
    try {
      await markCommentThreadsSeen({
        targets: [{ merge_request_id: mrID }],
      });
      await loadThreads();
    } catch (err) {
      errorMessage = err instanceof Error ? err.message : "Failed to mark PR threads seen";
    } finally {
      const next = { ...markingKeys };
      delete next[key];
      markingKeys = next;
    }
  }

  function handleSearchInput(e: Event): void {
    const value = (e.currentTarget as HTMLInputElement).value;
    searchInput = value;
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      searchQuery = value;
    }, 200);
  }

  $effect(() => {
    // Re-fetch whenever any filter or global repo selection changes.
    void prState;
    void threadStatus;
    void scope;
    void needsAttentionOnly;
    void includeDrafts;
    void globalRepo;
    void searchQuery;
    void loadThreads();
  });

  let unsubSync: (() => void) | undefined;

  onMount(() => {
    unsubSync = events.subscribeWorkspaceEvents((notification) => {
      if (notification.type === "data_changed") {
        void loadThreads();
      }
    });
  });

  onDestroy(() => {
    clearTimeout(searchTimer);
    unsubSync?.();
  });
</script>

<section class="threads-page" aria-label="PR comment threads">
  <header class="threads-toolbar">
    <div class="toolbar-row">
      <div class="toolbar-title">
        <MessageSquareIcon size={16} aria-hidden="true" />
        <h1>Threads</h1>
        <span class="toolbar-count">
          {totalThreads} {totalThreads === 1 ? "thread" : "threads"}
        </span>
        {#if attentionCount > 0}
          <span class="attention-pill">{attentionCount} updated</span>
        {/if}
      </div>

      <div class="toolbar-actions">
        <label class="search-box">
          <SearchIcon size={13} aria-hidden="true" />
          <input
            type="search"
            placeholder="Filter threads, files, PRs..."
            value={searchInput}
            oninput={handleSearchInput}
            aria-label="Filter comment threads"
          />
        </label>
        <button
          type="button"
          class="icon-btn"
          onclick={() => void loadThreads()}
          disabled={loading}
          title="Refresh threads"
          aria-label="Refresh threads"
        >
          <RefreshCwIcon size={14} class={loading ? "spin" : ""} aria-hidden="true" />
        </button>
      </div>
    </div>

    <div class="filter-bar">
      <div class="segmented" role="group" aria-label="Attention filter">
        <button
          type="button"
          class={["seg-btn", !needsAttentionOnly && "active"]}
          aria-pressed={!needsAttentionOnly}
          onclick={() => (needsAttentionOnly = false)}
        >
          All
        </button>
        <button
          type="button"
          class={["seg-btn", needsAttentionOnly && "active"]}
          aria-pressed={needsAttentionOnly}
          onclick={() => (needsAttentionOnly = true)}
        >
          Needs attention
        </button>
      </div>

      <div class="segmented" role="group" aria-label="Ownership scope">
        <button
          type="button"
          class={["seg-btn", scope === "all" && "active"]}
          aria-pressed={scope === "all"}
          onclick={() => (scope = "all")}
        >
          All mine
        </button>
        <button
          type="button"
          class={["seg-btn", scope === "my_prs" && "active"]}
          aria-pressed={scope === "my_prs"}
          onclick={() => (scope = "my_prs")}
        >
          My PRs
        </button>
        <button
          type="button"
          class={["seg-btn", scope === "participated" && "active"]}
          aria-pressed={scope === "participated"}
          onclick={() => (scope = "participated")}
        >
          Participated
        </button>
        <button
          type="button"
          class={["seg-btn", scope === "mentioned" && "active"]}
          aria-pressed={scope === "mentioned"}
          onclick={() => (scope = "mentioned")}
        >
          Mentioned
        </button>
      </div>

      <div class="segmented" role="group" aria-label="Thread status">
        <button
          type="button"
          class={["seg-btn", threadStatus === "all" && "active"]}
          aria-pressed={threadStatus === "all"}
          onclick={() => (threadStatus = "all")}
        >
          Any status
        </button>
        <button
          type="button"
          class={["seg-btn", threadStatus === "unresolved" && "active"]}
          aria-pressed={threadStatus === "unresolved"}
          onclick={() => (threadStatus = "unresolved")}
        >
          Unresolved
        </button>
        <button
          type="button"
          class={["seg-btn", threadStatus === "resolved" && "active"]}
          aria-pressed={threadStatus === "resolved"}
          onclick={() => (threadStatus = "resolved")}
        >
          Resolved
        </button>
      </div>

      <div class="segmented" role="group" aria-label="Pull request state">
        <button
          type="button"
          class={["seg-btn", prState === "open" && "active"]}
          aria-pressed={prState === "open"}
          onclick={() => (prState = "open")}
        >
          Open PRs
        </button>
        <button
          type="button"
          class={["seg-btn", prState === "merged" && "active"]}
          aria-pressed={prState === "merged"}
          onclick={() => (prState = "merged")}
        >
          Merged
        </button>
        <button
          type="button"
          class={["seg-btn", prState === "closed" && "active"]}
          aria-pressed={prState === "closed"}
          onclick={() => (prState = "closed")}
        >
          Closed
        </button>
        <button
          type="button"
          class={["seg-btn", prState === "all" && "active"]}
          aria-pressed={prState === "all"}
          onclick={() => (prState = "all")}
        >
          All PRs
        </button>
      </div>

      <button
        type="button"
        class={["toggle-pill", includeDrafts && "active"]}
        aria-pressed={includeDrafts}
        onclick={() => (includeDrafts = !includeDrafts)}
      >
        Include drafts
      </button>
    </div>
  </header>

  <div class="threads-body">
    {#if errorMessage}
      <div class="threads-error" role="alert">{errorMessage}</div>
    {/if}

    {#if loading && groups.length === 0}
      <div class="threads-loading">Loading comment threads...</div>
    {:else if groups.length === 0}
      <EmptyState
        title="No matching comment threads"
        description="Threads from your pull requests (excluding top-level bot comments), threads you have commented in, and threads where someone mentioned you will appear here after syncing."
      />
    {:else}
      <div class="pr-groups">
        {#each groups as group (group.merge_request_id)}
          <article class="pr-group">
            <div class="pr-group-header">
              <div class="pr-header-main">
                <span
                  class="repo-badge"
                  style={`color: ${hashColor(`${group.provider}/${group.platform_host}/${group.repo_path || `${group.owner}/${group.name}`}`)}`}
                >
                  {group.name}
                </span>
                <button
                  type="button"
                  class="pr-title-btn"
                  onclick={() => openPullRequest(group)}
                >
                  <span class="pr-number">#{group.number}</span>
                  <span class="pr-title">{group.title}</span>
                </button>
                <span class={["state-pill", `state-pill--${group.is_draft ? "draft" : group.state}`]}>
                  {group.is_draft ? "Draft" : group.state}
                </span>
                {#if group.viewer_is_author}
                  <span class="meta-pill">Your PR</span>
                {/if}
                {#if group.viewer_approved}
                  <span class="meta-pill meta-pill--approved">Approved by you</span>
                {/if}
              </div>

              <div class="pr-header-actions">
                <span class="pr-updated" title={group.latest_thread_updated_at}>
                  {formatRelativeTime(group.latest_thread_updated_at)}
                </span>
                {#if group.attention_count > 0}
                  <button
                    type="button"
                    class="seen-btn"
                    disabled={!!markingKeys[`pr:${group.merge_request_id}`]}
                    onclick={() => void markPRSeen(group.merge_request_id)}
                    title="Mark all threads on this PR as seen"
                  >
                    <CheckCheckIcon size={13} aria-hidden="true" />
                    <span>Mark PR seen</span>
                  </button>
                {/if}
                {#if group.url}
                  <a
                    class="ext-link"
                    href={group.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    title="Open pull request in provider"
                    aria-label="Open pull request in provider"
                  >
                    <ArrowUpRightIcon size={14} aria-hidden="true" />
                  </a>
                {/if}
              </div>
            </div>

            <div class="thread-list">
              {#each group.threads as thread (thread.thread_id)}
                {@const key = threadKey(group.merge_request_id, thread.thread_id)}
                {@const isExpanded = !!expandedThreads[key]}
                {@const firstComment = thread.comments[0]}
                {@const lastComment = thread.comments[thread.comments.length - 1]}
                {@const threadUrl = threadExternalURL(group, thread)}
                <div class={["thread-card", thread.needs_attention && "thread-card--attention"]}>
                  <div class="thread-card-top">
                    <button
                      type="button"
                      class="thread-expand-btn"
                      aria-expanded={isExpanded}
                      onclick={() => toggleExpanded(group.merge_request_id, thread.thread_id)}
                    >
                      {#if isExpanded}
                        <ChevronDownIcon size={14} aria-hidden="true" />
                      {:else}
                        <ChevronRightIcon size={14} aria-hidden="true" />
                      {/if}
                      <span class="thread-location" title={locationLabel(thread)}>
                        {locationLabel(thread)}
                      </span>
                      <span class={["thread-status-chip", thread.resolved ? "resolved" : "active"]}>
                        {statusLabel(thread.status)}
                      </span>
                      {#if thread.viewer_mentioned}
                        <span class="mentioned-chip">Mentioned</span>
                      {/if}
                      {#if thread.needs_attention}
                        <span class="attention-reason-chip">
                          {attentionBadgeLabel(thread)}
                        </span>
                      {/if}
                      <span class="thread-reply-count">
                        {thread.comment_count} {thread.comment_count === 1 ? "comment" : "comments"}
                      </span>
                    </button>

                    <div class="thread-card-right">
                      <span class="thread-updated" title={thread.updated_at}>
                        {formatRelativeTime(thread.updated_at)}
                      </span>
                      {#if thread.needs_attention}
                        <button
                          type="button"
                          class="seen-btn"
                          disabled={!!markingKeys[key]}
                          onclick={() => void markThreadSeen(group.merge_request_id, thread.thread_id)}
                          title="Mark thread seen"
                        >
                          <CheckIcon size={13} aria-hidden="true" />
                          <span>Mark seen</span>
                        </button>
                      {/if}
                      {#if threadUrl}
                        <a
                          class="ext-link"
                          href={threadUrl}
                          target="_blank"
                          rel="noopener noreferrer"
                          title="Open thread in provider"
                          aria-label="Open thread in provider"
                        >
                          <ArrowUpRightIcon size={13} aria-hidden="true" />
                        </a>
                      {/if}
                    </div>
                  </div>

                  {#if !isExpanded && firstComment}
                    <div class="thread-preview">
                      <div class="preview-line">
                        <span class="preview-author">
                          {displayAuthor(firstComment.author, firstComment.author_display_name)}
                        </span>
                        <span class="preview-body">{firstComment.body}</span>
                      </div>
                      {#if lastComment && lastComment.event_id !== firstComment.event_id}
                        <div class="preview-line preview-line--latest">
                          <span class="preview-author">
                            ↳ {displayAuthor(lastComment.author, lastComment.author_display_name)}
                          </span>
                          <span class="preview-body">{lastComment.body}</span>
                        </div>
                      {/if}
                    </div>
                  {:else if isExpanded}
                    <div class="thread-conversation">
                      {#each thread.comments as msg (msg.event_id)}
                        <div class="comment-entry">
                          <div class="comment-entry-meta">
                            <span class="comment-author">
                              {displayAuthor(msg.author, msg.author_display_name)}
                            </span>
                            {#if msg.author_is_bot}
                              <span class="bot-chip">bot</span>
                            {/if}
                            <span class="comment-time" title={msg.created_at}>
                              {formatRelativeTime(msg.created_at)}
                            </span>
                          </div>
                          <p class="comment-body">{msg.body}</p>
                        </div>
                      {/each}
                    </div>
                  {/if}
                </div>
              {/each}
            </div>
          </article>
        {/each}
      </div>
    {/if}
  </div>
</section>

<style>
  .threads-page {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
    background: var(--bg-primary);
    color: var(--text-primary);
  }

  .threads-toolbar {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 12px 16px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-secondary);
  }

  .toolbar-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }

  .toolbar-title {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .toolbar-title h1 {
    margin: 0;
    font-size: var(--font-size-md);
    font-weight: 600;
  }

  .toolbar-count {
    font-size: var(--font-size-xs);
    color: var(--text-muted);
  }

  .attention-pill {
    font-size: var(--font-size-xs);
    font-weight: 600;
    padding: 2px 7px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--accent-amber) 18%, transparent);
    color: var(--accent-amber);
  }

  .toolbar-actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .search-box {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 8px;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--bg-primary);
    color: var(--text-muted);
  }

  .search-box input {
    border: none;
    outline: none;
    background: transparent;
    color: var(--text-primary);
    font-size: var(--font-size-xs);
    min-width: 190px;
  }

  .icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 5px 7px;
    border-radius: 6px;
    border: 1px solid var(--border);
    background: var(--bg-primary);
    color: var(--text-secondary);
    cursor: pointer;
  }

  .icon-btn:hover:not(:disabled) {
    color: var(--text-primary);
    background: var(--bg-hover);
  }

  .filter-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .segmented {
    display: inline-flex;
    border: 1px solid var(--border);
    border-radius: 6px;
    overflow: hidden;
    background: var(--bg-primary);
  }

  .seg-btn {
    border: none;
    background: transparent;
    color: var(--text-secondary);
    font-size: var(--font-size-xs);
    padding: 4px 9px;
    cursor: pointer;
  }

  .seg-btn + .seg-btn {
    border-left: 1px solid var(--border);
  }

  .seg-btn:hover {
    color: var(--text-primary);
    background: var(--bg-hover);
  }

  .seg-btn.active {
    background: var(--bg-active, color-mix(in srgb, var(--accent-blue) 18%, transparent));
    color: var(--text-primary);
    font-weight: 600;
  }

  .toggle-pill {
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--bg-primary);
    color: var(--text-secondary);
    font-size: var(--font-size-xs);
    padding: 4px 9px;
    cursor: pointer;
  }

  .toggle-pill:hover {
    color: var(--text-primary);
    background: var(--bg-hover);
  }

  .toggle-pill.active {
    background: var(--bg-active, color-mix(in srgb, var(--accent-blue) 18%, transparent));
    color: var(--text-primary);
    font-weight: 600;
  }

  .threads-body {
    flex: 1;
    overflow-y: auto;
    padding: 14px 16px 24px;
  }

  .threads-error {
    padding: 10px 12px;
    margin-bottom: 12px;
    border-radius: 6px;
    border: 1px solid var(--accent-red);
    color: var(--accent-red);
    font-size: var(--font-size-sm);
  }

  .threads-loading {
    padding: 24px;
    text-align: center;
    color: var(--text-muted);
    font-size: var(--font-size-sm);
  }

  .pr-groups {
    display: flex;
    flex-direction: column;
    gap: 14px;
    max-width: 1120px;
    margin: 0 auto;
  }

  .pr-group {
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--bg-secondary);
    overflow: hidden;
  }

  .pr-group-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
  }

  .pr-header-main {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex-wrap: wrap;
  }

  .repo-badge {
    font-size: var(--font-size-xs);
    font-weight: 600;
  }

  .pr-title-btn {
    display: inline-flex;
    align-items: baseline;
    gap: 6px;
    border: none;
    background: transparent;
    color: var(--text-primary);
    font-size: var(--font-size-sm);
    font-weight: 600;
    cursor: pointer;
    padding: 0;
    text-align: left;
  }

  .pr-title-btn:hover .pr-title {
    text-decoration: underline;
  }

  .pr-number {
    color: var(--text-muted);
    font-family: var(--font-mono);
    font-size: var(--font-size-xs);
  }

  .state-pill,
  .meta-pill,
  .thread-status-chip,
  .mentioned-chip,
  .attention-reason-chip,
  .bot-chip {
    font-size: var(--font-size-xs);
    padding: 1px 6px;
    border-radius: 999px;
    text-transform: capitalize;
  }

  .state-pill--open {
    background: color-mix(in srgb, var(--accent-green) 16%, transparent);
    color: var(--accent-green);
  }

  .state-pill--merged {
    background: color-mix(in srgb, var(--accent-purple) 16%, transparent);
    color: var(--accent-purple);
  }

  .state-pill--closed {
    background: color-mix(in srgb, var(--accent-red) 16%, transparent);
    color: var(--accent-red);
  }

  .state-pill--draft {
    background: color-mix(in srgb, var(--text-muted) 16%, transparent);
    color: var(--text-muted);
  }

  .meta-pill {
    background: color-mix(in srgb, var(--text-muted) 14%, transparent);
    color: var(--text-secondary);
    text-transform: none;
  }

  .meta-pill--approved {
    background: color-mix(in srgb, var(--accent-green) 16%, transparent);
    color: var(--accent-green);
  }

  .pr-header-actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .pr-updated,
  .thread-updated,
  .thread-reply-count,
  .comment-time {
    font-size: var(--font-size-xs);
    color: var(--text-muted);
  }

  .seen-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: var(--font-size-xs);
    padding: 3px 7px;
    border-radius: 5px;
    border: 1px solid var(--border);
    background: var(--bg-primary);
    color: var(--text-secondary);
    cursor: pointer;
  }

  .seen-btn:hover:not(:disabled) {
    color: var(--text-primary);
    background: var(--bg-hover);
  }

  .ext-link {
    display: inline-flex;
    align-items: center;
    color: var(--text-muted);
  }

  .ext-link:hover {
    color: var(--text-primary);
  }

  .thread-list {
    display: flex;
    flex-direction: column;
  }

  .thread-card {
    padding: 10px 12px;
    border-left: 3px solid transparent;
    background: var(--bg-primary);
  }

  .thread-card + .thread-card {
    border-top: 1px solid var(--border);
  }

  .thread-card--attention {
    border-left-color: var(--accent-amber);
  }

  .thread-card-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }

  .thread-expand-btn {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    border: none;
    background: transparent;
    color: var(--text-primary);
    padding: 0;
    cursor: pointer;
    flex-wrap: wrap;
    text-align: left;
  }

  .thread-location {
    font-family: var(--font-mono);
    font-size: var(--font-size-xs);
    color: var(--text-secondary);
  }

  .thread-status-chip.active {
    background: color-mix(in srgb, var(--accent-blue) 16%, transparent);
    color: var(--accent-blue);
  }

  .thread-status-chip.resolved {
    background: color-mix(in srgb, var(--text-muted) 16%, transparent);
    color: var(--text-muted);
  }

  .mentioned-chip {
    background: color-mix(in srgb, var(--accent-purple) 16%, transparent);
    color: var(--accent-purple);
    font-weight: 600;
    text-transform: none;
  }

  .attention-reason-chip {
    background: color-mix(in srgb, var(--accent-amber) 18%, transparent);
    color: var(--accent-amber);
    font-weight: 600;
    text-transform: none;
  }

  .thread-card-right {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .thread-preview {
    margin-top: 6px;
    padding-left: 21px;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .preview-line {
    display: flex;
    gap: 6px;
    font-size: var(--font-size-xs);
    color: var(--text-secondary);
    overflow: hidden;
  }

  .preview-line--latest {
    color: var(--text-primary);
  }

  .preview-author {
    font-weight: 600;
    flex-shrink: 0;
  }

  .preview-body {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .thread-conversation {
    margin-top: 8px;
    padding-left: 21px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .comment-entry {
    padding: 8px 10px;
    border-radius: 6px;
    border: 1px solid var(--border);
    background: var(--bg-secondary);
  }

  .comment-entry-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-bottom: 4px;
  }

  .comment-author {
    font-size: var(--font-size-xs);
    font-weight: 600;
  }

  .bot-chip {
    background: color-mix(in srgb, var(--text-muted) 16%, transparent);
    color: var(--text-muted);
    text-transform: lowercase;
  }

  .comment-body {
    margin: 0;
    font-size: var(--font-size-sm);
    white-space: pre-wrap;
    word-break: break-word;
  }

  :global(.spin) {
    animation: threads-spin 1s linear infinite;
  }

  @keyframes threads-spin {
    from {
      transform: rotate(0deg);
    }
    to {
      transform: rotate(360deg);
    }
  }
</style>
