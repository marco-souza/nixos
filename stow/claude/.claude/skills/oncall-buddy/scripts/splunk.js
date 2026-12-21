// On-call buddy: Splunk checks. Evaluate this whole file once in the buddy's Splunk tab; it defines window.__oncall.
// Per tick: __oncall.start("<END_ISO>", {<incident id>: "<verify SPL>", ...}), sleep 15 s, then __oncall.read()
// until it stops answering "running". Reading goes by sid with fetch: timers are throttled in background tabs.
(() => {
  // "<app>: <message start>" that is never an incident on its own. Add to this list, with the reason, when a tick
  // flags noise.
  const NOISE = [
    "mycelium-prod: useAppLocale is being called in a non-browser environment.", // constant background
    "mycelium-prod: usePersonalize must be used within a PersonalizeProvider", // constant background
    "mycelium-prod: Undefined error", // constant background
    "mycelium-prod: Markdown page with no content found", // crawlers asking for .md variants; 404 by design (WEBST-5638)
    "mycelium-prod: Sitemap: entry canonicalizes to a different page", // sitemap skips non-canonical entries by design; volume follows sitemap rebuilds; dead canonicals tracked in WEBSITE-22166
  ];
  const APPS = ["mycelium-prod", "careers", "blog", "mongodbcom"];
  const MIN = 60e3;
  const DAY = 1440 * MIN;
  const BASE_DAYS = [7, 14, 21]; // one narrow job each: a job with OR'd time ranges scans the whole span
  const base = "/en-US/splunkd/__raw/services/search/jobs";
  const headers = () => {
    const tok = (document.cookie.match(/splunkweb_csrf_token_\d+=([^;]+)/) || [])[1];
    if (!tok) throw new Error("NO CSRF COOKIE");
    return { "X-Splunk-Form-Key": tok, "X-Requested-With": "XMLHttpRequest" };
  };
  const sec = (ms) => String(Math.floor(ms / 1e3));
  const submit = async (spl, s, e) => {
    const body = new URLSearchParams({
      search: spl.trim().startsWith("|") ? spl : "search " + spl,
      earliest_time: sec(s),
      latest_time: sec(e),
      output_mode: "json",
    });
    const j = await fetch(base, {
      method: "POST",
      headers: { ...headers(), "Content-Type": "application/x-www-form-urlencoded" },
      body,
    }).then((r) => r.json());
    if (!j.sid) throw new Error(JSON.stringify(j).slice(0, 200));
    return j.sid;
  };
  const job = async (sid) => {
    const c = (await fetch(`${base}/${sid}?output_mode=json`, { headers: headers() }).then((r) => r.json())).entry[0]
      .content;
    if (c.isFailed) return { state: "FAILED", err: JSON.stringify(c.messages).slice(0, 200) };
    if (!c.isDone) return { state: c.dispatchState };
    const res = await fetch(`${base}/${sid}/results?output_mode=json&count=300`, { headers: headers() }).then((r) =>
      r.json(),
    );
    return { state: "DONE", rows: res.results || [] };
  };

  // Istio inbound status and flags for all four apps.
  const ISTIO = String.raw`index=website-prod sourcetype="kube:container:istio-proxy" "inbound|" (${APPS.map((a) => `pod::${a}*`).join(" OR ")}) | rex field=_raw "^\[(?<ts>[^\]]+)\] \"(?<method>\S+) (?<path>\S+) (?<proto>[^\"]+)\" (?<code>\d+) (?<flags>\S+) " | eval app=replace(pod,"-web-app-.*","") | stats count by app code flags`;
  // Warn/error messages by app. mycelium logs pino JSON (level 40/50, msg). careers, blog and mongodbcom log text:
  // error-looking lines, minus request, access-log and stack-frame lines, with ids and numbers masked so one kind of
  // error is one row.
  const ERRORS = String.raw`index=website-prod sourcetype="kube:container:mycelium-prod" | spath level | spath msg | where level>=40 | eval app="mycelium-prod" | stats count by app msg | append [search index=website-prod sourcetype IN ("kube:container:careers","kube:container:blog","kube:container:mongodbcom") NOT "REQUEST BEGIN" NOT "REQUEST END" (error OR warn OR warning OR exception OR fatal OR ECONNRESET OR ECONNREFUSED OR ETIMEDOUT OR timeout OR unhandled) | where NOT match(_raw,"^\s+at ") AND NOT match(_raw,"^\S+ - - \[") | eval app=replace(sourcetype,"kube:container:",""), msg=substr(replace(replace(replace(_raw,"^\[[^\]]*\]\s*",""),"[0-9a-fA-F]{12,}","<id>"),"\d+","#"),1,100) | stats count by app msg] | sort -count | head 300`;

  window.__oncall = {
    v: 5,
    sids: null,
    async start(endIso, verifies = {}) {
      const e = Math.floor(Date.parse(endIso) / MIN) * MIN;
      const s = e - 15 * MIN;
      const sids = { istio: await submit(ISTIO, s, e), errors: await submit(ERRORS, s, e) };
      for (const d of BASE_DAYS) sids["base" + d] = await submit(ERRORS, s - d * DAY, e - d * DAY);
      for (const [id, spl] of Object.entries(verifies)) sids["verify:" + id] = await submit(spl, s, e);
      this.sids = sids;
      return "started " + Object.keys(sids).join(",");
    },
    async read() {
      if (!this.sids) return "not started";
      const got = {};
      for (const [k, sid] of Object.entries(this.sids)) got[k] = await job(sid);
      const pending = Object.entries(got).filter(([, j]) => j.state !== "DONE" && j.state !== "FAILED");
      if (pending.length) return "running " + pending.map(([k, j]) => `${k}=${j.state}`).join(",");

      const out = {};
      const failed = Object.entries(got).filter(([, j]) => j.state === "FAILED");
      if (failed.length) out.failed = failed.map(([k, j]) => `${k}: ${j.err}`);

      if (got.istio.rows) {
        out.istio = {};
        for (const r of got.istio.rows) {
          const t = (out.istio[r.app] ||= { total: 0, s5xx: 0, dc: 0, uc_uf: 0 });
          const n = +r.count;
          t.total += n;
          if (/^5/.test(r.code)) t.s5xx += n;
          if (r.flags === "DC") t.dc += n;
          if (/U[CF]|URX/.test(r.flags)) t.uc_uf += n;
        }
      }
      if (got.errors.rows && BASE_DAYS.every((d) => got["base" + d].rows)) {
        const key = (r) => `${r.app}: ${r.msg || ""}`;
        const counts = BASE_DAYS.map((d) => Object.fromEntries(got["base" + d].rows.map((r) => [key(r), +r.count])));
        const median = (k) => counts.map((c) => c[k] || 0).sort((x, y) => x - y)[1];
        out.flagged = []; // new or >= 5x the 3-week median, with at least 50 lines
        out.top = []; // the rest above 20 lines, for context
        for (const r of got.errors.rows) {
          const k = key(r);
          if (NOISE.some((x) => k.startsWith(x))) continue;
          const n = +r.count;
          const b = median(k);
          const line = `${k.slice(0, 110)} ${n} (base ${b})`;
          if (n >= 50 && (b === 0 || n >= 5 * b)) out.flagged.push(line);
          else if (n >= 20) out.top.push(line);
        }
      }
      out.verify = {};
      for (const [k, j] of Object.entries(got))
        if (k.startsWith("verify:")) out.verify[k.slice(7)] = j.rows ? (j.rows[0]?.bad ?? "no bad field") : j.err;
      this.sids = null;
      return JSON.stringify(out);
    },
  };
  return "installed v5";
})();
