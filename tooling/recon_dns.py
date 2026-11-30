#!/usr/bin/env python3
"""Passive DNS / CT recon for a domain. Stdlib only (DNS-over-HTTPS via Cloudflare + crt.sh).
Usage: python -I recon_dns.py <domain> <outdir>
Writes: dns_records.json, crtsh.json, subdomains.txt, subdomain_resolution.json
"""
import json, sys, time, urllib.request, urllib.parse, os

if len(sys.argv) < 2:
    sys.exit("usage: recon_dns.py <domain> [outdir]")
DOMAIN = sys.argv[1]
OUT = sys.argv[2] if len(sys.argv) > 2 else "."
UA = {"User-Agent": os.environ.get("ARTEX_TARGET_USER_AGENT", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"), "Accept": "application/dns-json"}


def doh(name, rtype):
    url = "https://cloudflare-dns.com/dns-query?" + urllib.parse.urlencode({"name": name, "type": rtype, "do": "1"})
    try:
        with urllib.request.urlopen(urllib.request.Request(url, headers=UA), timeout=15) as r:
            j = json.load(r)
        return {"status": j.get("Status"), "ad": j.get("AD"), "answers": [a.get("data") for a in j.get("Answer", []) or []]}
    except Exception as e:
        return {"error": str(e)}


def main():
    os.makedirs(OUT, exist_ok=True)
    rec = {}
    for t in ["A", "AAAA", "NS", "MX", "TXT", "SOA", "CAA", "DNSKEY", "DS"]:
        rec[t] = doh(DOMAIN, t)
    for name in ["_dmarc", "_mta-sts", "_smtp._tls", "mta-sts", "autodiscover", "_sip._tls", "_autodiscover._tcp"]:
        rec[f"{name}.{DOMAIN}"] = {t: doh(f"{name}.{DOMAIN}", t) for t in ["TXT", "CNAME", "A", "SRV"]}
    # DKIM selectors cannot be listed, only guessed. Try the mail provider's own selectors (from MX)
    # plus common ones, and record which were checked: "no DKIM found" only means "none of these".
    mx = " ".join(rec["MX"].get("answers") or []).lower()
    provider_selectors = {
        "protonmail": ["protonmail", "protonmail2", "protonmail3"],
        "google": ["google"],
        "outlook.com": ["selector1", "selector2"],
        "messagingengine": ["fm1", "fm2", "fm3"],
        "zoho": ["zmail", "zoho"],
        "mailgun": ["mailo", "k1", "smtp", "mg"],
        "mimecast": ["mimecast20190104"],
        "one.com": ["rsa1", "rsa2"],
        "yandex": ["mail"],
    }
    selectors = [sel for key, sels in provider_selectors.items() if key in mx for sel in sels]
    selectors += ["default", "selector1", "selector2", "google", "k1", "k2", "mail", "dkim", "one", "rsa1",
                  "s1", "s2", "protonmail", "fm1", "smtp", "mx", "sig1", "everlytickey1", "mandrill"]
    selectors = list(dict.fromkeys(selectors))
    rec["dkim_selectors_checked"] = selectors
    for sel in selectors:
        r = doh(f"{sel}._domainkey.{DOMAIN}", "TXT")
        if r.get("answers"):
            rec[f"dkim:{sel}"] = r
    rec["dkim_found"] = [k[5:] for k in rec if k.startswith("dkim:")]
    # wildcard check
    rec["wildcard_probe"] = doh(f"nx-{int(time.time())}.{DOMAIN}", "A")
    json.dump(rec, open(os.path.join(OUT, "dns_records.json"), "w"), indent=2)

    # Certificate Transparency
    subs = set()
    try:
        req = urllib.request.Request(f"https://crt.sh/?q=%25.{DOMAIN}&output=json", headers={"User-Agent": UA["User-Agent"]})
        with urllib.request.urlopen(req, timeout=60) as r:
            ct = json.load(r)
        json.dump(ct, open(os.path.join(OUT, "crtsh.json"), "w"), indent=1)
        for c in ct:
            for n in c.get("name_value", "").split("\n"):
                n = n.strip().lower().lstrip("*.")
                if n.endswith(DOMAIN):
                    subs.add(n)
    except Exception as e:
        print("crt.sh error:", e)

    # small common wordlist brute (low rate)
    words = ["www", "mail", "webmail", "smtp", "imap", "pop", "ftp", "admin", "dev", "test", "staging", "api", "portal",
             "vpn", "remote", "shop", "blog", "cpanel", "intranet", "old", "beta", "cdn", "static", "m", "app", "login",
             "secure", "owa", "autodiscover", "mysql", "db", "backup", "git", "jira", "wiki", "crm", "kund", "medlem"]
    for w in words:
        subs.add(f"{w}.{DOMAIN}")
    subs.add(DOMAIN)

    res = {}
    for s in sorted(subs):
        a = doh(s, "A"); c = doh(s, "CNAME")
        if a.get("answers") or c.get("answers"):
            res[s] = {"A": a.get("answers"), "CNAME": c.get("answers")}
        time.sleep(0.1)
    json.dump(res, open(os.path.join(OUT, "subdomain_resolution.json"), "w"), indent=2)
    open(os.path.join(OUT, "subdomains.txt"), "w").write("\n".join(sorted(res)) + "\n")
    print(json.dumps({"records": rec, "resolved": res}, indent=1))


if __name__ == "__main__":
    main()
