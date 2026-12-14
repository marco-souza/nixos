# Load test: rc vs prod

## Context
Compare the release candidate (`mycelium-rc`, SSR rollout) with production under realistic traffic, spikes and HPA scaling. Deliverables: a PR with the validation script, and a Claude artifact with the results. The repo has no load-test tooling today. Prod and rc share the same Helm base (HPA 16-60, CPU target 70%, 1/2 core), so the comparison is fair. Known model: page ≈ 0.48 core·s, redirect ≈ 0.002 core·s, prod pages ≈ 29/s avg, 50/s peak.

## Decisions (from user)
- Prod gets NO synthetic load. The prod side is read from its real traffic and metrics (Prometheus via Grafana).
- Load generator: k6, run from Marco's laptop, against rc only (`mycelium-rc.website.prod.corp.mongodb.com`, gateway `api-gateway-rc.website.prod.corp.mongodb.com`).
- URL mix: prod's real top URLs and page/redirect split, replayed on rc.
- PR base `develop`, label `do not merge` (create the label if missing). Title `[feature][WEBST-?] ...`. Ticket needed from Marco; no new Jira unless asked.

## Steps
1. **Capture prod baseline** (read-only, Grafana Prometheus, per `mycelium-live-observability-access`): top paths and status split from `istio_requests_total` (`destination_workload=mycelium-prod-web-app`), req/s, CPU cores, replicas, p50/p95/p99 and event-loop lag, over the last 7 days. Save as `urls.json` plus `prod-baseline.json`.
2. **Script**: `scripts/load-test/` with
   - `k6.js`: scenarios `steady` (prod avg, 29 pages/s), `ramp` (to 2x), `spike` (to 50 to 100 pages/s peak in 30 s, then back), `soak` (30 min at avg). Weighted URL list from `urls.json`. Checks on expected status. Output via `--summary-export`.
   - `collect.mjs`: during the run, poll rc Prometheus (kube-thanos or `kube-prometheus`) every 15 s for replicas, HPA desired/current, CPU cores, restarts, requests received (`istio_requests_total`), p95; write `results/rc-<run>.json`. It also reads the same series for prod over a matching time-of-day window.
   - `compare.mjs`: merges k6 summary (requests made), rc Istio counts (requests received), CPU and replicas, and prod baseline into one `report.json`. Flags: sent vs received gap, dropped or 5xx rate, CPU per request, time to scale, restarts.
   - `README.md` and `__tests__/*.test.mjs` for the pure parts (URL weighting, comparison maths), picked up by `npm run test:scripts`. Prettier-clean (`npm run lint`).
3. **Run** (needs Marco's `vine login`, ~10 min tokens, and VPN): `steady`, `ramp`, `spike`, then `soak`. Watch HPA with `kubectl get hpa -w` into a file. Stop immediately if the rc restarts or the error rate climbs past a set limit. Rc is shared with release validation, so announce nothing; Marco decides the time window.
4. **Artifact**: HTML report via the Artifact tool (load `artifact-design` and `dataviz` first). Sections: verdict, rc vs prod table (req/s, CPU cores, replicas, latency, errors), time series (requests made vs received, CPU, replicas), spike and HPA scaling timeline, caveats. Data inlined from `report.json`.
5. **PR**: push the branch from `develop`, open the PR with the `do not merge` label, link the artifact in the body.

## Open items for Marco
- Jira ticket key for the PR title.
- When rc may be loaded, and who needs a heads-up (his call, I send no messages).
- `vine login` for kubectl, and the browser logged into Grafana.

## Verification
- `npm run test:scripts` and `npm run lint` pass.
- Dry run: k6 at 1 req/s for 1 minute against rc; confirm the sent count matches Istio's received count and `collect.mjs` records HPA and CPU.
- Report numbers cross-checked against Grafana for one window.
