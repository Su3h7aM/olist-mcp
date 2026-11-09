# Coordinator checklist

Notes for the coordinator (the main agent).

## Branches
- `main` belongs to the developer. The coordinator never moves it.
- `dev` belongs to the coordinator. Move it only by fast-forward to a gated issue line. Never move `dev` into a workspace other than the default one.
- Make edits to `dev` **inside** the merge lock, not before taking it. Editing first and then waiting for the lock leaves the primary checkout dirty while an agent's merge holds the lock, and its fast-forward fails after a full gate.
- Commit coordination files (issues, docs) right away, so `dev` is never left dirty.

## Assigning an issue
1. Every issue gets a `docs:` line (pages it may affect, or `-`) and **a decision ID range for the agent** (so two agents never use the same decision ID).
2. Write the issue file and commit under the merge lock.
3. Switch the agent's permanent workspace to the new line. Check that the workspace is clean first, and that the old line is merged. Do this **in its own tool call** and wait for it to finish.
4. Configure the sub-agent with the **absolute** path of its workspace. Never in the same parallel batch as step 3: the configure call races the workspace switch.
5. Only then send the assignment, **in a separate tool call**: the agent reacts immediately and could create the branch itself.

## When an agent reports done
- **Never remove `.workspaces/gate`.**
- Before removing a workspace: the agent must be idle, the workspace clean and the line merged. Delete the line with the safe command (`git branch -d`, not `-D`; for jj, `jj bookmark delete`). Recover with the commit hash if needed.
- Check the history of `dev`, remove the workspace, and commit. Check `mise run board` for what is ready next.
- Relay follow-ups that belong to other agents' areas.

## Health checks (when an agent has been quiet for a while)
- Check each agent's status. An agent that is idle but has not reported may have lost its final message: read its last answer.
- List processes that run for more than ~15 minutes (test runners, servers, build tools). Probably a hang: kill it and tell the agent.
- Look at the agent's commits since `dev` and its uncommitted changes. An agent with no commits for a long time needs a nudge ("commit often").

## Parallelism
- Parallel only when `touches:` are disjoint or the overlap is small, additive and announced to both agents.
- List the shared hot files of the project here, with how to treat each (regenerate, coordinate, append-only).

## Pushing
- Nobody pushes from this workflow without the developer's explicit request. The coordinator never moves `main`. Sub-agents never push.

## Docs
- After a merge, check that the pages named in the issue's `docs:` field still read true. Turn larger documentation updates into issues of their own.
- Keep `ARCH.md`, `TESTING.md` and `.agents/DECISIONS.md` coherent. After each merge, check that every new decision has a line in `.agents/DECISIONS-INDEX.md` under the right category, and merge categories that overlap.
