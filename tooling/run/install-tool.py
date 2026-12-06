#!/usr/bin/env python3
"""install-tool: install a pentest tool into a run box, from its official source, and log it.

Fork addition (tooling/run). Runs as root inside one run box only; started from the host with
`tooling/run/run.sh install <run> <manager> <name> --reason "<why>"`. Everything it installs lives
in the run box's own filesystem and is deleted with the box.

  install-tool.py <manager> <name> --reason "<why>" [--version V] [--confirm-name]

Managers and sources (downloads go through the artex recording proxy, so they show in Traffic):
  apk     Alpine packages (signed), e.g.   apk whatweb
  pip     PyPI, wheels only (no build code runs at install), e.g.   pip arjun
  npm     npm registry, install scripts off, e.g.   npm retire
  go      go install from the Go module proxy, e.g.   go github.com/projectdiscovery/katana/cmd/katana
  github  the latest (or --version) release of owner/repo on GitHub, checksum-verified when the
          project publishes checksums, e.g.   github projectdiscovery/httpx

Refused: URLs, local files, names with odd characters, tunnels and anonymizers that would carry
traffic around the recording proxy, container tools, and names that look like a well-known tool
but are not it (pass --confirm-name only after checking the project yourself).
Every attempt, refused or not, is written to /var/log/artex-run/installs.jsonl.
"""
import argparse, difflib, hashlib, io, json, os, platform, re, shutil, ssl, subprocess, sys
import tarfile, tempfile, time, urllib.request, zipfile

LOG = "/var/log/artex-run/installs.jsonl"
# Local cache of everything downloaded (a Docker volume shared by all run boxes, writable by root
# only): later runs reuse it, and when a source is unreachable or gone the cached copy is used.
CACHE = "/var/cache/artex-tools"
TOOLS = "/opt/tools"
BIN = TOOLS + "/bin"
HOME = "/home/runner"
UA = os.environ.get("ARTEX_TARGET_USER_AGENT") or "Mozilla/5.0"

# Would carry traffic around the recording proxy, open a way in, or reach the container runtime.
DENY = {
    "tor", "torsocks", "proxychains", "proxychains-ng", "ngrok", "cloudflared", "frp", "frpc",
    "chisel", "ligolo-ng", "ligolo", "bore", "openssh-server", "dropbear", "openvpn",
    "wireguard-tools", "tailscale", "zerotier-one", "docker", "docker-cli", "podman", "nerdctl",
    "sudo", "doas", "su-exec", "tsocks", "redsocks", "sshuttle",
}
# Well-known tools: a name close to one of these but not equal is refused (typosquat guard).
KNOWN_GITHUB = {
    "httpx": "projectdiscovery/httpx", "katana": "projectdiscovery/katana",
    "naabu": "projectdiscovery/naabu", "dnsx": "projectdiscovery/dnsx",
    "subfinder": "projectdiscovery/subfinder", "nuclei": "projectdiscovery/nuclei",
    "tlsx": "projectdiscovery/tlsx", "uncover": "projectdiscovery/uncover",
    "asnmap": "projectdiscovery/asnmap", "alterx": "projectdiscovery/alterx",
    "shuffledns": "projectdiscovery/shuffledns", "mapcidr": "projectdiscovery/mapcidr",
    "cdncheck": "projectdiscovery/cdncheck", "interactsh": "projectdiscovery/interactsh",
    "ffuf": "ffuf/ffuf", "gau": "lc/gau", "gospider": "jaeles-project/gospider",
    "hakrawler": "hakluke/hakrawler", "amass": "owasp-amass/amass",
    "feroxbuster": "epi052/feroxbuster", "gobuster": "OJ/gobuster", "dalfox": "hahwul/dalfox",
    "trufflehog": "trufflesecurity/trufflehog", "gitleaks": "gitleaks/gitleaks",
    "puredns": "d3mondev/puredns", "massdns": "blechschmidt/massdns", "x8": "Sh1Yo/x8",
    "kiterunner": "assetnote/kiterunner", "jwt_tool": "ticarpi/jwt_tool",
    "testssl.sh": "testssl/testssl.sh", "waybackurls": "tomnomnom/waybackurls",
    "anew": "tomnomnom/anew", "qsreplace": "tomnomnom/qsreplace", "unfurl": "tomnomnom/unfurl",
    "assetfinder": "tomnomnom/assetfinder", "httprobe": "tomnomnom/httprobe",
    "subjack": "haccer/subjack", "subzy": "PentestPad/subzy", "crlfuzz": "dwisiswant0/crlfuzz",
    "ghauri": "r0oth3x49/ghauri", "trivy": "aquasecurity/trivy", "grype": "anchore/grype",
}
KNOWN_NAMES = set(KNOWN_GITHUB) | {
    "sqlmap", "arjun", "wafw00f", "whatweb", "nikto", "wpscan", "dirsearch", "sslyze",
    "paramspider", "commix", "xsstrike", "nmap", "masscan", "hydra", "retire", "wappalyzer",
    "semgrep", "bandit", "dnsrecon", "fierce", "theharvester", "sublist3r", "dnstwist",
    "impacket", "certipy-ad", "netexec", "kerbrute", "responder", "wfuzz", "dirb",
}
NAME_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._+-]{0,79}$")
NPM_RE = re.compile(r"^(@[a-z0-9][a-z0-9._-]{0,60}/)?[a-z0-9][a-z0-9._-]{0,80}$")
GH_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$")
GO_RE = re.compile(r"^[a-z0-9][a-z0-9.-]*\.[a-z]{2,}(/[A-Za-z0-9_.~-]+)+$")
VER_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._+-]{0,40}$")


def env():
    """Proxy and CA settings of the run box (written by runner-init into egress.env)."""
    e = dict(os.environ)
    try:
        line = open(HOME + "/egress.env").read().strip()
        for kv in line.removeprefix("export ").split():
            k, _, v = kv.partition("=")
            if k:
                e[k] = v
    except OSError:
        sys.exit("install-tool: the run box is not ready (no egress.env); wait and retry")
    ca = HOME + "/ca-bundle.pem"
    e.update(SSL_CERT_FILE=ca, REQUESTS_CA_BUNDLE=ca, CURL_CA_BUNDLE=ca, PIP_CERT=ca,
             NODE_EXTRA_CA_CERTS=ca, npm_config_cafile=ca, GIT_SSL_CAINFO=ca,
             npm_config_proxy=e.get("HTTPS_PROXY", ""), npm_config_https_proxy=e.get("HTTPS_PROXY", ""),
             PIP_DISABLE_PIP_VERSION_CHECK="1", PIP_NO_INPUT="1", HOME="/root")
    # apk reads the system bundle: give it the recording proxy's CA too (this box only).
    sysca = "/etc/ssl/certs/ca-certificates.crt"
    if os.path.exists(ca) and not os.path.exists(sysca + ".orig"):
        shutil.copy(sysca, sysca + ".orig")
        shutil.copy(ca, sysca)
    return e


def log(rec):
    rec.setdefault("time", time.strftime("%Y-%m-%dT%H:%M:%S%z"))
    rec.setdefault("run", os.environ.get("ARTEX_RUN_ID", ""))
    os.makedirs(os.path.dirname(LOG), exist_ok=True)
    with open(LOG, "a") as f:
        f.write(json.dumps(rec) + "\n")
    os.chmod(LOG, 0o644)


def refuse(rec, why):
    rec.update(result="refused", detail=why)
    log(rec)
    sys.exit("install-tool: refused: " + why)


def run(cmd, e):
    p = subprocess.run(cmd, env=e, capture_output=True, text=True, timeout=900)
    out = (p.stdout + p.stderr).strip()
    if p.returncode != 0:
        raise RuntimeError(" ".join(cmd[:3]) + " failed: " + out[-1500:])
    return out


def fetch(url, e, accept=None):
    proxy = e.get("HTTPS_PROXY")
    ctx = ssl.create_default_context(cafile=e["SSL_CERT_FILE"])
    handlers = [urllib.request.HTTPSHandler(context=ctx)]
    if proxy:
        handlers.append(urllib.request.ProxyHandler({"http": proxy, "https": proxy}))
    req = urllib.request.Request(url, headers={"User-Agent": UA, **({"Accept": accept} if accept else {})})
    with urllib.request.build_opener(*handlers).open(req, timeout=120) as r:
        return r.read()


def cache_dir(*parts):
    d = os.path.join(CACHE, *parts)
    os.makedirs(d, exist_ok=True)
    for x in [CACHE] + [os.path.join(CACHE, *parts[:i + 1]) for i in range(len(parts))]:
        os.chmod(x, 0o755)
    return d


def offline_note(ex):
    return "from the local cache (source unreachable: %s)" % str(ex).splitlines()[-1][-200:]


def lookalike(name, known):
    if name in known:
        return None
    close = difflib.get_close_matches(name.lower(), [k.lower() for k in known], n=1, cutoff=0.8)
    return close[0] if close else None


def link_new(before, src_dir):
    """Expose new executables from src_dir in /opt/tools/bin (not python/pip/activate)."""
    added = []
    for f in sorted(os.listdir(src_dir)):
        if f in before or re.match(r"^(python|pip|activate|Activate|easy_install)", f):
            continue
        dst = os.path.join(BIN, f)
        if not os.path.exists(dst):
            os.symlink(os.path.join(src_dir, f), dst)
        added.append(f)
    return added


def do_apk(name, ver, e):
    # apk keeps every package it downloads in /etc/apk/cache -> the shared cache volume.
    if not os.path.islink("/etc/apk/cache"):
        shutil.rmtree("/etc/apk/cache", ignore_errors=True)
        os.symlink(cache_dir("apk"), "/etc/apk/cache")
    spec = name + ("=" + ver if ver else "")
    source = "Alpine package repository (signed; kept in the local cache)"
    try:
        run(["apk", "add", spec], e)
    except RuntimeError as ex:
        run(["apk", "add", "--no-network", spec], e)
        source = "Alpine package (signed) " + offline_note(ex)
    out = run(["apk", "list", "--installed", name], e).split()
    return {"version": out[0] if out else "?", "source": source}


def do_pip(name, ver, e):
    venv = TOOLS + "/venv"
    if not os.path.exists(venv + "/bin/pip"):
        run([sys.executable, "-m", "venv", "--system-site-packages", venv], e)
    before = set(os.listdir(venv + "/bin"))
    spec = name + ("==" + ver if ver else "")
    wheels = cache_dir("pip")
    source = "PyPI (wheels only; kept in the local cache)"
    try:
        # Download into the cache first, then install from the cache only.
        run([venv + "/bin/pip", "download", "--only-binary=:all:", "--no-cache-dir", "-d", wheels, spec], e)
        run([venv + "/bin/pip", "install", "--no-index", "--no-cache-dir", "--find-links", wheels, spec], e)
    except RuntimeError as ex:
        if "No matching distribution" not in str(ex) and "from versions: none" not in str(ex):
            try:  # source unreachable: what the cache has
                run([venv + "/bin/pip", "install", "--no-index", "--no-cache-dir", "--find-links", wheels, spec], e)
            except RuntimeError:
                raise ex
            source = "PyPI wheels " + offline_note(ex)
            show = run([venv + "/bin/pip", "show", name], e)
            v = re.search(r"^Version: (.+)$", show, re.M)
            return {"version": v.group(1) if v else "?", "source": source, "files": link_new(before, venv + "/bin")}
        # Source-only package: build its wheels as an unprivileged throwaway user (nobody), so
        # its build code never runs as root; then root installs only the built wheels, offline.
        wdir = tempfile.mkdtemp(prefix="whl-", dir="/tmp")
        os.chown(wdir, 65534, 65534)
        ca = os.path.join(wdir, "ca.pem")
        shutil.copy(e["SSL_CERT_FILE"], ca)
        os.chmod(ca, 0o644)
        be = dict(e, HOME=wdir, SSL_CERT_FILE=ca, REQUESTS_CA_BUNDLE=ca, PIP_CERT=ca,
                  TMPDIR=wdir, PIP_CACHE_DIR=wdir + "/cache")

        def drop():
            os.setgroups([])
            os.setgid(65534)
            os.setuid(65534)
        p = subprocess.run([venv + "/bin/pip", "wheel", "--no-cache-dir", "-w", wdir + "/wheels", spec],
                           env=be, capture_output=True, text=True, timeout=900, preexec_fn=drop)
        if p.returncode != 0:
            raise RuntimeError("pip wheel (unprivileged build) failed: " + (p.stdout + p.stderr)[-1500:])
        run([venv + "/bin/pip", "install", "--no-index", "--no-cache-dir", "--find-links", wdir + "/wheels", spec], e)
        for w in os.listdir(wdir + "/wheels"):  # keep the built wheels for later runs
            shutil.copy(os.path.join(wdir, "wheels", w), os.path.join(wheels, w))
            os.chmod(os.path.join(wheels, w), 0o644)
        shutil.rmtree(wdir, ignore_errors=True)
        source = "PyPI (source package, built as an unprivileged user, installed as wheels)"
    show = run([venv + "/bin/pip", "show", name], e)
    v = re.search(r"^Version: (.+)$", show, re.M)
    return {"version": v.group(1) if v else "?", "source": source,
            "files": link_new(before, venv + "/bin")}


def do_npm(name, ver, e):
    before = set(os.listdir(BIN))
    e = dict(e, npm_config_cache=cache_dir("npm"))
    cmd = ["npm", "install", "-g", "--prefix", TOOLS, "--ignore-scripts", "--no-audit", "--no-fund",
           name + ("@" + ver if ver else "")]
    source = "npm registry (install scripts off; kept in the local cache)"
    try:
        run(cmd, e)
    except RuntimeError as ex:
        run(cmd + ["--offline"], e)
        source = "npm package " + offline_note(ex)
    out = run(["npm", "ls", "-g", "--prefix", TOOLS, "--depth=0", "--json"], e)
    v = json.loads(out).get("dependencies", {}).get(name, {}).get("version", "?")
    return {"version": v, "source": source,
            "files": sorted(set(os.listdir(BIN)) - before)}


def do_go(mod, ver, e):
    extra = None
    if not shutil.which("go"):
        run(["apk", "add", "--no-cache", "go"], e)
        extra = "go toolchain from the Alpine repository"
    e = dict(e, GOBIN=BIN, GOPATH=TOOLS + "/go", GOCACHE="/tmp/go-cache", GOTOOLCHAIN="local",
             CGO_ENABLED="0", GOFLAGS="-trimpath", GOMODCACHE=cache_dir("go-mod"))
    before = set(os.listdir(BIN))
    source = "Go module proxy (proxy.golang.org, checksum database; modules kept in the local cache)"
    try:
        run(["go", "install", mod + "@" + (ver or "latest")], e)
    except RuntimeError as ex:
        if not ver:
            raise  # "latest" cannot be resolved offline; ask for a cached version explicitly
        run(["go", "install", mod + "@" + ver], dict(e, GOPROXY="off", GOFLAGS="-trimpath -mod=mod"))
        source = "Go modules " + offline_note(ex)
    r = {"version": ver or "latest", "source": source, "files": sorted(set(os.listdir(BIN)) - before)}
    if extra:
        r["dependency"] = extra
    return r


ARCH = {"x86_64": ("amd64", "x86_64", "x64", "64bit", "x86-64"),
        "aarch64": ("arm64", "aarch64", "armv8")}.get(platform.machine(), (platform.machine(),))
SKIP_EXT = (".deb", ".rpm", ".apk", ".msi", ".exe", ".dmg", ".pkg", ".sig", ".asc", ".pem", ".sbom",
            ".json", ".txt", ".sha256", ".sha512", ".md5", ".spdx", ".intoto.jsonl", ".bundle", ".pub")


def pick_asset(assets):
    cands = []
    for a in assets:
        n = a["name"].lower()
        if "linux" not in n or not any(x in n for x in ARCH) or n.endswith(SKIP_EXT):
            continue
        score = (2 if "musl" in n else 0) + (1 if n.endswith((".tar.gz", ".tgz", ".zip")) else 0)
        cands.append((score, a))
    return max(cands, key=lambda c: c[0])[1] if cands else None


def checksums(assets, e):
    for a in assets:
        n = a["name"].lower()
        if "checksum" in n or n.endswith((".sha256", "sha256sums", "sha256sum.txt")):
            sums = {}
            for line in fetch(a["browser_download_url"], e).decode(errors="replace").splitlines():
                parts = line.split()
                if len(parts) >= 2 and re.fullmatch(r"[0-9a-f]{64}", parts[0]):
                    sums[parts[-1].lstrip("*")] = parts[0]
            return sums, a["name"]
    return {}, None


def is_elf(data):
    return data[:4] == b"\x7fELF"


def install_bins(blob, name):
    """Copy ELF executables out of an archive (or a bare binary). Nothing is executed."""
    found = {}
    if name.endswith(".zip"):
        with zipfile.ZipFile(io.BytesIO(blob)) as z:
            for i in z.infolist():
                if not i.is_dir():
                    d = z.read(i)
                    if is_elf(d):
                        found[os.path.basename(i.filename)] = d
    elif name.endswith((".tar.gz", ".tgz", ".tar.xz", ".tar.bz2", ".tar")):
        with tarfile.open(fileobj=io.BytesIO(blob)) as t:
            for m in t.getmembers():
                if m.isfile():
                    d = t.extractfile(m).read()
                    if is_elf(d):
                        found[os.path.basename(m.name)] = d
    elif is_elf(blob):
        found[re.sub(r"[_-]linux.*$", "", name)] = blob
    files = []
    for fn, d in found.items():
        if not NAME_RE.match(fn):
            continue
        p = os.path.join(BIN, fn)
        with open(p, "wb") as f:
            f.write(d)
        os.chmod(p, 0o755)
        files.append(fn)
    if not files:
        raise RuntimeError("no Linux executable found in " + name)
    return files


def github_cached(repo, ver, ex):
    """Install a release asset from the cache (verified against its stored sha256)."""
    base = os.path.join(CACHE, "github", repo.replace("/", "__"))
    tags = [ver] if ver else sorted(os.listdir(base), key=lambda t: os.path.getmtime(os.path.join(base, t)),
                                     reverse=True) if os.path.isdir(base) else []
    for tag in tags:
        d = os.path.join(base, tag)
        try:
            meta = json.load(open(os.path.join(d, "meta.json")))
            blob = open(os.path.join(d, meta["asset"]), "rb").read()
        except (OSError, KeyError, ValueError):
            continue
        if hashlib.sha256(blob).hexdigest() != meta.get("sha256"):
            raise RuntimeError("cached %s %s does not match its stored checksum" % (repo, tag))
        return {"version": tag, "source": meta.get("url", "") + " " + offline_note(ex), "sha256": meta["sha256"],
                "checksum": meta.get("checksum", "") + " (at download)", "files": install_bins(blob, meta["asset"].lower())}
    raise ex


def do_github(repo, ver, e):
    try:
        return github_online(repo, ver, e)
    except (OSError, ValueError) as ex:  # network errors and unreadable answers: try the cache
        return github_cached(repo, ver, ex)


def github_online(repo, ver, e):
    api = "https://api.github.com/repos/%s/releases/%s" % (repo, "tags/" + ver if ver else "latest")
    rel = json.loads(fetch(api, e, "application/vnd.github+json"))
    assets = rel.get("assets", [])
    a = pick_asset(assets)
    if not a:
        raise RuntimeError("no Linux %s asset in release %s" % (ARCH[0], rel.get("tag_name")))
    url = a["browser_download_url"]
    if not url.startswith("https://github.com/%s/releases/download/" % repo):
        raise RuntimeError("asset is not hosted by the project's own release: " + url)
    blob = fetch(url, e)
    digest = hashlib.sha256(blob).hexdigest()
    sums, sumfile = checksums(assets, e)
    if sums:
        if sums.get(a["name"]) != digest:
            raise RuntimeError("checksum mismatch for %s (published in %s)" % (a["name"], sumfile))
        verified = "verified against " + sumfile
    else:
        verified = "no checksum published by the project"
    files = install_bins(blob, a["name"].lower())
    tag = rel.get("tag_name", "?")
    if re.fullmatch(r"[A-Za-z0-9._+-]{1,60}", tag):  # keep the asset for later runs
        d = cache_dir("github", repo.replace("/", "__"), tag)
        with open(os.path.join(d, a["name"]), "wb") as f:
            f.write(blob)
        with open(os.path.join(d, "meta.json"), "w") as f:
            json.dump({"asset": a["name"], "sha256": digest, "url": url, "checksum": verified}, f)
        for x in os.listdir(d):
            os.chmod(os.path.join(d, x), 0o644)
    return {"version": tag, "source": url + " (kept in the local cache)", "sha256": digest,
            "checksum": verified, "files": files}


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("manager", choices=["apk", "pip", "npm", "go", "github"])
    ap.add_argument("name")
    ap.add_argument("--reason", required=True, help="why the run needs this tool (goes into the report)")
    ap.add_argument("--version", default="")
    ap.add_argument("--confirm-name", action="store_true",
                    help="install a name that looks like a well-known tool (after checking the project)")
    a = ap.parse_args()
    m, name, ver = a.manager, a.name.strip(), a.version.strip()
    rec = {"manager": m, "name": name, "requested_version": ver or "latest", "reason": a.reason.strip()}

    if len(rec["reason"]) < 5:
        refuse(rec, "give a real --reason")
    if ver and not VER_RE.match(ver):
        refuse(rec, "odd characters in --version")
    if "://" in name or name.startswith(("/", ".", "-")) or ".." in name:
        refuse(rec, "only package names, never URLs, paths or options")
    ok = {"apk": NAME_RE, "pip": NAME_RE, "npm": NPM_RE, "go": GO_RE, "github": GH_RE}[m].match(name)
    if not ok:
        refuse(rec, "not a valid %s name: %s" % (m, name))
    base = name.split("/")[-1].lower()
    if base in DENY or name.lower() in DENY:
        refuse(rec, "%s would carry traffic around the recording proxy or weaken the box" % name)
    if m == "github":
        want = KNOWN_GITHUB.get(base)
        if want and want.lower() != name.lower() and not a.confirm_name:
            refuse(rec, "%s is not the known project for %s (%s); check, then --confirm-name" % (name, base, want))
    else:
        near = lookalike(base, KNOWN_NAMES)
        if near and not a.confirm_name:
            refuse(rec, "%s looks like %s; check the spelling, then --confirm-name" % (name, near))

    e = env()
    try:
        r = {"apk": do_apk, "pip": do_pip, "npm": do_npm, "go": do_go, "github": do_github}[m](name, ver, e)
    except Exception as ex:  # report every failure honestly
        rec.update(result="failed", detail=str(ex)[-1500:])
        log(rec)
        sys.exit("install-tool: failed: " + str(ex)[-1500:])
    rec.update(result="installed", **r)
    log(rec)
    print("install-tool: installed %s %s from %s" % (name, r.get("version"), r.get("source")))
    if r.get("checksum"):
        print("  checksum: " + r["checksum"])
    if r.get("files"):
        print("  commands: " + ", ".join(r["files"]))
    print("  logged in " + LOG)


if __name__ == "__main__":
    main()
