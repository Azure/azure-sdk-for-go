// Copyright (c) Microsoft Corporation.
// Licensed under the MIT License.

const { checkProvenance, requireCount, textReader } = require("./generated-provenance.cjs");
const { authorization, devOpsReader, checkOnboarding } = require("./onboarding-review.cjs");
const { checkBreakingChanges, fetchSpecText } = require("./breaking-change-review.cjs");
const { assertPRCurrent, ciFailuresBlock, needsAgent } = require("./review-output.cjs");

async function markReadyForReview({ github }, pr, headSHA) {
  if (typeof pr.draft !== "boolean") throw new Error("The PR draft state is unavailable.");
  if (!pr.draft) return { status: "ready", converted: false };
  if (typeof pr.node_id !== "string" || !pr.node_id) throw new Error("The PR node ID is unavailable.");
  const data = await github.graphql(`
    mutation($id: ID!) {
      markPullRequestReadyForReview(input: {pullRequestId: $id}) {
        pullRequest { id isDraft headRefOid baseRefOid baseRefName }
      }
    }`, { id: pr.node_id });
  const current = data.markPullRequestReadyForReview?.pullRequest;
  if (current?.id !== pr.node_id || current.isDraft !== false || current.headRefOid !== headSHA ||
      current.baseRefOid !== pr.base.sha || current.baseRefName !== pr.base.ref) {
    throw new Error("Draft conversion failed or the PR changed during conversion.");
  }
  return { status: "ready", converted: true };
}

async function gatherModules({ github, context }, pr) {
  const files = await github.paginate(github.rest.pulls.listFiles, {
    ...context.repo, pull_number: pr.number, per_page: 100,
  });
  if (!Array.isArray(files) || files.length !== requireCount(pr.changed_files, "PR changed-file count") ||
      new Set(files.map((file) => file.filename)).size !== files.length) {
    throw new Error("The PR changed-file list is incomplete or inconsistent.");
  }
  const modules = new Map();
  for (const file of files) {
    if (typeof file.filename !== "string" || !file.filename ||
        !["added", "removed", "modified", "renamed", "copied", "changed", "unchanged"].includes(file.status) ||
        (["renamed", "copied"].includes(file.status) && typeof file.previous_filename !== "string")) {
      throw new Error("The PR changed-file list has incomplete file metadata.");
    }
    for (const filename of [file.filename, file.previous_filename]) {
      const path = filename?.match(/^(sdk\/resourcemanager\/[^/]+\/arm[^/]+)\//)?.[1];
      if (!path) continue;
      const module = modules.get(path) || { path, first_onboard: false };
      module.first_onboard ||= filename === file.filename && file.status === "added" && filename === `${path}/ci.yml`;
      modules.set(path, module);
    }
  }
  return [...modules.values()].sort((a, b) => a.path.localeCompare(b.path));
}

function pipelineCategory(name) {
  if (/^go - pullrequest \(Build Build\/Test on .+_go_\d+\)$/.test(name)) return "build-test";
  if (name === "go - pullrequest (Build Analyze)") return "analyze";
  if (name === "go - pullrequest (Build generate_job_matrix)") return "matrix";
  return "other";
}

async function checkPipelines({ github, context }, headSHA) {
  const checks = [];
  let expected;
  for (let page = 1; page <= 100; page++) {
    const { data } = await github.rest.checks.listForRef({
      ...context.repo, ref: headSHA, filter: "latest", per_page: 100, page,
    });
    const total = requireCount(data.total_count, "check-run count");
    expected ??= total;
    if (total !== expected || !Array.isArray(data.check_runs)) throw new Error("Inconsistent check-run pagination.");
    checks.push(...data.check_runs);
    if (checks.length === expected) break;
    if (data.check_runs.length < 100 || checks.length > expected || page === 100) {
      throw new Error("The check-run list is incomplete.");
    }
  }
  if (new Set(checks.map((check) => check.id)).size !== checks.length ||
      checks.some((check) => !Number.isSafeInteger(check.id) || check.head_sha !== headSHA ||
        typeof check.name !== "string")) {
    throw new Error("The check-run list has invalid, duplicate, or stale metadata.");
  }
  const pipeline = checks.filter((check) => check.name === "go - pullrequest" ||
    check.name.startsWith("go - pullrequest (Build "));
  if (pipeline.some((check) => !["queued", "in_progress", "completed"].includes(check.status))) {
    throw new Error("A pipeline check has an invalid status.");
  }
  const parent = pipeline.filter((check) => check.name === "go - pullrequest");
  if (parent.length > 1) throw new Error("Multiple current go - pullrequest parent checks were returned.");
  if (parent.length === 0 || pipeline.some((check) => check.status !== "completed")) {
    return { status: "pending", failures: [] };
  }
  const conclusions = ["success", "neutral", "skipped", "failure", "cancelled", "timed_out", "action_required", "stale"];
  if (pipeline.some((check) => !conclusions.includes(check.conclusion))) {
    throw new Error("A completed pipeline check has no valid conclusion.");
  }
  const extraChecks = checks.filter((check) => ["license/cla", "Verify Links"].includes(check.name) && check.status === "completed");
  if (extraChecks.some((check) => !conclusions.includes(check.conclusion))) {
    throw new Error("A completed PR check has no valid conclusion.");
  }
  return {
    status: "completed",
    failures: [...pipeline, ...extraChecks]
      .filter((check) => !["success", "neutral", "skipped"].includes(check.conclusion))
      .map((check) => ({
        name: check.name,
        conclusion: check.conclusion,
        category: pipelineCategory(check.name),
        title: check.output?.title || "",
        summary: check.output?.summary || "",
        target_url: check.details_url || check.target_url || null,
      })),
  };
}

function mergeabilityReady(pr) {
  return typeof pr.mergeable === "boolean" && typeof pr.mergeable_state === "string" && pr.mergeable_state !== "unknown";
}

async function runReview(api, {
  prNumber, headSHA, protectedFileMarker = "DO NOT EDIT", filePatterns = ["*.go"],
  azureDevOpsPAT, adoRead, fetchText = fetchSpecText,
  sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
}) {
  const provenance = await checkProvenance(api, { prNumber, headSHA, protectedFileMarker, filePatterns });
  if (provenance.status !== "pass") return { ...provenance, needs_agent: false };
  const result = {
    kind: "review", status: "unverifiable", needs_agent: false,
    pr_number: prNumber, head_sha: headSHA, base_sha: provenance.base_sha, base_ref: provenance.base_ref,
    modules: [], changed_file_count: null, draft: null, pipeline: null,
    onboarding: [], breaking_changes: [], mergeable: null, mergeable_state: null,
    squash_merge_allowed: null, mergeability_errors: [], errors: [],
  };
  try {
    let pr = await assertPRCurrent(api, { prNumber, headSHA, baseSHA: provenance.base_sha, baseRef: provenance.base_ref });
    if (pr.number !== prNumber) throw new Error("The PR identity changed.");
    result.draft = await markReadyForReview(api, pr, headSHA);
    result.pipeline = await checkPipelines(api, headSHA);
    if (result.pipeline.status === "pending") {
      result.status = "pending";
    } else {
      if (result.draft.converted) {
        pr = await assertPRCurrent(api, { prNumber, headSHA, baseSHA: provenance.base_sha, baseRef: provenance.base_ref });
      }
      // GitHub computes PR mergeability asynchronously after pushes or draft conversion.
      for (let attempt = 0; attempt < 3 && !mergeabilityReady(pr); attempt++) {
        await sleep(2000);
        pr = await assertPRCurrent(api, { prNumber, headSHA, baseSHA: provenance.base_sha, baseRef: provenance.base_ref });
      }
      result.mergeable = pr.mergeable;
      result.mergeable_state = pr.mergeable_state;
      if (!mergeabilityReady(pr)) {
        const message = "GitHub mergeability is not available yet; request a fresh review when it is computed.";
        result.mergeability_errors.push(message);
        api.core.warning(message);
      }
      result.modules = await gatherModules(api, pr);
      result.changed_file_count = pr.changed_files;
      if (result.pipeline.failures.length > 0) {
        try {
          const { data: repo } = await api.github.rest.repos.get(api.context.repo);
          if (typeof repo.allow_squash_merge !== "boolean") throw new Error("The repository squash-merge setting is unavailable.");
          result.squash_merge_allowed = repo.allow_squash_merge;
        } catch (error) {
          const message = error?.message || String(error);
          result.mergeability_errors.push(message);
          api.core.error(`Mergeability verification failed: ${message}`);
        }
      }
      result.pipeline.classification_required = ciFailuresBlock(result);
      const readText = textReader(api, headSHA);
      if (result.modules.some((module) => module.first_onboard)) {
        adoRead ||= devOpsReader(authorization(api.core, azureDevOpsPAT));
        result.onboarding = await checkOnboarding({ ...api, prNumber, commentCount: pr.comments },
          result.modules, pr.body, readText, adoRead);
      }
      for (const module of result.modules) {
        const review = await checkBreakingChanges(module.path, readText, fetchText);
        for (const error of review.errors) api.core.error(`Breaking-change review for ${module.path}: ${error}`);
        result.breaking_changes.push(review);
      }
      result.status = "completed";
      result.needs_agent = needsAgent(result);
    }
    await assertPRCurrent(api, { prNumber, headSHA, baseSHA: provenance.base_sha, baseRef: provenance.base_ref });
  } catch (error) {
    result.status = "unverifiable";
    result.needs_agent = false;
    const message = error?.message || String(error);
    result.errors.push(message);
    api.core.error(`Deterministic review could not be completed: ${message}`);
  }
  return result;
}

module.exports = { runReview, gatherModules, markReadyForReview, checkPipelines };
