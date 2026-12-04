# Repository guidance

Go MCP server and HTTP gateway for Olist ERP API v3 (`github.com/Su3h7aM/olist-mcp`).

- Commands: `scripts/generate` (templ/CSS), `scripts/lint`, `scripts/test`, `scripts/gate` (`mise run gate`). Run only what your change can break while iterating, then `scripts/gate` before finishing. Never weaken the gate.
- Dashboard changes (`internal/web`): read `.agents/skills/dashboard-ui/SKILL.md` before editing and `.agents/skills/dashboard-ui-review/SKILL.md` before reporting done.

## Engineering principles

- Always build code cleanly, modularly, and with clear separation of concerns. If a feature does not fit naturally, stop and propose a refactor instead of bolting it on.
- Do not duplicate definitions or logic. When the same constant, type, validation, or block of logic appears in more than one place, extract a shared helper and reuse it.
- Design for readability, scalability, and orthogonality. Prefer plain, direct code over clever abstractions; comments explain why, not what.
- Every feature comes with unit tests next to the code. Never log or commit credentials, Olist tokens, encryption keys, or personal data, and never call real Olist endpoints from tests.
- Run commands that can hang with `timeout`. Never run interactive commands or editors.

## Communication & VCS

- Use ASD-STE100 Simplified Technical English for all written text. Be concise. Mark any unconfirmed claim and state where you looked.
- Ask the developer only when blocked or before destructive actions.
- Use non-interactive Jujutsu (`jj`) exclusively; never run raw `git` commands. Supply `-m` to `jj describe`/`jj commit`/`jj new`. Keep one reviewable step per change and absorb fix-ups into the change they fix. Never move `dev` or `main`, and never push unless explicitly asked.
