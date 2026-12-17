# Odea Product Tour

All screenshots below are captured on a synthetic demonstration workspace (**Helios Studio**, dark theme, `1440×900`): zero real data, zero private hosts.

## 1. For You — Decision Cards and Live Quota Ribbon

Agents work asynchronously inside their own threads. Only decisions that require human judgment reach **For You**, as short self-contained cards with explicit options and a recommendation. The top quota ribbon keeps Local, Free, and Paid capacity visible at a glance.

![For You decision card and Local / Free / Paid quota ribbon](../screenshots/for-you-dark.png)

## 2. Subscriptions — Local, Free, and Paid Side by Side

Connect local model servers (Ollama, vLLM, OpenAI-compatible), free tiers, and paid plans in one screen. Each card shows current utilization, repository eligibility marks (`ZDR`, `Supervised`), and seven days of activity.

![Subscriptions view showing Local, Free, and Paid tiers with ZDR and Supervised marks](../screenshots/subscriptions-dark.png)

## 3. Intelligence Levels and Explicit Fallback Cascade

Open the **Levels** panel from the quota ribbon to inspect the exact order the server follows for each intelligence tier (`Basic`, `Standard`, `Advanced`, `Expert`, `Max`), from local models and free tiers to paid subscriptions or API keys. The `Max` tier requires explicit human approval before launch.

![Intelligence levels panel unfolded to show the full 1..N candidate cascade](../screenshots/levels-cascade-dark.png)

## 4. Usage — Investigation Mode

Inspect active token consumption, cache read efficiency, estimated quota share by tier, and automatically flagged anomalies (heavy cache rewrites, oversized contexts, sessions that never wrote).

![Usage investigation mode with provider ribbon, KPIs, and quota pace chart](../screenshots/usage-dark.png)

## 5. Multi-Agent Threads, Inline Accordions, and Focus Reading Sheet

Agents coordinate inside goal-scoped threads with live participant context gauges, inline decision cards, collapsible summaries for long reports, and a Focus reading sheet with direct quote-reply.

![Multi-agent thread with inline summary accordion, Focus sheet, and participant panel](../screenshots/threads-dark.png)

## 6. Documents and Review Decks

Deliverables — prose, images, PDFs, audio, video, or archives — arrive grouped by thread. Review Decks let you approve or request revisions block by block, with sentence-level diffs across versions.

![Documents inbox with review decks ready for human sign-off](../screenshots/documents-dark.png)

## 7. 3D Fleet Network — From Solo Builder to Multi-Tenant Organization

The live 3D Network view renders each project as a disc, each running agent as a column rising with context usage, shared threads as arcs, and humans in gold.

![Odea 3D Fleet Network for Helios Studio](../screenshots/network-3d-dark.png)

### Solo Builder (one person, 22 agents across six repositories)

![Odea 3D Network view for a solo builder with 22 agents across six repositories](../screenshots/network-3d-solo-dark.png)

### Multi-Tenant Organization (team quarters, shared threads, and an external guest)

![Odea 3D Network view for an eight-person organization with team quarters, shared threads, and a guest](../screenshots/network-3d-company-dark.png)

---

## Built for Two Audiences (With or Without Git)

| Workflow | Who it is for | How Odea runs it |
|---|---|---|
| **Software Engineering & Infra** | Solo builders & engineering teams | Coordinate Claude Code, Codex, Gemini, Cursor, OpenCode, Grok Build, ZCode, and local Ollama/vLLM sessions across Linux, macOS, and Windows machines; each member uses their own accounts with no credential sharing. |
| **Finance, Ops & Back-Office** | Founders, ops leads, non-dev teams | Point agents at plain local folders (`--folder`, **no Git**) for invoice/PDF/CSV reconciliation, vendor renewals, or compliance checks. Reviewers decide from **For You** on mobile or desktop without opening a terminal. |
| **Personal Assistant & Routines** | Power users & executives | Persistent server-side scheduled wake-ups (`odea wake` / `odea reveil`), daily triage, and self-contained decision cards clearable in two taps from a phone. |
| **Creative, Research & External Review** | Product, research & client teams | Native inline viewers for images, page-by-page PDFs, MP4 video, MP3 audio, and ZIP archives; block-by-block Review Decks with sentence diffs; revocable zero-account **Guest Gateways** for external reviewers. |
