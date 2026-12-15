# Azure SDK for Go Copilot Skills

Copilot skills for developing and reviewing changes in `Azure/azure-sdk-for-go`.

## Available Skills

| Skill | Description |
| --- | --- |
| `code-review` | Reviews PRs against Azure SDK for Go design and implementation guidelines, including generated-code suppression and Go acronym naming checks. |
| `upgrade-emitter-version` | Upgrades the Go emitter and TypeSpec package versions in `eng/emitter-package.json`. |

## Linting and Running Evals

Skill evaluations use [`@microsoft/vally-cli`](https://microsoft.github.io/vally/) (pinned in `eng/common/scripts/eval/package-lock.json`).

### Local Lint and Eval

```bash
# Install pinned Vally CLI
npm --prefix eng/common/scripts/eval ci

# Lint all skills and eval definitions
./eng/common/scripts/eval/node_modules/.bin/vally lint .

# Run model-backed evals locally (requires Copilot/GitHub auth)
cd .github/skills
../../eng/common/scripts/eval/node_modules/.bin/vally eval -e code-review/evals/eval.yaml
```

### CI and Azure DevOps Pipelines

- **PR lint check:** `.github/workflows/skill-eval.yml` (`Skill Compliance Check (Vally lint)`) runs `vally lint .` automatically on PRs and pushes to `main` touching `.github/skills/**`.
- **Model-backed evals:** `eng/pipelines/skill-eval.yml` runs in Azure DevOps under `azure-sdk/internal` as `azure-sdk-for-go - eval-skills` (`https://dev.azure.com/azure-sdk/internal/_build?definitionId=8510`). It triggers automatically on pushes to `main` and can be run manually against an upstream PR branch before merging.
