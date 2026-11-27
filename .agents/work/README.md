# Work tracking

All work is tracked in files in this directory, committed to the repository.

- The board is not a file. `mise run board` (`scripts/board`) reads the issue headers and prints the issues grouped by status (in progress, ready, blocked, done, dropped), with agent, dependencies and `touches`. It writes nothing, so it never goes stale. Add `--all` to list done and dropped issues.
- `issues/NNNN-slug.md`: one file per issue. The assigned agent updates its status, log and result. Copy `issues/TEMPLATE.md` to start one.
- `../scratch/` (`.agents/scratch/`): ignored by the VCS, one subdirectory per issue (`.agents/scratch/0002/`). Holds logs, large outputs and the lock files (`merge.lock` while dev moves, `gate.lock` while a gate runs).
- `research/`: notes and measurements that back an issue, one subdirectory per issue.
- `../PROPOSALS.md` and `../PROPOSALS-INDEX.md`: proposals from sub-agents for decisions or architecture changes. Sub-agents append; the coordinator answers and records accepted ones in `../DECISIONS.md`.

## Terms

| term | Git | Jujutsu |
| --- | --- | --- |
| main (developer only) | branch `main` | bookmark `main` |
| dev (coordinator only) | branch `dev` | bookmark `dev` |
| issue line | branch `issue/NNNN-slug` | bookmark `issue/NNNN-slug` |
| workspace | `git worktree add .workspaces/<agent> -b issue/NNNN-slug dev` | `jj workspace add .workspaces/<agent> -r dev`, then `jj bookmark create issue/NNNN-slug` |
| finish a change | `git commit` | `jj describe` (final message), then `jj new`; describe the next change as `wip` at once |
| rebase onto dev | `git rebase dev` | `jj rebase -d dev` |
| fast-forward dev (coordinator only) | `git merge --ff-only issue/NNNN-slug` (on `dev`) | `jj bookmark set dev -r issue/NNNN-slug` |
| move main (developer only) | `git merge --ff-only dev` (on `main`) | `jj bookmark set main -r dev` |
| delete merged line | `git branch -d issue/NNNN-slug` | `jj bookmark delete issue/NNNN-slug` |
| remove workspace | `git worktree remove .workspaces/<agent>` | `jj workspace forget <agent>`, then delete the directory |

Use the column of the VCS the repository uses. A colocated Jujutsu repository supports both. Never `git stash` or push as a sub-agent (see `AGENTS.md`).

## Issue file format

See `issues/TEMPLATE.md`. The header fields are:

- `status`: `open`, `in-progress`, `blocked`, `done` or `dropped` (no longer needed; the `## Result` says why).
- `agent`: sub-agent name, or `-`.
- `branch`: `issue/NNNN-slug`.
- `depends-on`: issue numbers that must merge first.
- `touches`: paths or areas the issue may change.
- `docs`: documentation pages the issue may affect, or `-`.

## Lifecycle

1. The coordinator writes the issue (`status: open`) with its dependencies.
2. The coordinator creates the bookmark/branch `issue/NNNN-slug` from `dev` and assigns an agent. Each agent has one permanent workspace, `.workspaces/<agent>`, which the coordinator switches to the issue's line, so its build caches are reused across issues. `.workspaces/gate` belongs to the merge procedure: never work in it, never remove it.
3. The agent works, commits on the line and merges (below).
4. The coordinator reviews the line, brings it into `dev` (fast-forward), checks `mise run board` and deletes the merged line. The developer moves `main` from `dev` when they decide to.

## Parallel work

Issues run in parallel only when their `touches:` areas are disjoint and neither depends on unmerged work of the other. When in doubt, run them one after another.

## Merging

Agents do not merge. Their part ends when the line is rebased onto `dev` and passes the gate. The coordinator then fast-forwards `dev` to it. Only the developer moves `main`.

1. Check that the primary checkout has no uncommitted changes. If it has, stop: the coordinator edits there only under the lock.
2. Rebase the issue line onto `dev`.
3. Run the gate (the command is in `TESTING.md`) on the rebased commit in the gate workspace `.workspaces/gate`, under `.agents/scratch/gate.lock`.
4. Take `.agents/scratch/merge.lock` only to fast-forward `dev` to the gated commit.
5. If `dev` moved while the gate ran, go back to step 2. Cache the gate's legs by their inputs when the project allows, so a second run is cheap.
6. Conflicts in sources: resolve by hand, finish the rebase, start the merge again. Coordinator-owned files (listed in `AGENTS.md`) change only on `dev`, so issue lines do not conflict on them. Files that only grow (`.agents/PROPOSALS.md`, `.agents/PROPOSALS-INDEX.md`, ratchet lists) should merge by keeping both sides; set a merge driver or `.gitattributes` rule for them when conflicts repeat. Regenerate generated files after every rebase, before you build or test.
