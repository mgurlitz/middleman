// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ThreadsView from "./ThreadsView.svelte";

const listCommentThreadsMock = vi.hoisted(() => vi.fn());
const markCommentThreadsSeenMock = vi.hoisted(() => vi.fn());
const navigateMock = vi.hoisted(() => vi.fn());
const subscribeDataChangedMock = vi.hoisted(() => vi.fn(() => () => {}));

vi.mock("../../api/generated/threads/threads.js", () => ({
  listCommentThreads: (...args: unknown[]) => listCommentThreadsMock(...args),
  markCommentThreadsSeen: (...args: unknown[]) => markCommentThreadsSeenMock(...args),
}));

vi.mock("../../context.js", () => ({
  getNavigate: () => navigateMock,
  getStores: () => ({
    events: {
      subscribeWorkspaceEvents: subscribeDataChangedMock,
    },
  }),
}));

vi.mock("../../stores/filter.svelte.js", () => ({
  getGlobalRepo: () => "",
}));

const sampleResponse = {
  total_threads: 1,
  attention_count: 1,
  groups: [
    {
      merge_request_id: 42,
      provider: "azure_devops",
      platform_host: "dev.azure.com",
      owner: "AcmeOrg/Payments",
      name: "Service",
      repo_path: "AcmeOrg/Payments/Service",
      number: 17,
      title: "Harden checkout retry loop",
      url: "https://dev.azure.com/AcmeOrg/Payments/_git/Service/pullrequest/17",
      state: "open",
      is_draft: false,
      author: "alice@example.com",
      author_display_name: "Alice",
      viewer_is_author: false,
      viewer_approved: true,
      latest_thread_updated_at: "2026-05-21T14:00:00Z",
      attention_count: 1,
      unresolved_count: 0,
      threads: [
        {
          merge_request_id: 42,
          thread_id: "55",
          status: "wontFix",
          resolvable: true,
          resolved: true,
          file_path: "src/checkout.go",
          line: 42,
          side: "right",
          updated_at: "2026-05-21T14:00:00Z",
          comment_count: 2,
          viewer_participated: true,
          viewer_mentioned: true,
          latest_author: "alice@example.com",
          latest_author_display_name: "Alice",
          latest_author_is_viewer: false,
          needs_attention: true,
          attention_reason: "status_changed",
          previous_status: "active",
          comments: [
            {
              event_id: 1,
              author: "me@example.com",
              author_display_name: "Me",
              body: "Should we bound retries here?",
              created_at: "2026-05-21T12:00:00Z",
            },
            {
              event_id: 2,
              author: "alice@example.com",
              author_display_name: "Alice",
              body: "Leaving unbounded for now, tracked separately.",
              created_at: "2026-05-21T13:00:00Z",
            },
          ],
        },
      ],
    },
  ],
};

describe("ThreadsView", () => {
  beforeEach(() => {
    listCommentThreadsMock.mockReset();
    markCommentThreadsSeenMock.mockReset();
    navigateMock.mockReset();
    listCommentThreadsMock.mockResolvedValue(sampleResponse);
    markCommentThreadsSeenMock.mockResolvedValue({ marked: 1 });
  });

  afterEach(() => {
    cleanup();
  });

  it("renders PR-grouped threads with status-change badge, approval chip, and expandable replies", async () => {
    render(ThreadsView);

    await waitFor(() => {
      expect(screen.getByText("Harden checkout retry loop")).toBeTruthy();
    });

    expect(screen.getByText("Approved by you")).toBeTruthy();
    expect(screen.getByText("src/checkout.go:42")).toBeTruthy();
    expect(screen.getByText("active → won't fix")).toBeTruthy();
    expect(screen.getByText("Mentioned", { selector: ".mentioned-chip" })).toBeTruthy();

    const threadLink = screen.getByRole("link", { name: "Open thread in provider" });
    expect(threadLink.getAttribute("href")).toBe(
      "https://dev.azure.com/AcmeOrg/Payments/_git/Service/pullrequest/17?_a=overview&discussionId=55",
    );

    const expandBtn = screen.getByRole("button", { name: /src\/checkout\.go:42/ });
    await fireEvent.click(expandBtn);

    expect(screen.getByText("Should we bound retries here?")).toBeTruthy();
    expect(screen.getByText("Leaving unbounded for now, tracked separately.")).toBeTruthy();
  });

  it("marks a thread as seen and reloads the list", async () => {
    render(ThreadsView);

    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Mark seen" })).toBeTruthy();
    });

    await fireEvent.click(screen.getByRole("button", { name: "Mark seen" }));

    await waitFor(() => {
      expect(markCommentThreadsSeenMock).toHaveBeenCalledWith({
        targets: [{ merge_request_id: 42, thread_id: "55" }],
      });
    });
    expect(listCommentThreadsMock.mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  it("re-queries with updated filter parameters", async () => {
    render(ThreadsView);

    await waitFor(() => {
      expect(listCommentThreadsMock).toHaveBeenCalledTimes(1);
    });

    await fireEvent.click(screen.getByRole("button", { name: "Needs attention" }));
    await waitFor(() => {
      expect(listCommentThreadsMock).toHaveBeenLastCalledWith(expect.objectContaining({ needs_attention: true }));
    });

    await fireEvent.click(screen.getByRole("button", { name: "My PRs" }));
    await waitFor(() => {
      expect(listCommentThreadsMock).toHaveBeenLastCalledWith(expect.objectContaining({ scope: "my_prs" }));
    });

    await fireEvent.click(screen.getByRole("button", { name: "Mentioned" }));
    await waitFor(() => {
      expect(listCommentThreadsMock).toHaveBeenLastCalledWith(expect.objectContaining({ scope: "mentioned" }));
    });

    await fireEvent.click(screen.getByRole("button", { name: "Include drafts" }));
    await waitFor(() => {
      expect(listCommentThreadsMock).toHaveBeenLastCalledWith(expect.objectContaining({ include_drafts: true }));
    });
  });
});
