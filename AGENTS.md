# AGENTS.md

This file provides instructions and guidelines for AI coding assistants (including Gemini 3.8+, Claude Code, Codex, and Antigravity) working with the code and architecture artifacts in this repository.

## Repository Overview & Stack

- **Helm Charts**: Located under `charts/`:
  - `charts/hermetiq`: Main Hermetiq platform chart (web UI, API proxies, BEP publisher/subscribers, JetStream, DB migrations).
  - `charts/buildbarn`: Buildbarn remote cache, remote execution, Buildbarn Browser, and storage.
  - `charts/bb-worker-operator`: Kubernetes operator managing `RbeWorker` custom resources and KEDA autoscalers.
- **Custom Values & Overrides**: Located in `custom-values/` for various infrastructure targets (GKE, on-prem, AWS).
- **Validation**:
  - Run `helm lint charts/hermetiq`
  - Run `helm lint charts/buildbarn`
  - Run `helm lint charts/bb-worker-operator`


## Install skills

Agent skills for installing these charts live in `.claude/skills/`, next to
the docs they follow. Claude Code loads them automatically in this
repository; other agents should read the `SKILL.md` and its
`references/known-gotchas.md` before guiding an install:

| Skill | Use for |
|---|---|
| `.claude/skills/on-prem-gke-install/` | Installing or testing the charts on GKE, including unreleased PR branches |
| `.claude/skills/on-prem-eks-install/` | Installing the charts on Amazon EKS |

A change to the install docs, starter values or chart defaults updates the
skills in the same pull request.

---

## Architecture diagrams

The three diagrams in the README are hand-written SVG in `docs/diagrams/`,
rendered to PNGs of the same name in the repository root:

| Source | Shows |
|---|---|
| `docs/diagrams/hermetiq-gke-deployment.svg` | Clients, Gateway routes, Hermetiq workloads and the services installed alongside them |
| `docs/diagrams/hermetiq-nats-db-ingest.svg` | BEP ingest through JetStream partitions into PostgreSQL, and partition upkeep |
| `docs/diagrams/hermetiq-buildbarn-diagram.svg` | One remote action through Buildbarn and the RbeWorker pools |

Keep the PNG file names. `charts/buildbarn/README.md` and published chart
READMEs link to the PNG on `main` by URL.

To change a diagram, edit the SVG and run `scripts/render_diagrams.sh`. It
renders each SVG at 2x with headless Chrome. Commit the SVG and the PNG together.

Rules for every diagram:

- Every name, port, count and schedule must come from the charts or their
  READMEs. Check it there before you draw it; don't copy it from an older
  diagram. Where a value is configurable, show the default and say so.
- Number the arrows that make up the main path (1), (2), (3) in the order they
  happen. Put one numbered sentence per marker in the step list at the bottom
  of the diagram. One marker per step, and every marker has a step.
- Under each box title, say in plain words what the component does for the
  reader's build, as someone new to the system would put it. No ports,
  Kubernetes object kinds, stream names or acronyms such as BFF or CAL in
  boxes; put a port or setting only where the diagram is about it.
- Every label needs to explain itself. If a shape (a pill, a dashed box) means
  something, say what in the diagram.
- Write steps as plain sentences: who does what to what, with the real
  component name. No adjectives, no marketing words, no "seamlessly" or
  "robust". A step should still make sense to someone who has not seen the
  diagram.
- Use only real component names as box titles. White boxes, light zone
  backgrounds, one font family. No 3D, glass, glows or gradients.
- Icons go only beside the titles of clients and outside services. Use flat
  brand marks from Simple Icons (CC0) in their brand color, or a plain glyph
  drawn in the SVG. No decorative icons inside the cluster.
- Keep the shared legend: blue for client requests, purple for build events or
  worker traffic, dashed gray for side paths such as tokens, reads, scaling and
  metrics.
- Text is at least 12px at 1x. No text overlaps a line or another label.
  Look at the rendered PNG at full size before you commit.
- Never regenerate a diagram with an image model. It garbles text and ports.

---

## Branches

`main` holds only released versions, so its charts, README commands and docs
always match what is published. Everything else goes to `develop`:

- Branch from `develop` and open the PR against it, for example with
  `gh pr create --base develop`. GitHub suggests `main`, the default branch.
  Dependabot opens its security PRs against `main`; change their base to
  `develop`. Squash-merge these PRs.
- To release, first bump the versions in a PR to `develop` (see "Chart releases"
  below). Then open a PR from `develop` to `main`, and merge it with a merge
  commit, not a squash, so that both branches keep the same history.
- For a fix that can't wait for `develop`, branch from `main` and open the PR
  against it. After it is released, merge `main` back into `develop` in a PR,
  also with a merge commit.

---

## Chart releases

The version bump PR updates the chart versions and README pins together, and
cuts each chart's `artifacthub.io/changes` annotation down to what is new since
the last release. Once `develop` is merged into `main`, tag that commit on
`main` to publish the matching OCI packages (`scripts/release-charts.sh`).
Maintenance PRs leave both version sets unchanged and describe their
user-visible change in the chart's `artifacthub.io/changes` annotation.
