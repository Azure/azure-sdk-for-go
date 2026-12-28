// Copyright (c) Microsoft Corporation.
// Licensed under the MIT License.

const fs = require("node:fs");

const WORKFLOW_MARKER = "<!-- gh-aw-workflow-id: mgmt-review -->";
const SHA_RE = /^[a-f0-9]{40}$/i;

function validErrors(errors) {
  return Array.isArray(errors) && errors.every((error) => typeof error === "string" && error.length > 0);
}

function ciFailuresBlock(review) {
  return review.pipeline.failures.length > 0 && !(review.mergeable === true && review.squash_merge_allowed === true &&
    ["clean", "unstable"].includes(review.mergeable_state));
}

function hasBlockers(review) {
  return review?.kind !== "review" || review.status !== "completed" ||
    review.errors.length > 0 || review.mergeability_errors.length > 0 ||
    review.mergeable === false ||
    ciFailuresBlock(review) ||
    review.breaking_changes.some((item) => !["skipped", "approved"].includes(item.status)) ||
    review.onboarding.some((item) => item.namespace.status !== "satisfied" ||
      item.readme.status === "unverifiable");
}

function needsAgent(review) {
  return review?.kind === "review" && review.status === "completed" &&
    (ciFailuresBlock(review) ||
      review.onboarding.some((item) => item.readme.status === "semantic-review-required"));
}

function assertReviewResult(review, prNumber, headSHA) {
  if (!Number.isSafeInteger(prNumber) || prNumber <= 0 || typeof headSHA !== "string" || !SHA_RE.test(headSHA)) {
    throw new Error("Invalid PR number or head SHA.");
  }
  const unknownBase = review?.base_sha === null && review?.base_ref === null;
  const validBase = unknownBase
    ? review?.status === "unverifiable"
    : typeof review?.base_sha === "string" && SHA_RE.test(review.base_sha) &&
      typeof review?.base_ref === "string" && review.base_ref.length > 0;
  if (!review || review.pr_number !== prNumber || review.head_sha !== headSHA || !validBase || !validErrors(review.errors)) {
    throw new Error("Missing, inconsistent, or stale deterministic review results; no review outputs may be published.");
  }
  if (review.kind === "provenance") {
    const ok = (review.status === "pass" && !unknownBase && Array.isArray(review.findings) && review.findings.length === 0 && review.errors.length === 0) ||
      (review.status === "manual-edits" && !unknownBase && Array.isArray(review.findings) && review.findings.length > 0 && review.errors.length === 0) ||
      (review.status === "unverifiable" && Array.isArray(review.findings) && review.errors.length > 0);
    if (!ok) throw new Error("Missing, inconsistent, or stale deterministic provenance result; no review outputs may be published.");
    return;
  }
  if (review.kind !== "review" || !["completed", "pending", "unverifiable"].includes(review.status) ||
      (review.status === "unverifiable" && review.errors.length === 0) ||
      (review.status !== "unverifiable" && (review.errors.length !== 0 || review.draft?.status !== "ready")) ||
      (review.status === "pending" && review.pipeline?.status !== "pending")) {
    throw new Error("Missing, inconsistent, or stale deterministic review results; no review outputs may be published.");
  }
  if (review.status === "completed") {
    const newCount = Array.isArray(review.modules) ? review.modules.filter((m) => m.first_onboard).length : -1;
    const validBreaking = Array.isArray(review.breaking_changes) && review.breaking_changes.every((item) =>
      Array.isArray(item.items) && item.items.every((entry) => ["Approved", "Unapproved", "Unverifiable"].includes(entry.status)));
    const validOnboarding = Array.isArray(review.onboarding) && review.onboarding.every((item) =>
      ["satisfied", "missing", "unverifiable"].includes(item.namespace?.status) &&
      (item.namespace.status !== "satisfied" || (typeof item.namespace.issue === "string" && item.namespace.issue.trim().length > 0)) &&
      ["semantic-review-required", "unverifiable"].includes(item.readme?.status));
    if (review.pipeline?.status !== "completed" || !Array.isArray(review.pipeline.failures) ||
        review.pipeline.classification_required !== ciFailuresBlock(review) ||
        !Array.isArray(review.modules) || !validOnboarding || !validBreaking ||
        !validErrors(review.mergeability_errors) ||
        review.breaking_changes.length !== review.modules.length || review.onboarding.length !== newCount) {
      throw new Error("The deterministic per-module review results are incomplete or invalid.");
    }
  }
}

async function removeInProgress({ github, context, core }, prNumber) {
  try {
    await github.rest.issues.removeLabel({ ...context.repo, issue_number: prNumber, name: "mgmt-review-in-progress" });
  } catch (error) {
    if (error.status !== 404) throw error;
    core.info("The in-progress label was already removed.");
  }
}

async function completeReview(api, prNumber) {
  await removeInProgress(api, prNumber);
  await api.github.rest.issues.addLabels({
    ...api.context.repo, issue_number: prNumber, labels: ["mgmt-review-analyzed"],
  });
}

async function assertPRCurrent(api, { prNumber, headSHA, baseSHA = null, baseRef = null, readiness = null }) {
  const { data: pr } = await api.github.rest.pulls.get({ ...api.context.repo, pull_number: prNumber });
  const readinessChanged = readiness && (pr.draft !== false ||
    (readiness.mergeability_errors.length === 0 && (
      typeof pr.mergeable !== "boolean" || typeof pr.mergeable_state !== "string" ||
      pr.mergeable_state === "unknown" || pr.mergeable !== readiness.mergeable ||
      pr.mergeable_state !== readiness.mergeable_state)));
  if (pr.state !== "open" || pr.head.sha !== headSHA ||
      (baseSHA !== null && (pr.base?.sha !== baseSHA || pr.base?.ref !== baseRef)) ||
      readinessChanged) {
    await removeInProgress(api, prNumber);
    throw new Error("The PR head, base, or readiness changed, readiness is unavailable, or the PR closed. No review outputs were published; request a new review.");
  }
  return pr;
}

async function assertReviewCurrent(api, review, prNumber, headSHA, readiness = null) {
  assertReviewResult(review, prNumber, headSHA);
  return assertPRCurrent(api, {
    prNumber, headSHA, baseSHA: review.base_sha, baseRef: review.base_ref, readiness,
  });
}

function markdown(value) {
  return String(value).replace(/[\\`*_{}[\]()<>!|#]/g, "\\$&").replace(/[\r\n]/g, " ");
}

function formatProvenanceComment(review) {
  const lines = [WORKFLOW_MARKER];
  if (review.findings.length > 0) {
    lines.push("## Manual Edits to Auto-Generated Files Detected", "",
      "Non-automation commits changed protected files:", "");
    for (const finding of review.findings) {
      lines.push(`- ${markdown(finding.file)} - commit ${markdown(finding.sha.slice(0, 12))}, author ${markdown(finding.author)}`);
    }
  }
  if (review.status === "unverifiable") {
    lines.push("", "## Generated-File Review - Manual Review Required", "",
      "Generated-file provenance could not be verified:", "");
    for (const error of review.errors) lines.push(`- ${markdown(error)}`);
  }
  lines.push("", "**Action required:** A maintainer must review the listed edits or verification failures. Revert unauthorized generated-file changes or resolve the verification failure, then re-apply `mgmt-review-needed`.",
    "", "This PR is not ready to merge based on the generated-file provenance check.");
  return lines.join("\n");
}

function formatReviewComment(review, body = "") {
  if (review.kind === "provenance") return formatProvenanceComment(review);
  if (review.status === "pending") {
    return `${WORKFLOW_MARKER}\n## ⏳ Pipeline Checks Still Running\n\nThe \`go - pullrequest\` pipeline checks have not completed yet. Analysis cannot proceed until all checks finish.\n\n**Action required:** Re-trigger this workflow by re-applying the \`mgmt-review-needed\` label after the pipeline checks have completed.`;
  }
  if (review.status === "unverifiable") {
    return `${WORKFLOW_MARKER}\n## Deterministic Review - Manual Review Required\n\n${review.errors.map((error) => `- ${markdown(error)}`).join("\n")}\n\n**Action required:** Resolve the verification failure or request maintainer review, then re-apply \`mgmt-review-needed\`. This PR is not ready to merge.`;
  }
  const lines = [WORKFLOW_MARKER];
  for (const item of review.breaking_changes.filter((item) => item.status !== "skipped")) {
    lines.push("", "## Breaking-Change Review", "",
      `**Module:** \`${markdown(item.path)}\`${item.version ? ` (\`${markdown(item.version)}\`)` : ""}`, "");
    if (item.items.length) {
      lines.push("| Breaking change | Status | Reason |", "| --- | --- | --- |");
      for (const change of item.items) {
        lines.push(`| ${markdown(change.text)} | ${change.status} | ${markdown(change.reason)} |`);
      }
    }
    for (const error of item.errors) lines.push(`- Verification failure: ${markdown(error)}`);
    const url = item.source_missing
      ? item.source_url.replace("/blob/", "/tree/").replace(/\/sdk-suppressions\.yaml$/, "")
      : item.source_url;
    if (url) {
      lines.push("", `Approval source: [${item.source_missing ? "pinned specification directory" : "sdk-suppressions.yaml"}](${url.replace(/[()]/g, (char) => `%${char.charCodeAt(0).toString(16)}`)}).`);
    }
    if (item.status === "approved") lines.push("", "All breaking changes are approved.");
    else lines.push("", "**Action required:** A reviewer must manually review each unapproved or unverifiable item and confirm the required Go SDK breaking-change approval.");
  }
  const outstanding = [];
  for (const item of review.onboarding) {
    const module = `\`${markdown(item.path)}\``;
    if (item.namespace.status === "missing") outstanding.push(`- **Namespace approval** (${module}): no approval was established by the available Release Plan or namespace-related PR comment signals. Get namespace approval and comment its GitHub issue or PR link.`);
    if (item.namespace.status === "unverifiable") outstanding.push(`- **Namespace approval** (${module}): ${item.namespace.errors.map(markdown).join("; ")}. A maintainer must verify approval.`);
    if (item.readme.status === "unverifiable") outstanding.push(`- **README service name** (\`${markdown(item.path)}/README.md\`): ${item.readme.errors.map(markdown).join("; ")}. Resolve the access failure before naming review.`);
  }
  if (review.mergeability_errors.length) {
    lines.push("", "## Mergeability Verification", "",
      ...review.mergeability_errors.map((error) => `- ${markdown(error)}`),
      "", "**Action required:** A maintainer must verify the mergeability information before declaring readiness.");
  }
  if (review.mergeable === false) {
    lines.push("", "## Merge Conflicts", "",
      "**Action required:** Resolve the conflicts with the target branch before merging.");
  }
  const semantic = body.replaceAll(WORKFLOW_MARKER, "").trim();
  if (semantic) lines.push("", semantic);
  else if (!hasBlockers(review)) lines.push("", "## PR is ready to merge");
  if (outstanding.length) {
    const heading = "## ⚠️ First On-Board Service — Action Required";
    if (!semantic.split("\n").includes(heading)) {
      lines.push("", heading, "",
        "This PR cannot be merged until the following onboarding requirements are completed:", "");
    }
    lines.push(...outstanding);
  }
  return lines.join("\n");
}

function assertAgentOutput(review, output) {
  const blocked = hasBlockers(review);
  const visit = (value) => {
    if (!value || typeof value !== "object") return;
    for (const [key, child] of Object.entries(value)) {
      if (key === "body" && typeof child === "string") {
        const text = child.replace(/<!--[\s\S]*?-->/g, "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
          .replace(/<[^>]*>/g, "").replace(/[\\`*_]/g, "").replace(/\s+/g, " ");
        if (/\bPR is ready to merge\b/i.test(text) &&
            (blocked || review.onboarding.some((item) => !child.includes(`${item.path}/README.md`)))) {
          throw new Error("The agent claimed merge readiness despite deterministic review blockers.");
        }
      }
      visit(child);
    }
  };
  visit(output);
}

function prepareAgentOutput(review, output) {
  const items = Array.isArray(output) ? output : output?.items;
  if (!Array.isArray(items) || items.length !== 1 || items[0]?.type !== "add_comment" ||
      typeof items[0].body !== "string" || !items[0].body.trim()) {
    throw new Error("The agent must supply exactly one comment and no other actions.");
  }
  const prepared = [{ ...items[0], body: formatReviewComment(review, items[0].body) }];
  assertAgentOutput(review, prepared);
  return Array.isArray(output) ? prepared : { ...output, items: prepared };
}

async function guardAndPrepareAgentOutput(api, { review, prNumber, headSHA, outputPath, fsImpl = fs }) {
  assertReviewResult(review, prNumber, headSHA);
  if (!needsAgent(review)) {
    throw new Error("Only reviews requiring semantic analysis may publish agent outputs.");
  }
  await assertReviewCurrent(api, review, prNumber, headSHA, review);
  const output = JSON.parse(fsImpl.readFileSync(outputPath, "utf8"));
  fsImpl.writeFileSync(outputPath, JSON.stringify(prepareAgentOutput(review, output)));
}

function isWorkflowComment(comment, repo) {
  const body = typeof comment?.body === "string" ? comment.body : "";
  const callMarker = `<!-- gh-aw-workflow-call-id: ${repo.owner}/${repo.repo}/mgmt-review -->`;
  if (!body.includes(WORKFLOW_MARKER) && !body.includes(callMarker)) return false;
  return !comment.user || (comment.user.type === "Bot" && comment.user.login === "github-actions[bot]");
}

async function hideOlderComments({ github, context, core }, prNumber, currentCommentId) {
  if (!github.rest?.issues?.listComments || typeof github.graphql !== "function") return;
  try {
    const comments = await github.paginate(github.rest.issues.listComments, {
      ...context.repo, issue_number: prNumber, per_page: 100,
    });
    for (const comment of comments) {
      if (comment.id === currentCommentId || !comment.node_id || !isWorkflowComment(comment, context.repo)) continue;
      await github.graphql(`
        mutation($id: ID!) {
          minimizeComment(input: {subjectId: $id, classifier: OUTDATED}) {
            minimizedComment { isMinimized }
          }
        }`, { id: comment.node_id });
    }
  } catch (error) {
    (core.warning || core.info || (() => {}))(
      `Could not hide older mgmt-review comments: ${error?.message || String(error)}`,
    );
  }
}

async function publishDeterministicReview(api, { review, prNumber, headSHA, jobResult }) {
  if (!review) {
    const message = `The trusted review_checks job ended ${jobResult} without producing review results. Inspect its workflow logs and request a fresh review.`;
    api.core.error(message);
    review = {
      kind: "review", status: "unverifiable", needs_agent: false,
      pr_number: prNumber, head_sha: headSHA, base_sha: null, base_ref: null,
      errors: [message], modules: [], onboarding: [], breaking_changes: [], mergeability_errors: [],
    };
  }
  assertReviewResult(review, prNumber, headSHA);
  if (review.kind === "provenance" && review.status === "pass") {
    throw new Error("Passing provenance must use the full review pipeline.");
  }
  if (needsAgent(review)) {
    throw new Error("Reviews requiring semantic analysis must use the agent publisher.");
  }
  const readiness = review.kind === "review" && review.status === "completed" ? review : null;
  await assertReviewCurrent(api, review, prNumber, headSHA, readiness);
  const created = await api.github.rest.issues.createComment({
    ...api.context.repo, issue_number: prNumber, body: formatReviewComment(review),
  });
  await hideOlderComments(api, prNumber, created?.data?.id);
  await completeReview(api, prNumber);
}

async function completePublishedReview(api, { review, prNumber, headSHA, commentId }) {
  assertReviewResult(review, prNumber, headSHA);
  if (!needsAgent(review)) {
    throw new Error("Only agent-reviewed PRs use post-publication completion.");
  }
  const id = Number(commentId);
  if (!Number.isSafeInteger(id) || id <= 0) throw new Error("No successfully published review comment ID was provided.");
  const { data: comment } = await api.github.rest.issues.getComment({ ...api.context.repo, comment_id: id });
  const { owner, repo } = api.context.repo;
  const issueURL = `${api.context.apiUrl || "https://api.github.com"}/repos/${owner}/${repo}/issues/${prNumber}`;
  if (comment.id !== id || comment.issue_url !== issueURL ||
      typeof comment.body !== "string" || !comment.body.includes(WORKFLOW_MARKER)) {
    throw new Error("The published comment does not match this management review.");
  }
  await assertReviewCurrent(api, review, prNumber, headSHA);
  await completeReview(api, prNumber);
}

module.exports = {
  WORKFLOW_MARKER, ciFailuresBlock, hasBlockers, needsAgent, assertReviewResult, assertPRCurrent,
  assertReviewCurrent, formatReviewComment, assertAgentOutput, prepareAgentOutput,
  guardAndPrepareAgentOutput, publishDeterministicReview, completePublishedReview, completeReview,
};
