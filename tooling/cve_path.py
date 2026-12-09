#!/usr/bin/env python3
"""Known-vulnerability path: product + version -> CVEs -> fix -> patch diff (fork addition).

Stdlib only. Runs in a run box or the runner, through the recording proxy (`eval "$(egress env)"`
first; urllib follows HTTPS_PROXY). Sources: OSV.dev (packages and many CVEs), the NVD API 2.0
(products by CPE), CISA's Known Exploited Vulnerabilities list, and the fix commits the
advisories link to (GitHub/GitLab commit or pull diffs). It only reads: it never runs anything it
downloads, and a diff is saved as text for the agent to read.

  cve_path lookup <product> <version> [--ecosystem npm|PyPI|Go|Maven|crates.io|Packagist|RubyGems|NuGet]
                  [--vendor <vendor>] [--out <dir>]
      CVEs that affect that version, worst first, with fixed versions, KEV status and patch links.
      Without --ecosystem the product is looked up as a CPE in NVD (nginx, apache http_server, ...).
  cve_path patch <CVE-or-GHSA-id> [--out <dir>]
      Every fix commit the advisories link to, saved as <out>/<id>/<n>-<repo>-<sha>.diff, plus
      advisory.json. Read the diff to see what changed and how to check for it harmlessly.

Output: JSON on stdout (and lookup.json / advisory.json in --out). Version matches are leads,
not findings: distributions backport fixes without changing the version (see the agent rules).
"""
import argparse, json, os, re, sys, time, urllib.error, urllib.parse, urllib.request

UA = os.environ.get("ARTEX_TARGET_USER_AGENT",
                    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36")
NVD = "https://services.nvd.nist.gov/rest/json"
OSV = "https://api.osv.dev/v1"
KEV = "https://www.cisa.gov/sites/default/files/feeds/known_exploited_vulnerabilities.json"
PATCH_RE = re.compile(r"^https://(github\.com/[\w.-]+/[\w.-]+/(?:commit/[0-9a-f]{7,40}|pull/\d+)"
                      r"|gitlab\.com/[\w./-]+/-/(?:commit/[0-9a-f]{7,40}|merge_requests/\d+))", re.I)
ID_RE = re.compile(r"^(CVE-\d{4}-\d{4,}|GHSA(-[23456789cfghjmpqrvwx]{4}){3})$", re.I)
_last_nvd = [0.0]


def get(url, data=None, timeout=40, raw=False):
    headers = {"User-Agent": UA, "Accept": "application/json" if not raw else "*/*"}
    if data is not None:
        data = json.dumps(data).encode()
        headers["Content-Type"] = "application/json"
    if url.startswith(NVD):  # NVD without a key: 5 requests per 30 seconds
        wait = 6.5 - (time.time() - _last_nvd[0])
        if wait > 0:
            time.sleep(wait)
        _last_nvd[0] = time.time()
    req = urllib.request.Request(url, data=data, headers=headers)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        body = r.read(20 << 20)
    return body.decode("utf-8", "replace") if raw else json.loads(body)


def kev_ids():
    try:
        return {v["cveID"]: v.get("dateAdded", "") for v in get(KEV).get("vulnerabilities", [])}
    except Exception as e:  # optional source
        print(f"cve_path: KEV list unavailable ({e})", file=sys.stderr)
        return {}


def patch_links(refs):
    out = []
    for u in refs:
        u = u.split("#")[0].rstrip("/")
        if PATCH_RE.match(u) and u not in out and "/github/advisory-database/" not in u:
            out.append(u)
    return out


def nvd_cvss(m):
    for key in ("cvssMetricV40", "cvssMetricV31", "cvssMetricV30", "cvssMetricV2"):
        for x in m.get(key, []) or []:
            d = x.get("cvssData", {})
            return d.get("baseScore"), (d.get("baseSeverity") or x.get("baseSeverity") or "").lower()
    return None, ""


def lookup_nvd(product, version, vendor):
    q = f"{vendor} {product} {version}" if vendor else f"{product} {version}"
    cpes = get(f"{NVD}/cpes/2.0?" + urllib.parse.urlencode({"keywordSearch": q, "resultsPerPage": 50}))
    names = []
    for p in cpes.get("products", []):
        name = p["cpe"]["cpeName"]
        parts = name.split(":")
        if len(parts) > 5 and parts[4].lower() == product.lower().replace(" ", "_") and parts[5] == version \
                and (not vendor or parts[3].lower() == vendor.lower()):
            names.append(name)
    names = list(dict.fromkeys(names))[:3]
    rows = {}
    for name in names:
        res = get(f"{NVD}/cves/2.0?cpeName={urllib.parse.quote(name, safe=':')}&isVulnerable")
        for v in res.get("vulnerabilities", []):
            c = v["cve"]
            score, sev = nvd_cvss(c.get("metrics", {}))
            desc = next((d["value"] for d in c.get("descriptions", []) if d.get("lang") == "en"), "")
            refs = [r["url"] for r in c.get("references", [])]
            rows[c["id"]] = {"id": c["id"], "score": score, "severity": sev, "published": c.get("published", "")[:10],
                             "summary": desc[:400], "patches": patch_links(refs), "refs": refs[:15], "source": "nvd"}
    return names, list(rows.values())


def lookup_osv(product, version, ecosystem):
    res = get(f"{OSV}/query", {"package": {"name": product, "ecosystem": ecosystem}, "version": version})
    rows = []
    for v in res.get("vulns", []):
        ids = [v["id"]] + v.get("aliases", [])
        cve = next((i for i in ids if i.startswith("CVE-")), v["id"])
        fixed = sorted({e["fixed"] for a in v.get("affected", []) for r in a.get("ranges", []) for e in r.get("events", []) if "fixed" in e})
        sev = (v.get("database_specific") or {}).get("severity", "")
        refs = [r["url"] for r in v.get("references", [])]
        rows.append({"id": cve, "ids": ids, "score": None, "severity": str(sev).lower(), "published": v.get("published", "")[:10],
                     "summary": (v.get("summary") or v.get("details", ""))[:400], "fixed": fixed,
                     "patches": patch_links(refs), "refs": refs[:15], "source": "osv"})
    return rows


SEV = {"critical": 0, "high": 1, "medium": 2, "moderate": 2, "low": 3}


def cmd_lookup(a):
    if a.ecosystem:
        cpes, rows = [], lookup_osv(a.product, a.version, a.ecosystem)
    else:
        cpes, rows = lookup_nvd(a.product, a.version, a.vendor)
    kev = kev_ids()
    for r in rows:
        r["kev"] = r["id"] in kev
    rows.sort(key=lambda r: (not r["kev"], SEV.get(r["severity"], 4), -(r["score"] or 0), r["id"]))
    out = {"product": a.product, "version": a.version, "ecosystem": a.ecosystem or "", "cpes": cpes, "count": len(rows),
           "note": "Version matches are leads, not findings. Check backports and configuration, then prove it.",
           "cves": rows}
    if not a.ecosystem and not cpes:
        out["note"] = "No exact CPE for this product and version in NVD. Try --vendor, the NVD product name, or --ecosystem."
    save(a.out, "lookup.json", out)
    print(json.dumps(out, indent=2))


def cmd_patch(a):
    vid = a.id.strip()
    if not ID_RE.match(vid):
        sys.exit("cve_path: give a CVE-YYYY-NNNN or GHSA id")
    refs, adv = [], {"id": vid}

    def from_osv(rec):
        """References plus the fixing commits OSV records in GIT ranges (repo + fixed commit)."""
        out = [r["url"] for r in rec.get("references", []) or []]
        for aff in rec.get("affected", []) or []:
            for rng in aff.get("ranges", []) or []:
                repo = (rng.get("repo") or "").rstrip("/").removesuffix(".git")
                if rng.get("type") == "GIT" and re.match(r"^https://(github|gitlab)\.com/", repo):
                    sep = "/commit/" if "github.com" in repo else "/-/commit/"
                    out += [repo + sep + e["fixed"] for e in rng.get("events", []) if re.match(r"^[0-9a-f]{7,40}$", e.get("fixed", ""))]
        return out

    try:
        o = get(f"{OSV}/vulns/{urllib.parse.quote(vid)}")
        aff = [{k: x.get(k) for k in ("package", "ranges")} for x in o.get("affected", []) or []]  # no version lists
        adv["osv"] = {"id": o.get("id"), "aliases": o.get("aliases"), "summary": o.get("summary"), "affected": aff}
        refs += from_osv(o)
        # The GitHub advisory alias usually links the fix commit when the CVE record does not.
        for alias in (o.get("aliases") or [])[:3]:
            if alias.startswith("GHSA-") and ID_RE.match(alias):
                try:
                    refs += from_osv(get(f"{OSV}/vulns/{alias}"))
                except Exception:
                    pass
    except Exception as e:
        adv["osv_error"] = str(e)
    if vid.upper().startswith("CVE-"):
        try:
            n = get(f"{NVD}/cves/2.0?cveId={urllib.parse.quote(vid)}")
            for v in n.get("vulnerabilities", []):
                refs += [r["url"] for r in v["cve"].get("references", [])]
                adv["nvd_summary"] = next((d["value"] for d in v["cve"].get("descriptions", []) if d.get("lang") == "en"), "")
        except Exception as e:
            adv["nvd_error"] = str(e)
    links = patch_links(refs)
    adv["patches"] = links
    d = os.path.join(a.out, vid) if a.out else ""
    saved = []
    for i, u in enumerate(links, 1):
        diff_url = u + ".diff"
        try:
            text = get(diff_url, raw=True)
        except Exception as e:
            saved.append({"url": u, "error": str(e)})
            continue
        m = re.search(r"(github\.com|gitlab\.com)/(.+?)/(?:-/)?(commit|pull|merge_requests)/(\w+)", u)
        name = f"{i}-{m.group(2).replace('/', '_')}-{m.group(4)[:12]}.diff" if m else f"{i}.diff"
        if d:
            os.makedirs(d, exist_ok=True)
            with open(os.path.join(d, name), "w") as f:
                f.write(text)
        files = re.findall(r"^diff --git a/(\S+)", text, re.M)
        saved.append({"url": u, "file": os.path.join(d, name) if d else "", "files_changed": files[:40],
                      "lines": text.count("\n")})
    adv["diffs"] = saved
    if not links:
        adv["note"] = "No commit links in the advisories. Look at the vendor's release notes or changelog for the fixed version."
    save(d or a.out, "advisory.json", adv)
    print(json.dumps(adv, indent=2))


def save(d, name, obj):
    if d:
        os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, name), "w") as f:
            json.dump(obj, f, indent=2)


def main():
    p = argparse.ArgumentParser(prog="cve_path", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)
    l = sub.add_parser("lookup")
    l.add_argument("product")
    l.add_argument("version")
    l.add_argument("--ecosystem", default="")
    l.add_argument("--vendor", default="")
    l.add_argument("--out", default="")
    l.set_defaults(fn=cmd_lookup)
    t = sub.add_parser("patch")
    t.add_argument("id")
    t.add_argument("--out", default="")
    t.set_defaults(fn=cmd_patch)
    a = p.parse_args()
    try:
        a.fn(a)
    except urllib.error.HTTPError as e:
        if e.code == 403 and e.headers.get("X-Artex-Blocked"):
            sys.exit(f"cve_path: the recording proxy refused {e.url} ({e.headers.get('X-Artex-Blocked')}); "
                     "the source must be in the scope allow list (ask the user)")
        sys.exit(f"cve_path: {e.url}: HTTP {e.code}")
    except urllib.error.URLError as e:
        if "Tunnel connection failed: 403" in str(e.reason):
            sys.exit("cve_path: the recording proxy refused the lookup source (not in scope). api.osv.dev, "
                     "services.nvd.nist.gov, www.cisa.gov, github.com, patch-diff.githubusercontent.com and "
                     "gitlab.com must be in the scope allow list (the user adds them)")
        sys.exit(f"cve_path: {e.reason}")


if __name__ == "__main__":
    main()
