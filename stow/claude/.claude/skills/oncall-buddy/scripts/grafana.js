// On-call buddy: Grafana checks. Evaluate this whole file once in the buddy's Grafana tab; it defines window.__oncall.
// Per tick: __oncall.start("<END_ISO>") then __oncall.read() until it stops answering "running".
(() => {
  const H = { "X-Grafana-Org-Id": "8" };
  const DS = "ef3893ljvu1vka"; // kube-thanos
  const MIN = 60e3;
  const APPS = ["mycelium-prod", "careers", "blog", "mongodbcom"];
  const LITE = ["req_s", "err5xx_s", "p95_ms", "restarts_5m"]; // the only metrics read for the other apps

  const Q = (app) => {
    const c = ',cluster="prod"';
    const wl = `destination_workload="${app}-web-app",reporter="destination"${c}`;
    const pods = `namespace="website",pod=~"${app}-web-app-.*",container="${app}"${c}`;
    const req = (f = "") => `sum(rate(istio_requests_total{${wl}${f}}[5m]))`;
    return {
      req_s: req(),
      err5xx_s: req(',response_code=~"5.."'),
      dropped_dc_s: req(',response_flags="DC"'),
      p95_ms: `histogram_quantile(0.95,sum by (le)(rate(istio_request_duration_milliseconds_bucket{${wl}}[5m])))`,
      cpu_cores: `sum(rate(container_cpu_usage_seconds_total{${pods}}[5m]))`,
      mem_mib_max: `max(container_memory_working_set_bytes{${pods}})/1048576`,
      replicas: `max(kube_horizontalpodautoscaler_status_current_replicas{horizontalpodautoscaler="${app}-web-app"${c}})`,
      restarts_5m: `sum(increase(kube_pod_container_status_restarts_total{${pods}}[5m]))`,
    };
  };

  // Every fetch gives up after 20 s, so one stuck query can't leave read() at "running" forever.
  const get = (url, opt = {}) => fetch(url, { headers: H, signal: AbortSignal.timeout(20e3), ...opt });
  const promRange = async (expr, s, e, step) => {
    const qs = new URLSearchParams({ query: expr, start: s / 1e3, end: e / 1e3, step });
    const j = await get(`/api/datasources/proxy/uid/${DS}/api/v1/query_range?${qs}`).then((r) => r.json());
    if (j.status !== "success") throw new Error(j.error || "query failed");
    return j.data.result[0]?.values || [];
  };
  const range = async (expr, s, e) => (await promRange(expr, s, e, 60)).map(([, v]) => +v).filter(Number.isFinite);
  const avg = (a) => (a.length ? a.reduce((x, y) => x + y, 0) / a.length : null);
  const max = (a) => (a.length ? Math.max(...a) : null);
  const median = (a) => {
    const b = a.filter((x) => x !== null).sort((x, y) => x - y);
    return b.length ? b[Math.floor(b.length / 2)] : null;
  };
  const r2 = (x) => (x === null ? null : Math.round(x * 100) / 100);

  // One metric: window avg and max, and the median of the max over the same 15 minutes 7, 14 and 21 days earlier.
  const metric = async (expr, s, e) => {
    const [w, ...b] = await Promise.all([0, 7, 14, 21].map((d) => range(expr, s - d * 1440 * MIN, e - d * 1440 * MIN)));
    const base = median(b.map(max));
    return { avg: r2(avg(w)), max: r2(max(w)), base: r2(base), x: base ? r2(max(w) / base) : null };
  };

  const health = async (app, s, e) => {
    const all = Q(app);
    const names = app === "mycelium-prod" ? Object.keys(all) : LITE;
    const out = {};
    await Promise.all(
      names.map(async (k) => {
        try {
          out[k] = await metric(all[k], s, e);
        } catch (err) {
          out[k] = { err: String(err.message).slice(0, 80) };
        }
      }),
    );
    return out;
  };

  // The skill's incident and watch rules, applied here so the tick reads a verdict.
  const judge = (app, m) => {
    const flags = [];
    const pct = m.req_s?.avg ? (100 * (m.err5xx_s?.avg || 0)) / m.req_s.avg : 0;
    if (app === "mycelium-prod") {
      if (pct > 2) flags.push(`incident: 5xx ${pct.toFixed(1)}%`);
      if (m.p95_ms?.max > 3000 && m.p95_ms?.x > 3) flags.push(`incident: p95 ${m.p95_ms.max} ms (${m.p95_ms.x}×)`);
      if (m.restarts_5m?.max > 0) flags.push(`incident: restarts ${m.restarts_5m.max}`);
      if (m.replicas?.max >= 60) flags.push("incident: replicas at HPA max 60");
      if (m.dropped_dc_s?.max > 1 && m.dropped_dc_s?.x > 3) flags.push(`incident: DC ${m.dropped_dc_s.max}/s`);
    } else {
      const limit = app === "mongodbcom" ? 3 : 2; // mongodbcom carries 1-2% 500s as background
      if (pct > limit) flags.push(`incident: 5xx ${pct.toFixed(1)}%`);
      if (m.p95_ms?.max > 3000 && m.p95_ms?.x > 3) flags.push(`watch: p95 ${m.p95_ms.max} ms (${m.p95_ms.x}×)`);
      if (app !== "blog" && m.restarts_5m?.max > 0) flags.push(`watch: restarts ${m.restarts_5m.max}`); // blog OOMs are noise
    }
    for (const [k, v] of Object.entries(m)) if (v.err) flags.push(`error: ${k} ${v.err}`);
    return { pct5xx: r2(pct), flags };
  };

  // Website alert state changes in [s, e], oldest first. Rows with (Error|NoData, KeepLast) are the ~2-hourly
  // kube-prometheus timeouts, not incidents. Times are HH:MM for a tick and MM-DD HH:MM for a longer gap.
  const transitionsIn = async (s, e, long = false) => {
    const an = await get(`/api/annotations?type=alert&from=${s}&to=${e + MIN}&limit=5000`).then((r) => r.json());
    return [
      ...new Set(
        (Array.isArray(an) ? an : [])
          .filter((x) => /^Website:/.test(x.text || "") && !/\((Error|NoData), KeepLast\)/.test(x.text))
          .sort((x, y) => x.time - y.time)
          .map((x) => {
            const wl = (x.text.match(/(destination_workload|container|deployment)=([^,}]+)/) || [])[2] || "";
            const t = new Date(x.time).toISOString().slice(long ? 5 : 11, 16).replace("T", " ");
            return `${t} ${x.text.split("{")[0].trim()} ${wl} ${x.prevState}>${x.newState}`;
          }),
      ),
    ];
  };

  // What happened while the buddy wasn't running: alert transitions plus each app's worst point, no baseline.
  const GAP_METRICS = ["p95_ms", "restarts_5m", "replicas"];
  const gapScan = async (s, e) => {
    const step = Math.max(60, Math.ceil((e - s) / 1000 / 600 / 60) * 60); // ≤ 600 points; 24 h gives 180 s, under the 5m rate window
    const top = async (expr) => {
      const pts = (await promRange(expr, s, e, step)).map(([t, v]) => [t, +v]).filter(([, v]) => Number.isFinite(v));
      if (!pts.length) return null;
      const [t, v] = pts.reduce((a, b) => (b[1] > a[1] ? b : a));
      return { max: r2(v), at: new Date(t * 1e3).toISOString().slice(5, 16).replace("T", " ") };
    };
    const apps = Object.fromEntries(APPS.map((a) => [a, {}]));
    const jobs = APPS.flatMap((app) => {
      const q = Q(app);
      const ks = app === "mycelium-prod" ? GAP_METRICS : GAP_METRICS.filter((k) => k !== "replicas");
      return [...ks.map((k) => [app, k, q[k]]), [app, "pct5xx", `100*(${q.err5xx_s})/(${q.req_s})`]];
    });
    const [transitions] = await Promise.all([
      transitionsIn(s, e, true).catch((err) => [`error: ${String(err.message).slice(0, 80)}`]),
      ...jobs.map(async ([app, k, expr]) => {
        try {
          apps[app][k] = await top(expr);
        } catch (err) {
          apps[app][k] = { err: String(err.message).slice(0, 80) };
        }
      }),
    ]);
    return { window: [new Date(s).toISOString(), new Date(e).toISOString()], step, transitions, apps };
  };

  window.__oncall = {
    v: 5,
    last: null,
    // Catch-up for the time since the last tick (capped at 24 h by the caller). Read it with read(), like start().
    gap(fromIso, toIso) {
      const s = Math.floor(Date.parse(fromIso) / MIN) * MIN;
      const e = Math.floor(Date.parse(toIso) / MIN) * MIN;
      this.last = "running";
      (async () => {
        try {
          await get("/api/user/auth-tokens/rotate", { method: "POST" });
          this.last = await gapScan(s, e);
        } catch (err) {
          this.last = { error: String(err) };
        }
      })();
      return "started";
    },
    start(endIso) {
      const e = Math.floor(Date.parse(endIso) / MIN) * MIN;
      const s = e - 15 * MIN;
      this.last = "running";
      (async () => {
        try {
          const rotate = await get("/api/user/auth-tokens/rotate", { method: "POST" }).then((r) => r.status);
          const am = await get("/api/alertmanager/grafana/api/v2/alerts?active=true&silenced=false&inhibited=false").then(
            (r) => r.json(),
          );
          const firing = (Array.isArray(am) ? am : []).map((x) =>
            [
              x.startsAt?.slice(0, 16),
              x.labels.alertname,
              x.labels.destination_workload || x.labels.container || x.labels.deployment || "",
              (x.annotations?.description || "").slice(0, 110),
            ].join(" | "),
          );
          const transitions = await transitionsIn(s, e);
          const apps = {};
          for (const app of APPS) {
            const m = await health(app, s, e);
            apps[app] = { ...judge(app, m), m };
          }
          this.last = {
            window: [new Date(s).toISOString().slice(11, 16), new Date(e).toISOString().slice(11, 16)],
            rotate,
            firing: Array.isArray(am) ? firing : `alertmanager: ${JSON.stringify(am).slice(0, 120)}`,
            transitions,
            apps,
          };
        } catch (err) {
          this.last = { error: String(err) };
        }
      })();
      return "started";
    },
    read() {
      return this.last === "running" ? "running" : JSON.stringify(this.last);
    },
  };
  return "installed v5";
})();
