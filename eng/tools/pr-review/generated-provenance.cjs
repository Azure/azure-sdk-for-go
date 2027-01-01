// Copyright (c) Microsoft Corporation.
// Licensed under the MIT License.

const { createHash } = require("node:crypto");
const { basename, matchesGlob } = require("node:path").posix;

function requireSHA(value) {
  if (typeof value !== "string" || !/^[a-f0-9]{40}$/i.test(value)) {
    throw new Error("Missing or invalid commit/blob SHA.");
  }
  return value;
}

function requireCount(value, name) {
  if (!Number.isSafeInteger(value) || value < 0) throw new Error(`Missing or invalid ${name}.`);
  return value;
}

async function blob(github, repo, sha) {
  requireSHA(sha);
  const { data } = await github.rest.git.getBlob({ ...repo, file_sha: sha });
  if (data.sha !== sha || data.encoding !== "base64" || typeof data.content !== "string") {
    throw new Error(`Incomplete blob response for ${sha}.`);
  }
  const content = Buffer.from(data.content, "base64");
  const hash = createHash("sha1").update(`blob ${content.length}\0`).update(content).digest("hex");
  if (content.length !== data.size || hash !== sha) throw new Error(`Truncated or invalid blob ${sha}.`);
  return content;
}

async function fileSHA(github, repo, ref, filename, allowMissing = false) {
  try {
    const { data } = await github.rest.repos.getContent({ ...repo, path: filename, ref });
    if (Array.isArray(data) || data.type !== "file") {
      throw new Error(`Cannot read ${filename} at ref ${ref} as a file.`);
    }
    return requireSHA(data.sha);
  } catch (error) {
    if (allowMissing && error?.status === 404) return null;
    throw error;
  }
}

async function previousBlob(github, repo, ref, filename) {
  return blob(github, repo, await fileSHA(github, repo, ref, filename));
}

function textReader({ github, context }, headSHA) {
  const files = new Map();
  return async (filename) => {
    if (!files.has(filename)) {
      files.set(filename, previousBlob(github, context.repo, headSHA, filename)
        .then((content) => new TextDecoder("utf-8", { fatal: true }).decode(content)));
    }
    return files.get(filename);
  };
}

async function compareFiles(github, repo, base, head) {
  if (!github.rest?.repos?.compareCommitsWithBasehead) return null;
  const { data } = await github.rest.repos.compareCommitsWithBasehead({
    ...repo, basehead: `${base}...${head}`, per_page: 1,
  });
  if (data.base_commit?.sha !== base || data.merge_base_commit?.sha !== base || !Array.isArray(data.files) ||
      new Set(data.files.map((file) => file.filename)).size !== data.files.length) {
    throw new Error(`Incomplete compare response for ${base}...${head}.`);
  }
  // GitHub caps compare file lists at 300 entries; fall back to commit pagination if reached.
  return data.files.length < 300 ? data.files : null;
}

async function commitFiles(github, repo, sha, allowMerge = false, tryCompare = true) {
  const files = [];
  let commit;
  for (let page = 1; page <= 30; page++) {
    const { data } = await github.rest.repos.getCommit({ ...repo, ref: sha, per_page: 100, page });
    if (data.sha !== sha || !Array.isArray(data.files)) {
      throw new Error(`Incomplete commit response for ${sha}.`);
    }
    commit ??= data;
    if (!Array.isArray(commit.parents) || commit.parents.length > (allowMerge ? 2 : 1)) {
      throw new Error(`Commit ${sha} is an unsupported merge or has incomplete parent metadata; manual review is required.`);
    }
    // Check a 2-parent merge via P2...M before paginating a potentially huge P1->M diff.
    if (tryCompare && page === 1 && commit.parents.length === 2) {
      const p1 = requireSHA(commit.parents[0].sha);
      const p2 = requireSHA(commit.parents[1].sha);
      const compared = await compareFiles(github, repo, p2, sha);
      if (compared !== null) return { files: compared, baseParent: p2, otherParent: p1 };
    }
    files.push(...data.files);
    if (data.files.length < 100) {
      if (new Set(files.map((file) => file.filename)).size !== files.length ||
          files.reduce((total, file) => total + requireCount(file.additions, "file additions"), 0) !== commit.stats?.additions ||
          files.reduce((total, file) => total + requireCount(file.deletions, "file deletions"), 0) !== commit.stats?.deletions) {
        throw new Error(`Incomplete or inconsistent file list for ${sha}.`);
      }
      return {
        files,
        baseParent: commit.parents.length >= 1 ? requireSHA(commit.parents[0].sha) : null,
        otherParent: commit.parents.length === 2 ? requireSHA(commit.parents[1].sha) : null,
      };
    }
  }
  throw new Error(`Commit ${sha} reached GitHub's 3000-file response limit.`);
}

async function commitDiff(github, repo, entry, sha) {
  if (Array.isArray(entry.parents) && entry.parents.length === 2) {
    const p1 = requireSHA(entry.parents[0].sha);
    const p2 = requireSHA(entry.parents[1].sha);
    const compared = await compareFiles(github, repo, p2, sha);
    if (compared !== null) return { files: compared, baseParent: p2, otherParent: p1 };
    return commitFiles(github, repo, sha, true, false);
  }
  return commitFiles(github, repo, sha, true, true);
}

async function checkProvenance({ github, context, core }, { prNumber, headSHA, protectedFileMarker, filePatterns }) {
  const result = {
    kind: "provenance",
    status: "unverifiable",
    needs_agent: false,
    pr_number: prNumber,
    head_sha: headSHA,
    base_sha: null,
    base_ref: null,
    findings: [],
    errors: [],
  };
  try {
    requireSHA(headSHA);
    if (!Number.isSafeInteger(prNumber) || prNumber <= 0) throw new Error("Invalid PR number.");
    if (typeof protectedFileMarker !== "string" || protectedFileMarker.trim().length === 0) {
      throw new Error("protectedFileMarker must be non-empty literal text.");
    }
    if (!Array.isArray(filePatterns) || filePatterns.length === 0 ||
        filePatterns.some((pattern) => typeof pattern !== "string" || pattern.trim().length === 0)) {
      throw new Error("filePatterns must contain at least one non-empty filename glob.");
    }
    const repo = context.repo;
    const { data: pr } = await github.rest.pulls.get({ ...repo, pull_number: prNumber });
    if (pr.state !== "open" || pr.head.sha !== headSHA) throw new Error("The PR head changed or the PR closed.");
    const baseSHA = requireSHA(pr.base.sha);
    if (typeof pr.base.ref !== "string" || pr.base.ref.length === 0) throw new Error("Missing PR base ref.");
    result.base_sha = baseSHA;
    result.base_ref = pr.base.ref;
    const commits = await github.paginate(github.rest.pulls.listCommits, { ...repo, pull_number: prNumber, per_page: 100 });
    if (commits.length === 0 || commits.length !== requireCount(pr.commits, "PR commit count") ||
        new Set(commits.map((commit) => commit.sha)).size !== commits.length || commits.at(-1).sha !== headSHA) {
      throw new Error("The PR commit list is incomplete or does not end at the validated head.");
    }
    for (const entry of commits) {
      const sha = requireSHA(entry.sha);
      // Use GitHub's linked login, not the user-controlled Git author display name.
      if (entry.author?.login === "azure-sdk") continue;
      const { files: changed, baseParent, otherParent } = await commitDiff(github, repo, entry, sha);
      const author = entry.author?.login || "unlinked author";
      core.info(`Filtering ${changed.length} files in non-automation commit ${sha}.`);
      for (const file of changed) {
        if (typeof file.filename !== "string" || file.filename.length === 0 ||
            !["added", "removed", "modified", "renamed", "copied", "changed"].includes(file.status) ||
            (["renamed", "copied"].includes(file.status) &&
              (typeof file.previous_filename !== "string" || file.previous_filename.length === 0))) {
          throw new Error(`Incomplete file metadata in ${sha}.`);
        }
        if (![file.filename, file.previous_filename].some((name) =>
          typeof name === "string" && filePatterns.some((pattern) =>
            matchesGlob(pattern.includes("/") ? name : basename(name), pattern)))) continue;
        if (!baseParent && file.status !== "added") throw new Error(`Missing parent for ${file.filename} in ${sha}.`);
        let otherSHA = null;
        let otherPrevSHA = null;
        if (otherParent) {
          otherSHA = await fileSHA(github, repo, otherParent, file.filename, true);
          if (file.status === "removed") {
            if (otherSHA === null) continue;
          } else if (otherSHA === file.sha) {
            if (file.status !== "renamed") continue;
            otherPrevSHA = await fileSHA(github, repo, otherParent, file.previous_filename, true);
            if (otherPrevSHA === null) continue;
          } else if (file.status === "renamed") {
            otherPrevSHA = await fileSHA(github, repo, otherParent, file.previous_filename, true);
          }
        }
        const before = file.status === "added" ? null :
          await previousBlob(github, repo, baseParent, file.previous_filename || file.filename);
        const after = file.status === "removed" ? null : await blob(github, repo, file.sha);
        const beforeOther = otherSHA ? await blob(github, repo, otherSHA) : null;
        const beforeOtherPrev = otherPrevSHA ? await blob(github, repo, otherPrevSHA) : null;
        const protectedFile = [before, after, beforeOther, beforeOtherPrev].some((content) => content?.includes(protectedFileMarker));
        if (protectedFile && (before === null || after === null || !before.equals(after) ||
            file.status === "renamed" || file.status === "copied")) {
          result.findings.push({ file: file.filename, sha, author });
        }
      }
    }
    const { data: current } = await github.rest.pulls.get({ ...repo, pull_number: prNumber });
    if (current.state !== "open" || current.head.sha !== headSHA ||
        current.base.sha !== result.base_sha || current.base.ref !== result.base_ref) {
      throw new Error("The PR head or base changed, or the PR closed during verification.");
    }
    result.status = result.findings.length === 0 ? "pass" : "manual-edits";
  } catch (error) {
    const message = error.message || String(error);
    core.error(`Generated-file provenance could not be verified: ${message}`);
    result.errors.push(message);
  }
  return result;
}

module.exports = { checkProvenance, requireSHA, requireCount, textReader };
