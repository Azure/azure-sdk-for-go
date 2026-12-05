// Copyright (c) Microsoft Corporation.
// Licensed under the MIT License.

const { execFileSync } = require("node:child_process");

function authorization(core, pat) {
  if (pat != null && (typeof pat !== "string" || (pat.length > 0 && !pat.trim()))) {
    throw new Error("The Azure DevOps PAT must be non-empty text when configured.");
  }
  if (pat) {
    core.setSecret(pat);
    const header = `Basic ${Buffer.from(`:${pat}`).toString("base64")}`;
    core.setSecret(header);
    return header;
  }
  try {
    const token = execFileSync("az", ["account", "get-access-token", "--resource",
      "499b84ac-1321-427f-aa17-267ca6975798", "--query", "accessToken", "-o", "tsv"],
    { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], timeout: 30000 }).trim();
    if (!token) throw new Error("Empty access token.");
    core.setSecret(token);
    return `Bearer ${token}`;
  } catch (error) {
    core.warning(`Azure DevOps authentication unavailable (CLI status ${error.status ?? error.code ?? "unknown"}); use PR namespace comments and manually verify inaccessible release pipelines.`);
    return null;
  }
}

function devOpsReader(header, fetchImpl = fetch) {
  return async (project, route, query = {}, body) => {
    if (!header) throw new Error("Azure DevOps read authentication is unavailable.");
    const url = new URL(`https://dev.azure.com/azure-sdk/${project}/_apis/${route}`);
    url.search = new URLSearchParams({ "api-version": "7.1", ...query }).toString();
    const response = await fetchImpl(url, {
      method: body ? "POST" : "GET", redirect: "error", signal: AbortSignal.timeout(30000),
      headers: { Authorization: header, "Content-Type": "application/json" },
      ...(body ? { body: JSON.stringify(body) } : {}),
    });
    if (!response.ok) throw new Error(`Azure DevOps ${route} returned HTTP ${response.status}.`);
    let data;
    try {
      data = await response.json();
    } catch {
      throw new Error(`Azure DevOps ${route} did not return valid JSON.`);
    }
    return { data, continuation: response.headers.get("x-ms-continuationtoken") };
  };
}

function serviceToken(path) {
  const [mid, suffix] = path.split("/").slice(-2);
  const normalize = (value) => value.toLowerCase().replace(/^arm/, "").replace(/[^a-z0-9]/g, "");
  const left = normalize(mid);
  const right = normalize(suffix);
  return left === right ? left : left + right;
}

function releasePlanID(body) {
  const ids = new Set();
  for (const match of (body || "").matchAll(/https:\/\/[^\s<>()[\]"']+/g)) {
    const url = new URL(match[0]);
    if (!url.hostname.startsWith("azsdk-releaseplan-dashboard-") || !url.hostname.endsWith(".azurewebsites.net")) continue;
    const value = url.searchParams.get("releaseplan");
    if (!value || !/^[1-9]\d*$/.test(value) || !Number.isSafeInteger(Number(value))) {
      throw new Error("The Release Plan link has an invalid releaseplan value.");
    }
    ids.add(value);
  }
  if (ids.size > 1) throw new Error("Multiple Release Plan IDs need manual confirmation.");
  return [...ids][0];
}

async function namespaceEvidence(api, body, adoRead) {
  const notes = [];
  let issue = null;
  try {
    const id = releasePlanID(body);
    if (id) {
      const { data } = await adoRead("Release", "wit/wiql", {}, {
        query: `SELECT [System.Id] FROM WorkItems WHERE [System.WorkItemType] = 'Release Plan' AND [Custom.ReleasePlanID] = '${id}'`,
      });
      if (!Array.isArray(data.workItems) || data.workItems.length !== 1 ||
          !Number.isSafeInteger(data.workItems[0].id) || data.workItems[0].id <= 0) {
        throw new Error("No unique Release Plan matches Custom.ReleasePlanID.");
      }
      const { data: item } = await adoRead("Release", `wit/workitems/${data.workItems[0].id}`,
        { fields: "Custom.ReleasePlanID,Custom.NamespaceApprovalIssue" });
      if (String(item.fields?.["Custom.ReleasePlanID"]) !== id) throw new Error("The resolved Release Plan ID does not match.");
      const value = item.fields?.["Custom.NamespaceApprovalIssue"];
      if (value != null && typeof value !== "string") throw new Error("Invalid NamespaceApprovalIssue field.");
      if (typeof value === "string" && value.trim()) {
        return { status: "satisfied", source: "release-plan", issue: value, notes };
      }
    }
  } catch (error) {
    const message = error?.message || String(error);
    notes.push(message);
    api.core.warning(`Release Plan namespace signal unavailable: ${message}`);
  }
  const comments = await api.github.paginate(api.github.rest.issues.listComments, {
    ...api.context.repo, issue_number: api.prNumber, per_page: 100,
  });
  if (!Array.isArray(comments) || comments.some((comment) => typeof comment.body !== "string")) {
    throw new Error("Namespace-review comments are unavailable or invalid.");
  }
  if (!Number.isSafeInteger(api.commentCount) || comments.length !== api.commentCount ||
      new Set(comments.map((comment) => comment.id)).size !== comments.length) {
    throw new Error("The namespace-review comment list is incomplete or inconsistent.");
  }
  for (const comment of comments) {
    if (comment.body.includes("<!-- gh-aw-workflow-id: mgmt-review -->")) continue;
    const link = comment.body.match(/https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/(?:issues|pull)\/[1-9]\d*(?=$|[\s/#?)>\]".,])/);
    if (/namespace/i.test(comment.body) && link) {
      issue = link[0];
      break;
    }
  }
  return { status: issue ? "satisfied" : "missing", source: issue ? "pr-comment" : null, issue, notes };
}

async function releasePipeline(path, repo, adoRead) {
  const definitions = [];
  const tokens = new Set();
  let continuation;
  do {
    const response = await adoRead("internal", "build/definitions", {
      repositoryId: `${repo.owner}/${repo.repo}`, repositoryType: "GitHub",
      yamlFilename: `${path}/ci.yml`, includeAllProperties: "true", processType: "2",
      ...(continuation ? { continuationToken: continuation } : {}),
    });
    if (!Array.isArray(response.data.value) || response.data.count !== response.data.value.length) {
      throw new Error("Invalid release-pipeline definition response.");
    }
    definitions.push(...response.data.value);
    continuation = response.continuation;
    if (continuation && (tokens.has(continuation) || tokens.size >= 100)) {
      throw new Error("Incomplete release-pipeline definition pagination.");
    }
    tokens.add(continuation);
  } while (continuation);
  if (new Set(definitions.map((definition) => definition.id)).size !== definitions.length ||
      definitions.some((definition) => !Number.isSafeInteger(definition.id) || definition.id <= 0 ||
      definition.repository?.id !== `${repo.owner}/${repo.repo}` ||
      definition.repository?.type !== "GitHub" ||
      definition.process?.yamlFilename?.replace(/^\//, "") !== `${path}/ci.yml`)) {
    throw new Error("Release-pipeline definitions do not match the module and repository.");
  }
  return { status: definitions.length ? "satisfied" : "missing", definition_ids: definitions.map((item) => item.id) };
}

async function checkOnboarding(api, modules, body, readText, adoRead) {
  const newModules = modules.filter((module) => module.first_onboard);
  if (!newModules.length) return [];
  async function verify(name, action) {
    try {
      return await action();
    } catch (error) {
      const message = error?.message || String(error);
      api.core.error(`${name} could not be verified: ${message}`);
      return { status: "unverifiable", errors: [message] };
    }
  }
  const namespace = await verify("Namespace approval", () => namespaceEvidence(api, body, adoRead));
  const results = [];
  for (const { path } of newModules) {
    results.push({
      path, service_token: serviceToken(path), namespace,
      pipeline: await verify(`Release pipelines for ${path}`, () => releasePipeline(path, api.context.repo, adoRead)),
      readme: await verify(`README for ${path}`, async () => ({
        status: "semantic-review-required", text: (await readText(`${path}/README.md`)).split(/^##\s/m)[0],
      })),
    });
  }
  return results;
}

module.exports = { authorization, devOpsReader, checkOnboarding, namespaceEvidence, releasePipeline, serviceToken };
