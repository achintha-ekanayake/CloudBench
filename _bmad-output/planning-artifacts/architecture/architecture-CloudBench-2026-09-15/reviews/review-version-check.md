# Review: Version / Reality-Check Lens — ARCHITECTURE-SPINE.md

**Reviewed:** `_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md`
**Lens:** Verify every committed decision was web-researched or reality-checked rather than asserted from training data — current versions, technology still exists/fits, greenfield starter defaults.
**Review date:** 2026-09-15
**Method:** Independent verification via Go module proxy (`proxy.golang.org`), GitHub Releases API, and web search — not trusting the spine's own figures.

## Overall Verdict

Unusually good for this lens: every pinned version in the Stack table checks out as real and current as of today when independently verified against authoritative sources (Go proxy / GitHub releases), including one dependency (Helm v4.3.0) that was published only 6 days before the spine's date. The one genuine factual miss is in prose, not the table: AD-10's Helm v3 end-of-life dates are stale relative to a timeline extension that predates this spine. Two lower-severity gaps: one Stack entry is deliberately left unpinned in a way that undercuts the reproducibility the rest of the table implies, and the document carries no citations (`sources: []`) for any of these researched facts, so a reader can't distinguish "verified" from "asserted."

## Findings

### MEDIUM — AD-10's Helm v3 EOL justification is stale
AD-10 states Helm v3 is "maintenance-only (bug fixes ended 2026-07, security fixes end 2026-11)." Independent check of Helm's own EOL announcement shows this is out of date: a final limited Helm 3 feature release shipped 2026-09-09 (Kubernetes client-library compat only), and security fixes were **extended to 2026-02-10 (2027)**, not 2026-11. The extension announcement predates this spine's 2026-09-15 date, so the correct figures were available to check. This doesn't change the decision (v4 is still the right call, and is if anything *more* justified — v3 is further along the road to actually stopping updates on the feature side), but the specific dates cited as evidence are wrong and would mislead anyone using this AD to plan a v3 migration deadline.
- Source: https://helm.sh/blog/helm-v3-end-of-life/ ; https://github.com/helm/helm-www/blob/main/blog/2026-06-02-helm3-eol.md
- Fix: update AD-10's parenthetical to "final feature release 2026-09-09 (k8s client-lib compat only); security fixes through 2026-02-10."

### LOW — `nats.go` pinned as "latest tag at build time" undercuts the table's own reproducibility
Every other Stack entry names or pins a specific version; `github.com/nats-io/nats.go` is deliberately left floating ("latest tag at build time"). That's not "out of date" by definition (it can't be), but it's the one dependency in this table that wasn't reality-checked because it was designed to dodge the check — go.sum will lock a snapshot at first build, but nothing re-verifies it stays current, and it's inconsistent with every other row being version-pinned. For the record, the actual latest as of today is `v1.53.1` (published 2026-08-11, per `proxy.golang.org`). Consider pinning it like everything else, or explicitly noting the rationale for the one exception.

### LOW — No citations for any of the researched facts (`sources: []`)
The frontmatter's `sources` field is empty even though the Stack table and AD-10 make several time-sensitive factual claims (exact patch versions, an EOL date). Nothing in the document distinguishes which figures were checked against a live source versus recalled from training data — which is exactly the ambiguity this review lens exists to catch. Recommend citing at least the Helm EOL page and the module-proxy/registry lookups used to pin the Stack table.

### INFO — Stack table versions independently reverified as accurate and current (confirmed, not just trusted)
Checked directly against `proxy.golang.org` and GitHub Releases API (not the spine's own text):
- **Go 1.27.1** — real; Go 1.27 shipped 2026-08-19, patch 1.27.1 on 2026-09-01. Current.
- **Kubernetes 1.37.x** — real; 1.37.0 shipped 2026-08-26. Current (matches client-go).
- **k8s.io/client-go v0.37.x** — confirmed latest is v0.37.0, published 2026-08-26. Current.
- **helm.sh/helm/v4 (pkg/action) v4.3.0** — confirmed via proxy: latest is v4.3.0, published **2026-09-09**, six days before the spine's date. Helm 4 is GA (not beta/RC) — "Helm 4 Released" blog post and stable release history confirm this. Genuinely current and a real, actively maintained project.
- **prometheus/client_golang v1.24.1** — confirmed via proxy: v1.24.1 published 2026-07-24 (bugfix over v1.24.0's 2026-07-20). Exact match, current.
- **github.com/redis/go-redis/v9 v9.22.0** — confirmed via proxy: v9.22.0 published 2026-08-03, is the latest non-beta tag (v9.23.0-beta.1 exists but isn't stable). Exact match, current. (Note: a naive WebFetch of the GitHub releases HTML page returned garbled/incorrect 2024 dates for these same tags — the module-proxy JSON API was used as the authoritative source instead, which is why this required a second, more careful pass.)
- **github.com/jackc/pgx/v5 "latest v5, requires Go 1.25+"** — confirmed via proxy: latest is v5.11.0, published 2026-09-07 (8 days before spine date), and its release notes confirm minimum Go version 1.25. Claim is accurate and current.
- **PostgreSQL 18.6** — confirmed real, released 2026-08-13 (security + bug-fix release). Current.
- **Redis 8.10-compatible** — confirmed real: GitHub releases show `8.10.0` (2026-07-29) and `8.10.1` (2026-08-17) tags exist. (A less careful web search claimed "current stable is 8.8.0," which is stale/wrong — direct GitHub API confirms 8.10.x is out and current. Worth noting how easy it would have been to under-verify this one.)
- **NATS server 2.14.6** — confirmed exact match via GitHub API: `v2.14.6` published 2026-08-27. (RC builds for 2.14.7 and a 2.15.0 preview exist as of 2026-09-14, but 2.14.6 is a legitimate, current stable pick, not stale.)

### INFO — Named approaches still fit, independently checked
- **tc/netem for fault injection (AD-5, AD-14)**: confirmed still the standard mechanism underlying mature 2026-era chaos-engineering tooling (e.g., Chaos Mesh's network-chaos feature configures tc/netem under the hood). The commonly cited limitation (requires root/privileged access) is one AD-5 already designs around via a privileged ephemeral debug container. Good fit, not a legacy/deprecated approach.
- **kind (kubernetes-sigs/kind)**: actively maintained — latest release v0.33.0 published 2026-08-26, repo not archived, recent activity.
- **k3d (k3d-io/k3d)**: actively maintained — repo not archived, last push 2026-09-14 (yesterday relative to spine date); latest release v5.9.0 (2026-06-02) is a bit older but the project is clearly alive. Reasonable greenfield-target choice for AD-11; no version pin is given for either tool in the spine, which is appropriate since they're local dev/CI tooling rather than a shipped dependency.

## Summary Table

| Item | Spine claim | Verified value | Status |
| --- | --- | --- | --- |
| Go | 1.27.1 | 1.27.1 (2026-09-01) | Match, current |
| Kubernetes | 1.37.x | 1.37.0 (2026-08-26) | Match, current |
| client-go | v0.37.x | v0.37.0 (2026-08-26) | Match, current |
| Helm v4 pkg/action | v4.3.0 | v4.3.0 (2026-09-09) | Match, current, GA |
| prometheus/client_golang | v1.24.1 | v1.24.1 (2026-07-24) | Match, current |
| redis/go-redis/v9 | v9.22.0 | v9.22.0 (2026-08-03) | Match, current |
| jackc/pgx/v5 | "latest, Go 1.25+" | v5.11.0 (2026-09-07), Go 1.25+ | Match, current |
| PostgreSQL | 18.6 | 18.6 (2026-08-13) | Match, current |
| Redis | 8.10-compatible | 8.10.0/8.10.1 exist (Jul–Aug 2026) | Match, current |
| NATS server | 2.14.6 | v2.14.6 (2026-08-27) | Match, current |
| nats.go | "latest at build" | v1.53.1 (2026-08-11) is latest today | Unpinned — flagged |
| Helm v3 EOL dates (AD-10 prose) | bug fixes end 2026-07, security end 2026-11 | last feature 2026-09-09; security through 2027-02-10 | **Stale — flagged** |
| tc/netem | fault mechanism | still standard, used by Chaos Mesh et al. in 2026 | Confirmed fit |
| kind / k3d | target env | both actively maintained, not archived | Confirmed fit |
