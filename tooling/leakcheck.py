#!/usr/bin/env python3
"""Block pushes that would publish secrets or machine-specific data.

Scans the lines your commits add on top of upstream (not upstream's own code), plus their
commit messages and author/committer emails, for:
  - private keys, WireGuard-style keys, bearer tokens, password assignments
  - home and drive paths (/home/<user>, /mnt/<drive>, C:\\...), VPN exit hostnames
  - public IPv4 addresses (private, loopback and documentation ranges are fine)
  - your own names: every artex engagement target (goals, descriptions and scope, read live
    from the local artex database; cached in ~/.config/artex-cc/targets.cache for pushes while
    artex is stopped, and without either the push is blocked), the repositories and archive
    names of engagement source code, your workspace folder names, $USER, the Windows user name, hostname, a
    non-noreply git email, and every regex in the local pattern file

The local pattern file and the workspace location live OUTSIDE the repo, in
~/.config/artex-cc/ (written by install-workspace.sh), so the list itself is never committed.

Usage:  python3 tooling/leakcheck.py [<range>]      default range: <upstream>..HEAD
As a pre-push hook it is installed by install-workspace.sh and checks each pushed ref.
Suppress a known-safe line by adding the comment marker  leakcheck:allow  to it.
"""
import getpass, ipaddress, os, re, socket, subprocess, sys

CFG_DIR = os.path.expanduser("~/.config/artex-cc")
PATTERN_FILE = os.path.join(CFG_DIR, "leak-patterns")
TARGET_CACHE = os.path.join(CFG_DIR, "targets.cache")
CONFIG_FILE = os.path.join(CFG_DIR, "config")
SKIP_DIRS = {"tooling", "backups", "web", "node_modules", "lists", "raw", "evidence", "scripts", "artex", "plans"}
GENERIC_NAMES = {"root", "user", "admin", "probe", "test", "ubuntu", "docker", "localhost", "space"}

BUILTIN = [
    ("private key", r"-----BEGIN [A-Z ]*PRIVATE KEY-----"),
    ("WireGuard/base64 key", r"(?<![A-Za-z0-9+/])[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=(?![A-Za-z0-9+/=])"),
    ("key assignment", r"(?i)(private_key|secret|password|passwd|api_key|token)\s*[:=]\s*['\"]?[A-Za-z0-9+/_\-]{16,}"),
    ("bearer token", r"(?i)bearer\s+[A-Za-z0-9._\-]{20,}"),
    ("home path", r"/home/(?!user\b|you\b|<)[a-z_][a-z0-9_\-]*/"),
    ("WSL drive path", r"/mnt/[a-z]/"),
    ("Windows path", r"\b[A-Za-z]:\\(?!\\)[A-Za-z_]"),
    ("Windows user dir", r"(?i)\\users\\(?!public\b|<)[a-z0-9._\-]+"),
    ("VPN exit hostname", r"\b[a-z]{2}-[a-z]{3}-(wg|ovpn)-\d{3}\b"),
]
# not after "/" or "v": version strings like Chrome/142.0.0.0 or v1.2.3.4
IPV4 = re.compile(r"(?<![\d./vV])(\d{1,3}(?:\.\d{1,3}){3})(?![\d.])")


def git(*args):
    return subprocess.run(["git", *args], capture_output=True, text=True, check=False).stdout


def read_config():
    cfg = {}
    if os.path.isfile(CONFIG_FILE):
        for line in open(CONFIG_FILE, encoding="utf-8"):
            if "=" in line and not line.lstrip().startswith("#"):
                k, v = line.split("=", 1)
                cfg[k.strip()] = v.strip().strip('"')
    return cfg


PLACEHOLDER_DOMAINS = {"example.com", "example.org", "example.net", "example.test", "localhost"}


def artex_targets():
    """Domains and hosts of every artex engagement (goals and scope), read live from the local
    artex database, so new engagements are covered without maintaining a list."""
    sql = "select goal from tasks; select description from tasks; select value from task_scope;"
    cmd = ["docker", "exec", os.environ.get("ARTEX_PG_CONTAINER", "artex-cc-postgres-1"), "sh", "-c",
           f'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "{sql}"']
    try:
        out = subprocess.run(cmd, capture_output=True, text=True, timeout=20, check=True).stdout
    except (OSError, subprocess.SubprocessError):
        return cached_targets()
    found = set()
    for m in re.finditer(r"(?i)\b(?:[a-z0-9-]+\.)+[a-z]{2,}\b", out):
        parts = m.group(0).lower().split(".")
        found.add(".".join(parts[-2:]))          # registrable part: covers every subdomain
    for m in re.finditer(r"(?<![\d.])\d{1,3}(?:\.\d{1,3}){3}(?:/\d+)?", out):
        found.add(m.group(0).split("/")[0])      # IP scope entries
    found = {d for d in found if d not in PLACEHOLDER_DOMAINS}
    found |= source_names()
    try:  # remember them for pushes while artex is stopped (outside the repo, owner-only)
        os.makedirs(CFG_DIR, exist_ok=True)
        fd = os.open(TARGET_CACHE, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as c:
            c.write("".join(d + "\n" for d in sorted(found | set(cached_targets(quiet=True) or ()))))
    except OSError:
        pass
    return found


def source_names():
    """Repositories (owner/name, the owner, longer repo names) and uploaded archive names of every
    engagement's source code (web UI: Source), read from artex's data volume."""
    cmd = ["docker", "exec", os.environ.get("ARTEX_CONTAINER", "artex-cc-artex-1"), "sh", "-c",
           "cat /app/data/sources/*/index.json 2>/dev/null || true"]
    try:
        out = subprocess.run(cmd, capture_output=True, text=True, timeout=20, check=False).stdout
    except (OSError, subprocess.SubprocessError):
        return set()
    names = set()
    for repo in re.findall(r'"repo":\s*"([^"]{1,300})"', out):
        names.add(repo)
        parts = repo.split("/")
        if len(parts[0]) >= 4 and parts[0].lower() not in GENERIC_NAMES:
            names.add(parts[0])
        if len(parts[-1]) >= 6 and parts[-1].lower() not in GENERIC_NAMES:
            names.add(parts[-1])
    for up in re.findall(r'"upload":\s*"([^"]{1,200})"', out):
        stem = re.sub(r"(?i)(\.tar\.gz|\.tgz|\.tar|\.zip)$", "", up)
        if len(stem) >= 4 and stem.lower() not in GENERIC_NAMES | {"source", "src", "code", "upload"}:
            names.add(stem)
    return names


def cached_targets(quiet=False):
    """Targets remembered from the last time artex was reachable. None when there is no cache:
    the caller then blocks the push (fail closed) unless LEAKCHECK_OFFLINE=1."""
    if not os.path.isfile(TARGET_CACHE):
        return None
    if not quiet:
        print("leakcheck: [!] artex not reachable; using the cached engagement targets", file=sys.stderr)
    return {l.strip() for l in open(TARGET_CACHE, encoding="utf-8") if l.strip()}


def windows_user():
    """The Windows account name under WSL (it shows up in C:\\Users\\<name> paths)."""
    if not os.path.isdir("/mnt/c"):
        return ""
    try:
        out = subprocess.run(["cmd.exe", "/c", "echo %USERNAME%"], capture_output=True, text=True,
                             timeout=10, cwd="/mnt/c").stdout
    except (OSError, subprocess.SubprocessError):
        return ""
    name = out.strip()
    return "" if "%" in name else name


def personal_patterns():
    pats = []
    if os.path.isfile(PATTERN_FILE):
        for line in open(PATTERN_FILE, encoding="utf-8"):
            line = line.strip()
            if line and not line.startswith("#"):
                pats.append(("local pattern", line))
    ws = read_config().get("WORKSPACE_LINUX", "")
    if ws and os.path.isdir(ws):
        for d in os.listdir(ws):
            if os.path.isdir(os.path.join(ws, d)) and not d.startswith(".") and d.lower() not in SKIP_DIRS and len(d) >= 4:
                pats.append(("workspace target folder", re.escape(d)))
    targets = artex_targets()
    if targets is None:
        if os.environ.get("LEAKCHECK_OFFLINE") != "1":
            sys.exit("leakcheck: artex is not reachable and there is no cached target list, so"
                     " engagement targets cannot be checked. Start artex (docker compose up -d) and"
                     " push again, or set LEAKCHECK_OFFLINE=1 for this push if you are sure.")
        targets = set()
    pats += [("artex engagement target", re.escape(d)) for d in targets]
    for name in {getpass.getuser(), socket.gethostname().split(".")[0], windows_user()}:
        if name and name.lower() not in GENERIC_NAMES and len(name) >= 4:
            pats.append(("local user/host name", r"\b" + re.escape(name) + r"\b"))
    email = git("config", "user.email").strip()
    if email and "noreply" not in email:
        pats.append(("your git email", re.escape(email)))
        local = email.split("@")[0]
        if len(local) >= 4:
            pats.append(("your email name", re.escape(local)))
    return pats


def public_ip(s):
    try:
        ip = ipaddress.ip_address(s)
    except ValueError:
        return False
    doc = [ipaddress.ip_network(n) for n in ("192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24")]
    return ip.is_global and not any(ip in n for n in doc)


def base_ref():
    for ref in ("upstream/main", "origin/main"):
        if git("rev-parse", "--verify", "-q", ref).strip():
            return ref
    sys.exit("leakcheck: no upstream/main or origin/main to compare with")


# A go.sum line that is exactly a module checksum (public, from the Go checksum
# database) looks like a base64 key; only such whole lines are skipped.
GOSUM_LINE = re.compile(r"^[A-Za-z0-9._~/-]+ v[0-9A-Za-z.+-]+(/go\.mod)? h1:[A-Za-z0-9+/]{43}=$")


def scan(rng):
    checks = [(label, re.compile(p, re.I if label != "WireGuard/base64 key" else 0)) for label, p in BUILTIN + personal_patterns()]
    hits = []

    def check(where, text):
        if "leakcheck:allow" in text:
            return
        for label, rx in checks:
            if rx.search(text):
                hits.append(f"{where}: [{label}] {text.strip()[:160]}")
        for m in IPV4.finditer(text):
            if public_ip(m.group(1)):
                hits.append(f"{where}: [public IP {m.group(1)}] {text.strip()[:160]}")

    base, _, head = rng.partition("..")
    f, ln = "?", 0
    for line in git("diff", "-U0", "--no-color", f"{base}...{head or 'HEAD'}").splitlines():
        if line.startswith("+++ "):
            f = line[6:] if line.startswith("+++ b/") else line[4:]
        elif line.startswith("@@"):
            m = re.search(r"\+(\d+)", line)
            ln = int(m.group(1)) - 1 if m else 0
        elif line.startswith("+") and not line.startswith("+++"):
            ln += 1
            if f.rsplit("/", 1)[-1] == "go.sum" and GOSUM_LINE.match(line[1:]):
                continue
            check(f"{f}:{ln}", line[1:])
    for entry in git("log", "--format=%h%x00%ae%x00%ce%x00%B%x1e", rng).split("\x1e"):
        parts = entry.strip("\n").split("\x00")
        if len(parts) < 4:
            continue
        h, ae, ce, msg = parts
        for e in {ae, ce}:
            if e and "noreply" not in e:
                hits.append(f"commit {h}: [non-noreply email] {e}")
        for mline in msg.splitlines():
            check(f"commit {h} message", mline)
    return hits


def main():
    if len(sys.argv) > 1 and sys.argv[1] == "--pre-push":
        ranges = []
        zero = "0" * 40
        for line in sys.stdin:
            parts = line.split()
            if len(parts) == 4 and parts[1] != zero:  # skip branch deletions
                ranges.append(f"{base_ref()}..{parts[1]}")
    else:
        ranges = [sys.argv[1] if len(sys.argv) > 1 else f"{base_ref()}..HEAD"]
    hits = [h for r in ranges for h in scan(r)]
    if hits:
        print("leakcheck: possible sensitive or machine-specific data, push blocked:\n", file=sys.stderr)
        print("\n".join(f"  {h}" for h in hits), file=sys.stderr)
        print("\nFix the commits (use example.com / placeholders), or mark a known-safe line with"
              " 'leakcheck:allow'. Bypass once with git push --no-verify only if you are sure.", file=sys.stderr)
        sys.exit(1)
    print(f"leakcheck: clean ({', '.join(ranges)})")


if __name__ == "__main__":
    main()
